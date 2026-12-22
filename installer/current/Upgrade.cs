using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;
using System.Text.RegularExpressions;
using System.Runtime.InteropServices;

// The installed maintenance copy opens a candidate as data only. Its own pin,
// never a certificate from the candidate, determines trust.
internal sealed class Release {
    internal string Source,Version,SetupHash,AppHash;
    internal long Length;
    internal static void CheckMachine(FileStream f){
        var reader=new BinaryReader(f,Encoding.ASCII,true);
        f.Position=0;
        Files.Require(f.Length>=128 && reader.ReadUInt16()==0x5a4d,"VERSION");
        f.Position=60;
        uint offset=reader.ReadUInt32();
        Files.Require(offset>=64 && offset+26L<=f.Length,"VERSION");
        f.Position=offset;
        Files.Require(reader.ReadUInt32()==0x4550 && reader.ReadUInt16()==0x8664,"VERSION");
        f.Position=offset+24;
        Files.Require(reader.ReadUInt16()==0x20b,"VERSION");
        f.Position=0;
    }
    internal static void Newer(string text){
        Version version;
        Files.Require(System.Version.TryParse(text,out version) && version.Revision>=0 &&
            version.ToString(4)==text && version.Major==1 && version>new Version(Product.Version),"VERSION");
    }
    // Reflection-only assemblies cannot be loaded twice into this AppDomain.
    // Reuse metadata only after a fresh signer check and byte-for-byte hash.
    static readonly object gate=new object();
    static Assembly inspected;
    static string inspectedDigest;
    static Assembly Metadata(FileStream f,string digest){
        lock(gate){
            if(inspected!=null && inspectedDigest==digest)return inspected;
            Files.Require(f.Length>0 && f.Length<=128L<<20,"PAYLOAD");
            f.Position=0;
            var raw=new BinaryReader(f,Encoding.ASCII,true).ReadBytes((int)f.Length);
            Files.Require(raw.Length==f.Length,"PAYLOAD");
            inspected=Assembly.ReflectionOnlyLoad(raw);
            inspectedDigest=digest;
            return inspected;
        }
    }
    internal static Release Read(string path,Policy policy,string destination){
        using(var f=Files.Open(path)){
            string version=policy.VerifyRelease(f,false);
            Newer(version);
            var release=new Release{Source=path,Version=version,Length=f.Length,SetupHash=Trust.Hash(f)};
            var assembly=Metadata(f,release.SetupHash);
            foreach(string id in new[]{"Desktop","ReleaseInfo"}){
                var info=assembly.GetManifestResourceInfo(id);
                Files.Require(info!=null && (info.ResourceLocation & ResourceLocation.Embedded)!=0 && info.FileName==null,"PAYLOAD");
            }
            using(var desktop=assembly.GetManifestResourceStream("Desktop"))
            using(var manifest=assembly.GetManifestResourceStream("ReleaseInfo")){
                Files.Require(desktop!=null && manifest!=null && manifest.Length<=512 && desktop.Length>0,"PAYLOAD");
                release.AppHash=Trust.Hash(desktop);
                string expected="YamiVPS|stable|x64|stable-workspace1|desktop|"+version+"|"+
                    desktop.Length.ToString(System.Globalization.CultureInfo.InvariantCulture)+"|"+release.AppHash;
                using(var reader=new StreamReader(manifest,Encoding.ASCII,false))
                    Files.Require(reader.ReadToEnd()==expected,"PAYLOAD");
                if(destination!=null){
                    Files.Write(desktop,Path.Combine(destination,"YamiVPS.exe"));
                    Files.Write(f,Path.Combine(destination,"Uninstall.exe"));
                }
            }
            return release;
        }
    }
}

