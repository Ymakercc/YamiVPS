using System;
using System.IO;
using System.Text;
using System.Security.Cryptography;
using System.Reflection;
using System.Collections.Generic;
using System.Text.RegularExpressions;

internal sealed partial class Product {
    internal const string Version=Edition.Version;
    internal readonly Layout Paths;
    readonly Policy policy;
    readonly Registration registration;
    internal readonly string Source=Assembly.GetExecutingAssembly().Location;
    internal string SelfHash;
    internal long Required;
    internal string Publisher {get{return policy.Publisher;}}
    internal Product(Layout paths,Policy trust,Registration ledger) {
        Paths=paths;policy=trust;registration=ledger;
    }
    // The UI owns the profile lease across previews, dialogs and worker
    // threads. Only one synchronous operation may borrow it at a time.
    readonly object gate=new object();
    IDisposable reservation;
    bool operating,closing;
    sealed class Scope:IDisposable {
        Action release;
        internal Scope(Action end){release=end;}
        public void Dispose(){
            var end=System.Threading.Interlocked.Exchange(ref release,null);
            if(end!=null)end();
        }
    }
    void ReleaseIfIdle(){
        if(closing && !operating){
            reservation.Dispose();reservation=null;closing=false;
        }
    }
    internal IDisposable ReserveMaintenance(){
        lock(gate){
            Files.Require(reservation==null,"BUSY");
            reservation=Paths.Enter();
            return new Scope(()=>{lock(gate){closing=true;ReleaseIfIdle();}});
        }
    }
    internal bool FromHelper {get{return String.Equals(Source,Paths.Helper,StringComparison.OrdinalIgnoreCase);}}
    // Null selects first-time setup. A present registration never falls back to
    // install on a trust failure. Keep the same lease until the user leaves.
    internal IDisposable ReserveEntry(){
        var lease=ReserveMaintenance();
        try{
            if(Interrupted)return lease;
            if(!registration.Present()){
                Files.Require(!FromHelper,"REGISTRY");
                lease.Dispose();
                return null;
            }
            Files.Require(!Source.StartsWith(Paths.Root+Path.DirectorySeparatorChar,StringComparison.OrdinalIgnoreCase),"PATH");
            SourceCheck();
            Audit();
            return lease;
        }catch{lease.Dispose();throw;}
    }
    IDisposable EnterOperation(){
        lock(gate){
            if(reservation==null)return Paths.Enter();
            Files.Require(!closing && !operating,"BUSY");
            operating=true;
            return new Scope(()=>{lock(gate){operating=false;ReleaseIfIdle();}});
        }
    }
    static Stream Payload() {return Assembly.GetExecutingAssembly().GetManifestResourceStream("Desktop");}
    void SourceCheck() {
        using(var f=Files.Open(Source)) {
            policy.Verify(f,false);
            string actual=Trust.Hash(f);
            Files.Require(SelfHash==null || SelfHash==actual,"CHANGED");
            SelfHash=actual;
            using(var input=Payload()) {
                Files.Require(Trust.Hash(input)==Package.Hash,"PAYLOAD");
                Required=Files.Need(input.Length,f.Length);
            }
        }
    }
    internal void Check(bool desktop) {
        RequireSettled();
        SourceCheck();
        policy.Check();
        Files.NewFile(Paths.Root);
        Files.NewFile(Paths.Menu);
        if(desktop){
            Files.Parent(Paths.Desk);
            Files.Require(!Files.Exists(Paths.Desk),"DESKTOP");
        }
        Files.Require(!registration.Present(),"OCCUPIED");
        Files.Require(policy.Space(Paths.Root)>=Required,"SPACE");
        foreach(var path in desktop?new[]{Paths.Menu,Paths.Desk}:new[]{Paths.Menu})
            Files.Require(policy.Space(path)>=(65L<<20),"SPACE");
    }
    Dictionary<string,string> Values(string receipt) {
        return new Dictionary<string,string> {
            {"DisplayName",Edition.Title},{"DisplayVersion",Version},{"Publisher",Publisher},
            {"InstallLocation",Paths.Root},{"DisplayIcon","\""+Paths.App+"\",0"},
            {"UninstallString","\""+Paths.Remove+"\""},{"ReceiptSHA256",receipt}
        };
    }
    FileStream Verified(string path,string hash,bool app) {
        var f=Files.Open(path);
        try {
            Files.Require(Trust.Hash(f)==hash,"CHANGED");
            policy.Verify(f,app);
            return f;
        } catch {f.Dispose();throw;}
    }
    static string Link(Layout layout,string path) {
        string temp=Path.Combine(Path.GetDirectoryName(path),"yv-"+Guid.NewGuid().ToString("N")+".lnk");
        Platform.Shortcut(temp,layout,true);
        string hash=Files.Hash(temp);
        try {
            Files.NewFile(path);
            File.Move(temp,path);
            return hash;
        } catch { Files.Remove(temp,hash);throw; }
    }
    static void Empty(string dir) {
        Files.Local(dir);
        if(Directory.Exists(dir))Directory.Delete(dir,false);
    }
    internal bool Residue;
    string checking;
    string Slot(string path) {
        if(path==Paths.Menu)return "开始菜单快捷方式";
        if(path==Paths.Desk)return "桌面快捷方式";
        if(path==Paths.App)return "主程序";
        if(path==Paths.Remove)return "卸载程序";
        if(path==Paths.Receipt)return "安装收据";
        return "程序目录";
    }
    readonly List<string> retained=new List<string>();
    internal string RetainedNotice() {
        var items=new List<string>(retained);
        if(checking!=null && !items.Contains(checking))items.Add(checking);
        if(items.Count==0)return "";
        return (retained.Count==0?"请核对保留的":"回退未完成，请核对保留的")+String.Join("、",items.ToArray())+"。";
    }
    internal readonly List<string> Remaining=new List<string>();
    static void Save(Stream input,string path,string hash,Dictionary<string,string> created) {
        Files.Write(input,path);
        created.Add(path,hash);
        Files.Require(Files.Hash(path)==hash,"CHANGED");
    }
    internal void Install(bool desktop,Action<int> progress,Func<bool> cancel) {
        using(EnterOperation()) {
            Residue=false;
            Check(desktop);
            progress(1);
            if(cancel())throw new OperationCanceledException();
            var created=new Dictionary<string,string>();
            Dictionary<string,string> reg=null;
            bool added=false,ownDir=false;
            string temp=Path.Combine(Path.GetDirectoryName(Paths.Root),"yv-"+Guid.NewGuid().ToString("N"));
            string app=Path.Combine(temp,"YamiVPS.exe"),remove=Path.Combine(temp,"Uninstall.exe");
            try {
                Files.NewFile(temp);
                Directory.CreateDirectory(temp);
                ownDir=true;
                using(var source=Payload())Save(source,app,Package.Hash,created);
                using(var source=Files.Open(Source))Save(source,remove,SelfHash,created);
                using(Verified(app,Package.Hash,true)){}
                using(Verified(remove,SelfHash,false)){}
                progress(2);
                if(cancel())throw new OperationCanceledException();
                Files.NewFile(Paths.Root);
                Files.Local(temp);
                Directory.Move(temp,Paths.Root);
                temp=Paths.Root;
                created.Clear();
                created.Add(Paths.App,Package.Hash);
                created.Add(Paths.Remove,SelfHash);
                progress(3);
                using(Verified(Paths.Remove,SelfHash,false))
                using(Verified(Paths.App,Package.Hash,true))
                    Files.Require(policy.Smoke(Paths.App),"SMOKE");
                progress(4);
                string menu=Link(Paths,Paths.Menu);
                created.Add(Paths.Menu,menu);
                string desk="-";
                if(desktop){desk=Link(Paths,Paths.Desk);created.Add(Paths.Desk,desk);}
                string body=String.Join("\n",new[]{Version,Package.Hash,SelfHash,menu,desk});
                using(var input=new MemoryStream(Encoding.ASCII.GetBytes(body))) {
                    string hash=Trust.Hash(input);
                    Save(input,Paths.Receipt,hash,created);
                    reg=Values(hash);
                }
                registration.Add(reg);
                added=true;
                Audit();
                progress(5);
                RetireHelper();
            } catch {
                if(added)try{registration.Remove(reg);}catch{Residue=true;}
                foreach(var pair in created)
                    try{Files.Remove(pair.Key,pair.Value);}catch{Residue=true;}
                if(ownDir)try{Empty(temp);}catch{Residue=true;}
                throw;
            }
        }
    }
    // Receipt fields cannot supply paths. All deletions use fixed layout slots.
    string[] Audit() {
        checking=Slot(Paths.Receipt);
        string[] rows;
        using(var stream=Files.Open(Paths.Receipt)) {
            Files.Require(stream.Length<=512,"CHANGED");
            string hash=Trust.Hash(stream);
            checking="安装收据和卸载登记";
            Files.Require(registration.Matches(Values(hash)),"REGISTRY");
            checking=Slot(Paths.Receipt);
            stream.Position=0;
            using(var reader=new StreamReader(stream,Encoding.ASCII))rows=reader.ReadToEnd().Split('\n');
        }
        Files.Require(rows.Length==5 && rows[0]==Version && rows[1]==Package.Hash && rows[2]==SelfHash,"CHANGED");
        checking=Slot(Paths.App);
        using(Verified(Paths.App,rows[1],true)){}
        checking=Slot(Paths.Remove);
        using(Verified(Paths.Remove,rows[2],false)){}
        for(int i=3;i<5;i++) {
            if(i==4 && rows[i]=="-")continue;
            string path=i==3?Paths.Menu:Paths.Desk;
            checking=Slot(path);
            Files.Require(Regex.IsMatch(rows[i],@"\A[A-F0-9]{64}\z") && Files.Hash(path)==rows[i],"CHANGED");
            Platform.Shortcut(path,Paths,false);
        }
        checking=null;
        return rows;
    }
    internal void Launch() {
        RequireSettled();SourceCheck();Audit();
        using(Verified(Paths.App,Package.Hash,true))using(Platform.Start(Paths.App,"")){}
    }
    internal void Maintenance() {
        using(EnterOperation()){
            RequireSettled();SourceCheck();Audit();
            SweepRetained();
            if(!Files.Exists(Paths.Helper))using(var file=Files.Open(Source))Files.Write(file,Paths.Helper);
            using(Verified(Paths.Helper,SelfHash,false))using(Platform.Start(Paths.Helper,"")){}
        }
    }
    internal bool HelperRetained,HelperDeferred,OtherRetained;
    // A damaged receipt for one payload must not occupy the slot for another.
    internal string Retirement {get{return Path.ChangeExtension(Paths.Helper,".retire");}}
    internal string LegacyRetirement {get{return Path.Combine(Path.GetDirectoryName(Paths.Helper),Edition.Name+"-Maintenance.retire");}}
    static string RetirementBody(FileStream f,string app,string setup){
        return String.Join("\n","YamiVPS/maintenance/1",app,setup,Files.Identity(f.SafeFileHandle),Files.PathOf(f));
    }
    // DPAPI can accept trailing bytes. Authenticate the complete envelope
    // length as optional entropy, including on readback.
    static byte[] ProtectRetirement(byte[] raw){
        int length=ProtectedData.Protect(raw,new byte[4],DataProtectionScope.CurrentUser).Length;
        byte[] proof=ProtectedData.Protect(raw,BitConverter.GetBytes(length),DataProtectionScope.CurrentUser);
        Files.Require(proof.Length==length && length<=16384,"CHANGED");
        return proof;
    }
    static byte[] ReadRetirement(byte[] proof){
        return ProtectedData.Unprotect(proof,BitConverter.GetBytes(proof.Length),DataProtectionScope.CurrentUser);
    }
    void DeferRetirement(){
        using(var helper=Verified(Paths.Helper,SelfHash,false)){
            var raw=Encoding.UTF8.GetBytes(RetirementBody(helper,Package.Hash,SelfHash));
            var proof=ProtectRetirement(raw);
            using(var input=new MemoryStream(proof))Files.Write(input,Retirement);
            HelperDeferred=true;
        }
    }
    // Called only under the profile lease after authenticating this installer.
    // First check the signed setup with normal read sharing. Then compare the
    // authenticated identity and hash again on the actual deletion handle.
    void RemoveHelper(string path,string app,string setup,string proof){
        string identity;
        using(var f=Files.Open(path)){
            identity=RetirementBody(f,app,setup);
            Files.Require((proof==null || proof==identity) && Trust.Hash(f)==setup,"CHANGED");
            if(app==Package.Hash && setup==SelfHash)policy.Verify(f,false);
            else policy.VerifyRelease(f,false);
        }
        using(var f=Files.Open(path,true)){
            Files.Require(RetirementBody(f,app,setup)==identity && Trust.Hash(f)==setup,"CHANGED");
            Files.DeleteOpened(f.SafeFileHandle);
        }
    }
    bool SweepReceipt(string slot,bool legacy){
        try{
            if(!Files.Exists(slot))return true;
            using(var receipt=Files.Open(slot,true)){
                Files.Require(receipt.Length>0 && receipt.Length<=16384,"CHANGED");
                var sealedData=new BinaryReader(receipt).ReadBytes((int)receipt.Length);
                string proof=new UTF8Encoding(false,true).GetString(ReadRetirement(sealedData));
                var fields=proof.Split('\n');
                Files.Require(fields.Length==5 && fields[0]=="YamiVPS/maintenance/1" &&
                    Regex.IsMatch(fields[1],@"\A[A-F0-9]{64}\z") && Regex.IsMatch(fields[2],@"\A[A-F0-9]{64}\z"),"CHANGED");
                string path=Paths.HelperFor(fields[1]);
                Files.Require((legacy || String.Equals(slot,Path.ChangeExtension(path,".retire"),StringComparison.OrdinalIgnoreCase)) &&
                    String.Equals(fields[4],path,StringComparison.OrdinalIgnoreCase) &&
                    !String.Equals(path,Source,StringComparison.OrdinalIgnoreCase),"CHANGED");
                if(Files.Exists(path))RemoveHelper(path,fields[1],fields[2],proof);
                Files.DeleteOpened(receipt.SafeFileHandle);
            }
            return true;
        }catch{return false;}
    }
    bool SweepRetained(){
        bool current;
        return SweepRetained(out current);
    }
    bool SweepRetained(out bool current){
        // Check our own proof before considering any other slot. A failed
        // proof never falls through to deletion based on the filename.
        current=SweepReceipt(Retirement,false);
        OtherRetained=false;
        try{
            string parent=Path.GetDirectoryName(Paths.Helper);
            Files.Local(parent);
            if(!Files.Exists(parent))return current;
            if(!SweepReceipt(LegacyRetirement,true))OtherRetained=true;
            int left=32;
            foreach(var slot in Directory.EnumerateFiles(parent,Edition.Name+"-Maintenance-*.retire")){
                if(String.Equals(slot,Retirement,StringComparison.OrdinalIgnoreCase))continue;
                if(left--==0){OtherRetained=true;break;}
                if(!Regex.IsMatch(Path.GetFileName(slot),@"\A"+Edition.Name+@"-Maintenance-[A-F0-9]{64}\.retire\z"))continue;
                if(!SweepReceipt(slot,false))OtherRetained=true;
            }
        }catch{OtherRetained=true;}
        return current && !OtherRetained;
    }
    void RetireHelper(){
        HelperRetained=true;HelperDeferred=false;
        try {
            bool current;
            SweepRetained(out current);
            if(!current || Files.Exists(Retirement))return;
            if(!Files.Exists(Paths.Helper)){HelperRetained=false;return;}
            if(String.Equals(Paths.Helper,Source,StringComparison.OrdinalIgnoreCase)){
                DeferRetirement();
                return;
            }
            if(Files.Exists(LegacyRetirement))return;
            RemoveHelper(Paths.Helper,Package.Hash,SelfHash,null);
            HelperRetained=Files.Exists(Paths.Helper);
        } catch { /* A cleanup failure must not roll back a completed transaction. */ }
    }
    internal void Uninstall() {
        using(EnterOperation()){
            RequireSettled();SourceCheck();
            checking=null;retained.Clear();Remaining.Clear();Residue=false;
            string[] rows=Audit();
            checking="安装收据和卸载登记";
            string receipt=Files.Hash(Paths.Receipt);
            var reg=Values(receipt);
            Files.Require(registration.Matches(reg),"CHANGED");
            var slots=new Dictionary<string,string>{{Paths.Menu,rows[3]},{Paths.App,rows[1]},{Paths.Receipt,receipt},{Paths.Remove,rows[2]}};
            if(rows[4]!="-")slots.Add(Paths.Desk,rows[4]);
            // Check delete access on every object before removing the first one.
            foreach(var entry in slots){
                checking=Slot(entry.Key);
                using(var file=Files.Open(entry.Key,true))
                    Files.Require(Trust.Hash(file)==entry.Value,"CHANGED");
            }
            var moves=new Dictionary<string,string>();
            try {
                foreach(var slot in slots) {
                    checking=Slot(slot.Key);
                    string staged=Path.Combine(Path.GetDirectoryName(slot.Key),"yv-"+Guid.NewGuid().ToString("N")+".tmp");
                    Files.NewFile(staged);
                    Files.Require(Files.Hash(slot.Key)==slot.Value,"CHANGED");
                    File.Move(slot.Key,staged);
                    moves.Add(slot.Key,staged);
                    Files.Require(Files.Hash(staged)==slot.Value,"CHANGED");
                }
                checking="卸载登记";
                registration.Remove(reg);
                checking=null;
            } catch {
                foreach(var pair in moves) {
                    try {
                        Files.NewFile(pair.Key);
                        Files.Require(Files.Hash(pair.Value)==slots[pair.Key],"CHANGED");
                        File.Move(pair.Value,pair.Key);
                    } catch {Residue=true;Remaining.Add(pair.Value);retained.Add(Slot(pair.Key));}
                }
                throw;
            }
            foreach(var pair in moves) {
                try {Files.Remove(pair.Value,slots[pair.Key]);}
                catch {Residue=true;Remaining.Add(pair.Value);}
            }
            try{Empty(Paths.Root);}catch{Residue=true;Remaining.Add(Paths.Root);}
            RetireHelper();
        }
    }
}