// Read-only checks on ciphertext databases. No extensions or user SQL.
internal static class SnapshotDb {
    const string Lib="winsqlite3.dll";
    [DefaultDllImportSearchPaths(DllImportSearchPath.System32),DllImport(Lib)]static extern int sqlite3_open_v2(byte[] path,out IntPtr db,int flags,IntPtr vfs);
    [DefaultDllImportSearchPaths(DllImportSearchPath.System32),DllImport(Lib)]static extern int sqlite3_prepare16_v2(IntPtr db,[MarshalAs(UnmanagedType.LPWStr)]string sql,int n,out IntPtr stmt,IntPtr tail);
    [DefaultDllImportSearchPaths(DllImportSearchPath.System32),DllImport(Lib)]static extern int sqlite3_step(IntPtr stmt);
    [DefaultDllImportSearchPaths(DllImportSearchPath.System32),DllImport(Lib)]static extern IntPtr sqlite3_column_text16(IntPtr stmt,int col);
    [DefaultDllImportSearchPaths(DllImportSearchPath.System32),DllImport(Lib)]static extern int sqlite3_finalize(IntPtr stmt);
    [DefaultDllImportSearchPaths(DllImportSearchPath.System32),DllImport(Lib)]static extern int sqlite3_close(IntPtr db);
    static void Query(IntPtr db,string sql,string expected){
        IntPtr stmt;
        Files.Require(sqlite3_prepare16_v2(db,sql,-1,out stmt,IntPtr.Zero)==0,"DATA");
        try{
            if(expected!=null)Files.Require(sqlite3_step(stmt)==100 &&
                Marshal.PtrToStringUni(sqlite3_column_text16(stmt,0))==expected,"DATA");
            Files.Require(sqlite3_step(stmt)==101,"DATA");
        }finally{sqlite3_finalize(stmt);}
    }
    internal static void Check(string path,bool main){
        IntPtr db;
        // Files.Open holds the file without write/delete sharing. Never let
        // a read probe create SQLite sidecars in a user's data directory.
        string uri=new Uri(path).AbsoluteUri+"?mode=ro&immutable=1";
        int code=sqlite3_open_v2(Encoding.UTF8.GetBytes(uri+"\0"),out db,1|0x40,IntPtr.Zero);
        try{
            Files.Require(code==0,"DATA");
            Query(db,"PRAGMA trusted_schema=OFF",null);
            Query(db,"PRAGMA temp_store=MEMORY",null);
            Query(db,"PRAGMA user_version","0");
            Query(db,"PRAGMA integrity_check(1)","ok");
            Query(db,"SELECT group_concat(name,',') FROM (SELECT name FROM sqlite_master WHERE type='table' ORDER BY name)",main?"workspace":"series,vault");
            Query(db,main?"SELECT count(*) FROM workspace WHERE id=1 AND length(wrapped)>0 AND length(sealed)>0":
                "SELECT count(*) FROM vault WHERE length(wrapped)>0 AND length(proof)>0","1");
        }finally{if(db!=IntPtr.Zero)sqlite3_close(db);}
    }
}

internal sealed partial class Product {
    internal string Pending {get{return Paths.Root+".pending";}}
    internal bool Interrupted {get{Files.Local(Pending);return Files.Exists(Pending);}}
    void RequireSettled(){Files.Require(!Interrupted,"RECOVERY");}
    internal Release PreviewUpdate(string path){
        using(EnterOperation()){
            RequireSettled();SourceCheck();Audit();policy.Check();
            return Release.Read(path,policy,null);
        }
    }
    sealed class UpdateRecord {
        internal string Id,Version,App,Setup,Menu,Desk,From,OldApp,OldSetup,PlanHash;
        internal readonly SortedDictionary<string,string> Data=new SortedDictionary<string,string>(StringComparer.Ordinal);
        internal string Body(bool next){
            return String.Join("\n",new[]{next?Version:Product.Version,next?App:OldApp,next?Setup:OldSetup,Menu,Desk});
        }
        internal string Receipt(bool next){
            using(var stream=new MemoryStream(Encoding.ASCII.GetBytes(Body(next))))return Trust.Hash(stream);
        }
        internal string Save(string dir){
            var rows=new List<string>{"YamiVPS-Stable/1",Id,Version,App,Setup,Menu,Desk,From,OldApp,OldSetup};
            foreach(var item in Data)rows.Add(item.Key+"|"+item.Value);
            byte[] doc=ProtectedData.Protect(Encoding.ASCII.GetBytes(String.Join("\n",rows.ToArray())),null,DataProtectionScope.CurrentUser);
            using(var stream=new MemoryStream(doc)){
                Files.Write(stream,Path.Combine(dir,"plan"));
                PlanHash=Trust.Hash(stream);
                return PlanHash;
            }
        }
        static bool Hash(string s){return Regex.IsMatch(s,@"\A[A-F0-9]{64}\z");}
        internal static UpdateRecord Load(string dir){
            using(var f=Files.Open(Path.Combine(dir,"plan"))){
                Files.Require(f.Length<=65536,"RECOVERY");
                var data=new BinaryReader(f).ReadBytes((int)f.Length);
                string[] rows=Encoding.ASCII.GetString(ProtectedData.Unprotect(data,null,DataProtectionScope.CurrentUser)).Split('\n');
                Files.Require(rows.Length>=10 && rows[0]=="YamiVPS-Stable/1" && Regex.IsMatch(rows[1],@"\A[0-9a-f]{32}\z") &&
                    Hash(rows[3]) && Hash(rows[4]) && Hash(rows[5]) && (rows[6]=="-" || Hash(rows[6])) &&
                    rows[7]==Product.Version && Hash(rows[8]) && Hash(rows[9]),"RECOVERY");
                Release.Newer(rows[2]);
                var r=new UpdateRecord{PlanHash=Trust.Hash(f),Id=rows[1],Version=rows[2],App=rows[3],Setup=rows[4],Menu=rows[5],Desk=rows[6],From=rows[7],OldApp=rows[8],OldSetup=rows[9]};
                for(int i=10;i<rows.Length;i++){
                    var pair=rows[i].Split('|');
                    Files.Require(pair.Length==2 && Hash(pair[1]) && DataName(pair[0]),"RECOVERY");
                    r.Data.Add(pair[0],pair[1]);
                }
                return r;
            }
        }
    }
    static bool DataName(string name){
        return name=="workspace.db" || Regex.IsMatch(name,@"\Ametrics-[0-9a-f]{32}\.db(?:\.blocked)?\z");
    }
    // Same-schema releases only. Keep all live databases read-locked across
    // the switch; any unexpected write or unrecognised history blocks recovery.
    sealed class Snapshot : IDisposable {
        readonly List<FileStream> handles=new List<FileStream>();
        internal long Bytes;
        internal readonly SortedDictionary<string,string> Digests=new SortedDictionary<string,string>(StringComparer.Ordinal);
        internal Snapshot(Layout l){
            try{
                foreach(string name in new[]{"Workspace","History"}){
                    string folder=Path.Combine(l.Data,name);
                    Files.Local(folder);
                    if(!Files.Exists(folder))continue;
                    foreach(string file in Directory.GetFileSystemEntries(folder)){
                        string key=Path.GetFileName(file);
                        Files.Require(DataName(key) && (key=="workspace.db")== (name=="Workspace") && handles.Count<201,"DATA");
                        var f=Files.Open(file);
                        handles.Add(f);
                        Files.Require(f.Length<=(name=="Workspace"?16L:256L)<<20,"DATA");
                        Digests.Add(key,Trust.Hash(f));
                        Bytes=checked(Bytes+f.Length);
                    }
                }
                Files.Require(Digests.Count==0 || Digests.ContainsKey("workspace.db"),"DATA");
                // Match only exact, empty quarantine markers. The desktop refuses
                // to open a marked DB. Preserve both byte-for-byte, never parse it.
                const string suffix=".blocked";
                bool quarantined=false,healthyHistory=false;
                foreach(var file in handles){
                    string path=Files.PathOf(file);
                    string key=Path.GetFileName(path);
                    if(key.EndsWith(suffix,StringComparison.Ordinal)){
                        Files.Require(file.Length==0 && Digests.ContainsKey(key.Substring(0,key.Length-suffix.Length)),"DATA");
                        quarantined=true;
                        continue;
                    }
                    if(Digests.ContainsKey(key+suffix))continue;
                    Files.Require(file.Length>=512,"DATA");
                    file.Position=18;
                    Files.Require(file.ReadByte()==1 && file.ReadByte()==1,"DATA");
                    SnapshotDb.Check(path,key=="workspace.db");
                    if(key!="workspace.db")healthyHistory=true;
                }
                Files.Require(!quarantined || healthyHistory,"DATA");
            } catch { Dispose();throw; }
        }
        internal void Copy(string dir,UpdateRecord record){
            foreach(var f in handles){
                string key=Path.GetFileName(Files.PathOf(f));
                Files.Write(f,Path.Combine(dir,key));
                record.Data.Add(key,Digests[key]);
            }
        }
        internal void Verify(string dir,UpdateRecord record){
            Files.Require(Digests.Count==record.Data.Count,"DATA");
            foreach(var item in record.Data)
                Files.Require(Digests.ContainsKey(item.Key) && Digests[item.Key]==item.Value &&
                    Files.Hash(Path.Combine(dir,item.Key))==item.Value,"DATA");
        }
        public void Dispose(){foreach(var f in handles)f.Dispose();}
    }

    Dictionary<string,string> Ledger(UpdateRecord r,bool next){
        var map=Values(r.Receipt(next));
        if(next)map["DisplayVersion"]=r.Version;
        return map;
    }
    void VerifySet(string root,UpdateRecord r,bool next){
        Files.Local(root);
        Files.Require(Directory.GetFileSystemEntries(root).Length==3 &&
            Files.Hash(Path.Combine(root,"install.sha256"))==r.Receipt(next),"CHANGED");
        foreach(bool app in new[]{true,false}){
            using(var f=Files.Open(Path.Combine(root,app?"YamiVPS.exe":"Uninstall.exe"))){
                Files.Require(Trust.Hash(f)==(next?(app?r.App:r.Setup):(app?r.OldApp:r.OldSetup)),"CHANGED");
                if(next)Files.Require(policy.VerifyRelease(f,app)==r.Version,"VERSION");
                else policy.Verify(f,app);
            }
        }
    }
    void VerifyActive(UpdateRecord r,bool next, bool smoke){
        VerifySet(Paths.Root,r,next);
        Files.Require(registration.Matches(Ledger(r,next)),"REGISTRY");
        foreach(bool desk in new[]{false,true}){
            if(desk && r.Desk=="-")continue;
            string path=desk?Paths.Desk:Paths.Menu;
            using(var link=Files.Open(path)){
                Files.Require(Trust.Hash(link)==(desk?r.Desk:r.Menu),"CHANGED");
                Platform.Shortcut(path,Paths,false);
            }
        }
        if(smoke)using(var f=Files.Open(Paths.App)){
            Files.Require(Trust.Hash(f)==(next?r.App:r.OldApp),"CHANGED");
            Files.Require(policy.Smoke(Paths.App),"SMOKE");
        }
    }
    // A phase is evidence only for this plan and this transition. check is
    // written after a successful smoke test, never on entry to that test.
    static readonly string[] Phases={"switch","activate","register","check","intent","commit"};
    static byte[] PhaseData(string phase,UpdateRecord r){
        return Encoding.ASCII.GetBytes(String.Join("\n",new[]{
            "YamiVPS/update-phase/2",r.Id,r.PlanHash,r.Receipt(false),r.Receipt(true),phase
        }));
    }
    void Mark(string phase,UpdateRecord r){
        byte[] data=ProtectedData.Protect(PhaseData(phase,r),null,DataProtectionScope.CurrentUser);
        using(var s=new MemoryStream(data))Files.Write(s,Path.Combine(Pending,phase));
    }
    // A shorter phase prefix is not proof that the transaction never committed.
    // Only this transaction's original, still-live file can authorize rollback.
    string RollbackPath { get { return Path.Combine(Pending,"rollback"); } }
    static byte[] RollbackData(UpdateRecord r,FileStream f){
        return PhaseData("rollback/"+Files.Identity(f.SafeFileHandle),r);
    }
    void PrepareRollback(UpdateRecord r){
        Files.NewFile(RollbackPath);
        using(var f=new FileStream(RollbackPath,FileMode.CreateNew,FileAccess.Write,FileShare.None)){
            byte[] proof=ProtectedData.Protect(RollbackData(r,f),null,DataProtectionScope.CurrentUser);
            f.Write(proof,0,proof.Length);
            f.Flush(true);
        }
    }
    static void VerifyRollback(UpdateRecord r,FileStream f){
        Files.Require(f.Length>0 && f.Length<=65536,"RECOVERY");
        var blob=new BinaryReader(f).ReadBytes((int)f.Length);
        var actual=ProtectedData.Unprotect(blob,null,DataProtectionScope.CurrentUser);
        Files.Require(Convert.ToBase64String(actual)==Convert.ToBase64String(RollbackData(r,f)),"RECOVERY");
    }
    void RetireRollback(UpdateRecord r){
        using(var f=Files.OpenForRetirement(RollbackPath)){
            VerifyRollback(r,f);
            // Flush invalidation before unlinking. A crash here must leave
            // either a verifiable pre-commit state or a blocked recovery.
            f.SetLength(0);
            f.Flush(true);
            Files.DeleteOpened(f.SafeFileHandle);
        }
        Files.Require(!Files.Exists(RollbackPath),"RECOVERY");
    }
    int PhaseCount(UpdateRecord r){
        int count=0;
        for(int i=0;i<Phases.Length;i++){
            string path=Path.Combine(Pending,Phases[i]);
            if(!Files.Exists(path))continue;
            Files.Require(i==count,"RECOVERY");
            using(var f=Files.Open(path)){
                Files.Require(f.Length>0 && f.Length<=65536,"RECOVERY");
                var blob=new BinaryReader(f).ReadBytes((int)f.Length);
                var actual=ProtectedData.Unprotect(blob,null,DataProtectionScope.CurrentUser);
                Files.Require(Convert.ToBase64String(actual)==Convert.ToBase64String(PhaseData(Phases[i],r)),"RECOVERY");
            }
            count++;
        }
        return count;
    }
    // Check the on-disk plan, previous payload and snapshots again after
    // callbacks. Keep verified files open until the commit marker is durable.
    void VerifyRecoverySet(UpdateRecord r,bool commit){
        string prior=Path.Combine(Pending,"prior");
        var locked=new List<IDisposable>();
        try {
            locked.Add(Files.StageDirectory(Pending,false));
            locked.Add(Files.StageDirectory(prior,false));
            var plan=Files.Open(Path.Combine(Pending,"plan"));
            locked.Add(plan);
            Files.Require(plan.Length<=65536 && Trust.Hash(plan)==r.PlanHash,"RECOVERY");
            foreach(string file in PayloadNames)locked.Add(Files.Open(Path.Combine(prior,file)));
            foreach(string file in r.Data.Keys)locked.Add(Files.Open(Path.Combine(Pending,file)));
            int expected=commit?4:Phases.Length;
            for(int i=0;i<expected;i++)locked.Add(Files.Open(Path.Combine(Pending,Phases[i])));
            Files.Require(PhaseCount(r)==expected,"RECOVERY");
            VerifySet(prior,r,false);
            using(var final=new Snapshot(Paths))final.Verify(Pending,r);
            VerifyActive(r,true,false);
            if(commit){
                RetireRollback(r);
                Mark("intent",r);
                Mark("commit",r);
            }else Files.Require(!Files.Exists(RollbackPath),"RECOVERY");
        } finally {foreach(var handle in locked)handle.Dispose();}
    }

    // A receipt is written first. Only an exact, nonempty subset of one
    // expected generation can be reverted. Unknown fields stop recovery.
    void RestoreLedger(UpdateRecord r,int phaseCount,bool apply){
        var old=Ledger(r,false);
        if(registration.Matches(old))return;
        Files.Require(phaseCount>=3,"RECOVERY");
        if(registration.Present()){
            var current=registration.Names();
            var partial=new Dictionary<string,string>();
            var expected=Ledger(r,true);
            if(!Subset(current,expected,partial)){
                partial.Clear();
                Files.Require(Subset(current,old,partial),"RECOVERY");
            }
            if(apply)registration.Remove(partial);
        }
        if(apply)registration.Add(old);
    }
    bool Subset(string[] names,Dictionary<string,string> expected,Dictionary<string,string> partial){
        foreach(string name in names){
            if(!expected.ContainsKey(name))return false;
            partial.Add(name,expected[name]);
        }
        return partial.ContainsKey("ReceiptSHA256") && registration.Matches(partial);
    }
    void Archive(UpdateRecord r,bool committed){
        // Preserve the verified recovery set. Never overwrite or recursively delete.
        string dest=Paths.Root+(committed?".previous-":".reverted-")+r.Id;
        Files.NewFile(dest);
        Directory.Move(Pending,dest);
        if(committed)RetireHelper();
    }
    // Only a complete checkpoint is eligible for unattended cleanup. Directory
    // names are discovery hints, never deletion authority. Both checkpoints use
    // DPAPI CurrentUser and bind the active receipt, absolute path and NTFS IDs.
    const string Prepared="prepared", Copied="copied";
    static readonly string[] PayloadNames={"YamiVPS.exe","Uninstall.exe","install.sha256"};

    static byte[] StageProof(string stage,string receipt,bool copied,string directories,
        List<FileStream> pinned,Dictionary<string,string> expected) {
        string next=Path.Combine(stage,"next");
        Files.Local(stage);Files.Local(next);
        Files.Require(Directory.GetFileSystemEntries(next).Length==PayloadNames.Length,"STAGE");
        var names=new List<string>();
        foreach(string file in PayloadNames)names.Add(Path.Combine("next",file));
        foreach(string file in Directory.EnumerateFileSystemEntries(stage)){
            string key=Path.GetFileName(file);
            if(key=="next" || key==(copied?Copied:Prepared))continue;
            Files.Require(copied && (key==Prepared || key=="plan" || DataName(key)) && names.Count<206,"STAGE");
            names.Add(key);
        }
        if(copied)Files.Require(names.Contains("plan") && names.Contains(Prepared),"STAGE");
        names.Sort(StringComparer.Ordinal);
        using(var bytes=new MemoryStream())
        using(var writer=new BinaryWriter(bytes)){
            writer.Write("YamiVPS/stage/1");
            writer.Write(stage);writer.Write(directories);writer.Write(receipt);writer.Write(copied);
            foreach(string key in names){
                var f=Files.Open(Path.Combine(stage,key),expected==null);
                pinned.Add(f);
                Files.Require(f.Length<=(256L<<20),"STAGE");
                string digest=Trust.Hash(f);
                if(expected!=null)Files.Require(expected.ContainsKey(key) && expected[key]==digest,"STAGE");
                writer.Write(key);writer.Write(Files.Identity(f.SafeFileHandle));writer.Write(digest);
            }
            writer.Flush();
            using(var sha=SHA256.Create())return sha.ComputeHash(bytes.ToArray());
        }
    }
    static string SealStage(string stage,UpdateRecord r,string prepared,string plan) {
        bool copied=plan!=null;
        var expected=new Dictionary<string,string>{
            {Path.Combine("next",PayloadNames[0]),r.App},
            {Path.Combine("next",PayloadNames[1]),r.Setup},
            {Path.Combine("next",PayloadNames[2]),r.Receipt(true)}
        };
        if(copied){
            expected.Add(Prepared,prepared);
            expected.Add("plan",plan);
            foreach(var item in r.Data)expected.Add(item.Key,item.Value);
        }
        Files.Require(Directory.GetFileSystemEntries(stage).Length==expected.Count-2,"STAGE");
        var pinned=new List<FileStream>();
        using(var root=Files.StageDirectory(stage,false))
        using(var next=Files.StageDirectory(Path.Combine(stage,"next"),false))
        try {
            string directories=Files.Identity(root)+Files.Identity(next);
            var proof=StageProof(stage,r.Receipt(false),copied,directories,pinned,expected);
            var sealedProof=ProtectedData.Protect(proof,null,DataProtectionScope.CurrentUser);
            using(var stream=new MemoryStream(sealedProof)){
                Files.Write(stream,Path.Combine(stage,copied?Copied:Prepared));
                return Trust.Hash(stream);
            }
        } finally {foreach(var file in pinned)file.Dispose();}
    }

    enum StageAction { VerifyPrepared, VerifyCopied, Discard }
    static void CheckStage(string stage,string receipt,StageAction action) {
        bool discard=action==StageAction.Discard;
        var pinned=new List<FileStream>();
        using(var root=Files.StageDirectory(stage,discard)){
            using(var next=Files.StageDirectory(Path.Combine(stage,"next"),discard)){
                bool copied=Files.Exists(Path.Combine(stage,Copied));
                Files.Require(discard || copied==(action==StageAction.VerifyCopied),"STAGE");
                try {
                    var marker=Files.Open(Path.Combine(stage,copied?Copied:Prepared),discard);
                    pinned.Add(marker);
                    Files.Require(marker.Length>0 && marker.Length<=65536,"STAGE");
                    byte[] blob=new BinaryReader(marker).ReadBytes((int)marker.Length);
                    byte[] expected=ProtectedData.Unprotect(blob,null,DataProtectionScope.CurrentUser);
                    string directories=Files.Identity(root)+Files.Identity(next);
                    byte[] proof=StageProof(stage,receipt,copied,directories,pinned,null);
                    Files.Require(Convert.ToBase64String(expected)==Convert.ToBase64String(proof),"STAGE");
                    if(!discard)return;
                    // Use only authenticated handles. No recursive or prefix-based removal.
                    for(int i=pinned.Count-1;i>=0;i--)Files.DeleteOpened(pinned[i].SafeFileHandle);
                } finally {foreach(var file in pinned)file.Dispose();}
                Files.DeleteOpened(next);
            }
            Files.DeleteOpened(root);
        }
    }

    internal bool StageWarning;
    internal void ReconcileStages() {
        StageWarning=false;
        using(EnterOperation()){
            if(Interrupted)return;
            string parent=Path.GetDirectoryName(Paths.Root);
            Files.Local(parent);
            if(!Directory.Exists(parent))return;
            foreach(string stage in Directory.EnumerateFileSystemEntries(parent,"YamiVPS.stage-*")){
                if(!Regex.IsMatch(Path.GetFileName(stage),@"\AYamiVPS\.stage-[a-f0-9]{32}\z"))continue;
                try {
                    SourceCheck();Audit();
                    CheckStage(stage,Files.Hash(Paths.Receipt),StageAction.Discard);
                } catch {StageWarning=true;}
            }
        }
    }

    internal void Upgrade(Release candidate,Action<int> progress,Func<bool> cancel){
        using(EnterOperation()){
            RequireSettled();SourceCheck();policy.Check();
            var old=Audit();
            var r=new UpdateRecord{Id=Guid.NewGuid().ToString("N"),From=Version,OldApp=Package.Hash,OldSetup=SelfHash,
                Menu=old[3],Desk=old[4],Version=candidate.Version,App=candidate.AppHash,Setup=candidate.SetupHash};
            Release.Newer(r.Version);
            VerifyActive(r,false,false);
            string stage=Paths.Root+".stage-"+r.Id;
            Files.NewFile(stage);
            try{
                using(var snapshot=new Snapshot(Paths)){
                    Files.Require(policy.Space(Paths.Root)>=checked(snapshot.Bytes+2*candidate.Length+(64L<<20)),"SPACE");
                    if(cancel())throw new OperationCanceledException();
                    Directory.CreateDirectory(stage);
                    string incoming=Path.Combine(stage,"next");
                    Files.NewFile(incoming);Directory.CreateDirectory(incoming);
                    Release actual=Release.Read(candidate.Source,policy,incoming);
                    Files.Require(actual.AppHash==r.App && actual.SetupHash==r.Setup && actual.Version==r.Version,"CHANGED");
                    using(var input=new MemoryStream(Encoding.ASCII.GetBytes(r.Body(true))))
                        Files.Write(input,Path.Combine(incoming,"install.sha256"));
                    VerifySet(incoming,r,true);
                    string prepared=SealStage(stage,r,null,null);
                    progress(1);
                    if(cancel())throw new OperationCanceledException();
                    CheckStage(stage,r.Receipt(false),StageAction.VerifyPrepared);
                    snapshot.Copy(stage,r);
                    string plan=r.Save(stage);
                    snapshot.Verify(stage,r);
                    SealStage(stage,r,prepared,plan);
                    progress(2);
                    if(cancel())throw new OperationCanceledException();
                    VerifyActive(r,false,false);
                    CheckStage(stage,r.Receipt(false),StageAction.VerifyCopied);
                    Files.NewFile(Pending);
                    Directory.Move(stage,Pending);
                    PrepareRollback(r);
                    Mark("switch",r);
                    Directory.Move(Paths.Root,Path.Combine(Pending,"prior"));
                    progress(3);
                    Mark("activate",r);
                    Directory.Move(Path.Combine(Pending,"next"),Paths.Root);
                    progress(4);
                    VerifySet(Paths.Root,r,true);
                    Mark("register",r);
                    registration.Remove(Ledger(r,false));
                    progress(5);
                    registration.Add(Ledger(r,true));
                    progress(6);
                    VerifyActive(r,true,true);
                    Mark("check",r);
                    progress(7);
                    VerifyRecoverySet(r,true);
                    progress(8);
                    VerifyRecoverySet(r,false);
                    Archive(r,true);
                }
            }catch(Exception){
                if(Interrupted){
                    if(RecoverLocked())return;
                    throw new InvalidDataException("REVERTED");
                }
                throw;
            }finally{
                if(Directory.Exists(stage)){
                    try { CheckStage(stage,r.Receipt(false),StageAction.Discard); }
                    catch {StageWarning=true;throw new InvalidDataException("STAGE");}
                }
            }
        }
    }
    internal bool Recover(){
        using(EnterOperation()){SourceCheck();return RecoverLocked();}
    }
    bool RecoverLocked(){
        try{
            UpdateRecord r=UpdateRecord.Load(Pending);
            Files.Require(r.OldApp==Package.Hash && r.OldSetup==SelfHash,"RECOVERY");
            using(var snapshot=new Snapshot(Paths)){
                snapshot.Verify(Pending,r);
                int phases=PhaseCount(r);
                // Neither a missing decision nor a missing suffix grants rollback.
                Files.Require(phases!=Phases.Length-1,"RECOVERY");
                bool committed=phases==Phases.Length;
                if(committed){
                    VerifyRecoverySet(r,false);
                }else using(var permit=Files.Open(RollbackPath)){
                    VerifyRollback(r,permit);
                    // Reject contradictory evidence before moving either version.
                    // Revalidate before writing as the registry can change independently.
                    RestoreLedger(r,phases,false);
                    string prior=Path.Combine(Pending,"prior");
                    if(Files.Exists(prior)){
                        Files.Require(phases>=1 && (!Files.Exists(Paths.Root) || phases>=2),"RECOVERY");
                        VerifySet(prior,r,false);
                        if(Files.Exists(Paths.Root)){
                            VerifySet(Paths.Root,r,true);
                            string failed=Path.Combine(Pending,"failed");
                            Files.NewFile(failed);
                            Directory.Move(Paths.Root,failed);
                        }
                        Files.NewFile(Paths.Root);
                        Directory.Move(prior,Paths.Root);
                    }
                    VerifySet(Paths.Root,r,false);
                    RestoreLedger(r,phases,true);
                    VerifyActive(r,false,true);
                }
                using(var final=new Snapshot(Paths))final.Verify(Pending,r);
                Archive(r,committed);
                return committed;
            }
        }catch{throw new InvalidDataException("RECOVERY");}
    }
}
