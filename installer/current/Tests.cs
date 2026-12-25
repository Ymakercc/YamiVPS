using System;
using System.IO;
using System.Drawing;
using System.Windows.Forms;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Reflection;
using System.Threading;

internal sealed class Lab : Policy,Registration {
    // Same constant as the inert package in build.ps1.
    internal const string Next=Edition.Major==0?"0.9.1.0":"1.0.1.0";
    internal bool FailSmoke,FailRegistration,FailRemove,NoSpace;
    internal int Runs;
    internal string NextApp,NextSetup;
    internal bool SimulateSmoke,RejectNext;
    internal override string VerifyRelease(FileStream f,bool app){
        string digest=Trust.Hash(f);
        Files.Require(digest==(app?NextApp:NextSetup),"SIGNATURE");
        return Next;
    }
    internal Dictionary<string,string> Registry;
    internal override string Publisher {get{return "Isolated fixture";}}
    internal override void Verify(FileStream f,bool app) {if(app)Files.Require(Trust.Hash(f)==Package.Hash,"PAYLOAD");}
    internal override void Check(){}
    internal override long Space(string path){return NoSpace?1:base.Space(path);}
    internal override bool Smoke(string path){Runs++;
        if(SimulateSmoke)return Files.Hash(path)==Package.Hash || !RejectNext && Files.Hash(path)==NextApp;
        return !FailSmoke && Platform.Smoke(path);}
    public bool Present(){return Registry!=null;}
    public string[] Names(){return new List<string>(Registry.Keys).ToArray();}
    public void Add(Dictionary<string,string> fields) {
        Files.Require(!FailRegistration && !Present(),"REGISTRY");
        Registry=new Dictionary<string,string>(fields);
    }
    public bool Matches(Dictionary<string,string> fields) {
        if(!Present() || Registry.Count!=fields.Count)return false;
        foreach(var v in fields)if(!Registry.ContainsKey(v.Key) || Registry[v.Key]!=v.Value)return false;
        return true;
    }
    public void Remove(Dictionary<string,string> fields){Files.Require(!FailRemove && Matches(fields),"REGISTRY");Registry=null;}
}
// Compiled only into the isolated test executable.
internal sealed partial class Wizard {
    internal void CheckReservedHome(){
        Tests.Assert(!confirm.Checked && !primary.Enabled);
        confirm.Checked=true;
        Tests.Assert(primary.Enabled);
        confirm.Checked=false;
        Tests.Assert(!primary.Enabled);
    }
    internal void CheckVisuals(){
        if(SystemInformation.HighContrast)return;
        markerStep=0;
        StartMotion(false);
        Tests.Assert(markerStep==step && lightPhase==1 && !motion.Enabled);
        Tests.Assert(primary.Visible && back.Visible && cancel.Visible);
        Tests.Assert(cancel.Right<back.Left && back.Right<primary.Left && primary.Right<=foot.Width);
        using(var buffer=new Bitmap(primary.Width,primary.Height)){
            Func<int> pixel=()=>{
                primary.DrawToBitmap(buffer,primary.ClientRectangle);
                return buffer.GetPixel(primary.Width/8,primary.Height/2).ToArgb();
            };
            var flags=BindingFlags.NonPublic|BindingFlags.Instance;
            int normal=pixel();
            primary.GetType().GetMethod("OnMouseEnter",flags).Invoke(primary,new object[]{EventArgs.Empty});
            Tests.Assert(normal!=pixel());
            primary.GetType().GetMethod("OnMouseLeave",flags).Invoke(primary,new object[]{EventArgs.Empty});
            Tests.Assert(normal==pixel());
        }
        markerStep=0;
        StartMotion(true);
        Tests.Assert(motion.Enabled && lightPhase==0 && markerStep==0);
        var limit=System.Diagnostics.Stopwatch.StartNew();
        bool intermediate=false;
        while(motion.Enabled && limit.ElapsedMilliseconds<2500){
            Application.DoEvents();
            if(lightPhase>0 && lightPhase<1)intermediate=true;
            Thread.Sleep(10);
        }
        Tests.Assert(intermediate && !motion.Enabled && markerStep==step && lightPhase==1);
        Console.WriteLine("PASS hover, action spacing, step transition, timer stop, reduced motion");
    }
    internal void CheckSummary(){
        if(DeviceDpi!=96 || SystemInformation.HighContrast)return;
        var summary=(InstallSummary)body.Controls[body.Controls.Count-1];
        Tests.Assert(summary.Bottom<=body.ClientSize.Height && !body.HorizontalScroll.Visible);
        foreach(Control label in summary.Controls)Tests.Assert(summary.ClientRectangle.Contains(label.Bounds));
    }
    internal void CaptureSolid(string path){
        bool prior=acrylic;
        try {acrylic=false;Tests.Capture(this,path);}
        finally {acrylic=prior;}
    }
}
// Exercised only by the isolated lab, including the real mapped helper process.
internal sealed partial class Product {
    internal static byte[] LabEnvelope(byte[] data,bool protect){
        return protect?ProtectRetirement(data):ReadRetirement(data);
    }
    internal void RestoreLabLedger(Lab lab){lab.Registry=Values(Files.Hash(Paths.Receipt));}
    internal bool SweepLab(){
        using(EnterOperation()){SourceCheck();return SweepRetained();}
    }
}

static class Tests {
    static Layout LiveLayout(string root,string id){
        return new Layout(root,Path.Combine(root,"menu"),Path.Combine(root,"desk"),"YV-Live-"+id);
    }
    static int LiveChild(string parent,string id,string mode){
        string root=Path.GetDirectoryName(parent);
        Assert(System.Text.RegularExpressions.Regex.IsMatch(id,@"\Aqa-[a-f0-9]{10}\z") && Path.GetFileName(root)==id);
        var l=LiveLayout(root,id);
        var lab=new Lab{SimulateSmoke=true};
        var p=new Product(l,lab,lab);
        Assert(p.Source==l.Helper);
        p.RestoreLabLedger(lab);
        IDisposable lease=null;
        using(var ready=EventWaitHandle.OpenExisting(@"Local\YV-Live-"+id)){
            int attempts=0;
            Assert(Entry.WhenFree(()=>{
                attempts++;
                try{lease=p.ReserveEntry();}
                catch(InvalidDataException e){if(e.Message=="BUSY")ready.Set();throw;}
            },()=>false,p.FromHelper));
            Assert(attempts>=2 && lease!=null);
        }
        using(lease){
            if(mode=="upgrade"){
                string fixtures=Path.GetDirectoryName(root);
                string next=Path.Combine(fixtures,"next.exe");
                lab.NextSetup=Files.Hash(next);lab.NextApp=Files.Hash(Path.Combine(fixtures,"fixture.dll"));
                var release=p.PreviewUpdate(next);
                p.Upgrade(release,_=>{},()=>false);
                Assert(Files.Hash(l.App)==lab.NextApp);
            }else{
                Assert(mode=="uninstall");
                p.Uninstall();
                Assert(!Files.Exists(l.Root) && !lab.Present());
            }
            Assert(p.HelperRetained && p.HelperDeferred && Files.Exists(l.Helper) && Files.Exists(p.Retirement));
        }
        return 0;
    }
    static void LiveRetirement(string parent,string mode){
        string id="qa-"+Guid.NewGuid().ToString("N").Substring(0,10);
        string root=Path.Combine(parent,id);
        var l=LiveLayout(root,id);
        var lab=new Lab{SimulateSmoke=true};
        var p=new Product(l,lab,lab);
        Directory.CreateDirectory(Path.GetDirectoryName(l.Menu));
        Directory.CreateDirectory(Path.GetDirectoryName(l.Root));
        p.Install(false,_=>{},()=>false);
        File.Copy(p.Source,l.Helper);
        var info=new System.Diagnostics.ProcessStartInfo(l.Helper,"--live-helper "+id+" "+mode){
            UseShellExecute=false,CreateNoWindow=true,WorkingDirectory=Path.GetDirectoryName(l.Helper),RedirectStandardError=true};
        string damaged=Path.ChangeExtension(l.HelperFor(new string('B',64)),".retire");
        File.WriteAllText(damaged,"keep older invalid receipt");
        File.WriteAllText(p.LegacyRetirement,"keep old invalid receipt");
        using(var ready=new EventWaitHandle(false,EventResetMode.ManualReset,@"Local\YV-Live-"+id))
        using(var held=l.Enter())
        using(var child=System.Diagnostics.Process.Start(info)){
            bool overlapped=ready.WaitOne(12000);
            held.Dispose();
            Assert(child.WaitForExit(45000));
            if(child.ExitCode!=0)throw new Exception("Maintenance child "+child.ExitCode+": "+child.StandardError.ReadToEnd());
            Assert(overlapped);
        }
        Assert(File.ReadAllText(damaged)=="keep older invalid receipt" && File.ReadAllText(p.LegacyRetirement)=="keep old invalid receipt");
        File.Delete(p.LegacyRetirement);
        byte[] proof=File.ReadAllBytes(p.Retirement);
        File.AppendAllText(p.Retirement,"damaged");
        Assert(!p.SweepLab() && Files.Exists(l.Helper));
        var corrupt=(byte[])proof.Clone();corrupt[corrupt.Length/2]^=1;
        File.WriteAllBytes(p.Retirement,corrupt);
        Assert(!p.SweepLab() && Files.Exists(l.Helper));
        File.WriteAllBytes(p.Retirement,proof);
        File.Move(l.Helper,l.Helper+".original");
        File.Copy(p.Source,l.Helper);
        Assert(!p.SweepLab() && Files.Exists(l.Helper) && Files.Exists(p.Retirement));
        File.Delete(l.Helper);
        File.Move(l.Helper+".original",l.Helper);
        if(mode=="upgrade"){
            // Emulate the next signed version consuming the older proof.
            string hash=new string('A',64);
            var raw=Product.LabEnvelope(proof,false);
            var rows=System.Text.Encoding.UTF8.GetString(raw).Split('\n');
            string prior=l.HelperFor(hash);
            File.Move(l.Helper,prior);
            rows[1]=hash;rows[4]=prior;
            var bytes=System.Text.Encoding.UTF8.GetBytes(String.Join("\n",rows));
            string earlierProof=Path.ChangeExtension(prior,".retire");
            File.WriteAllBytes(p.Retirement,Product.LabEnvelope(bytes,true));
            lab.NextSetup=Files.Hash(prior);
            Assert(!p.SweepLab() && Files.Exists(prior) && Files.Exists(p.Retirement));
            File.Move(p.Retirement,earlierProof);
            lab.NextSetup=null;
            Assert(!p.SweepLab() && Files.Exists(prior));
            lab.NextSetup=Files.Hash(prior);
            Assert(!p.SweepLab() && !Files.Exists(prior) && !Files.Exists(earlierProof));
        }else{
            Assert(!Files.Exists(l.Root) && !Files.Exists(l.Menu));
            lab.Registry=null; // The fixture ledger is process-local.
            p.Install(false,_=>{},()=>false);
            Assert(!p.HelperRetained);
        }
        Assert(!Files.Exists(l.Helper) && !Files.Exists(p.Retirement) && p.OtherRetained);
        Assert(File.ReadAllText(damaged)=="keep older invalid receipt");
        File.Delete(damaged);
        Assert(p.SweepLab());
        Console.WriteLine("PASS real helper handoff and independent retirement slots "+mode);
        Console.WriteLine("PASS mapped helper "+mode+", protected retirement, substitution rejected and verified retry");
    }
    [DllImport("kernel32.dll",CharSet=CharSet.Unicode)] static extern bool CreateHardLink(string target,string source,IntPtr ptr);
    static void Expect(string code,Action action) {
        try {action();}
        catch(InvalidDataException e){if(e.Message!=code)throw;Console.WriteLine("PASS "+code);return;}
        throw new Exception("Missing rejection "+code);
    }
    internal static void Assert(bool ok){if(!ok)throw new Exception("Invariant failed");}
    [DllImport("user32.dll")]static extern IntPtr SendMessage(IntPtr hwnd,int msg,IntPtr wp,IntPtr lp);
    static void CheckFrame(Wizard w) {
        if(SystemInformation.HighContrast)return;
        Func<int,int,int> hit=(x,y)=>{
            var p=w.PointToScreen(new Point(x,y));
            return (int)SendMessage(w.Handle,0x84,IntPtr.Zero,new IntPtr((p.X&0xffff)|(p.Y<<16)));
        };
        Assert(hit(220,20)==2 && hit(1,1)==13 && hit(w.ClientSize.Width-1,w.ClientSize.Height-1)==17);
        Button zoom=null,close=null,minimize=null;
        foreach(Control c in w.Controls){
            if(c.AccessibleName=="最大化")zoom=c as Button;
            if(c.AccessibleName=="关闭")close=c as Button;
            if(c.AccessibleName=="最小化")minimize=c as Button;
        }
        Assert(zoom!=null && close!=null && minimize!=null);
        var original=w.Size;
        zoom.PerformClick();Application.DoEvents();
        Assert(w.WindowState==FormWindowState.Maximized && zoom.AccessibleName=="还原");
        zoom.PerformClick();Application.DoEvents();
        Assert(w.WindowState==FormWindowState.Normal && zoom.AccessibleName=="最大化" && w.Size==original);
        minimize.PerformClick();Application.DoEvents();
        Assert(w.WindowState==FormWindowState.Minimized);
        SendMessage(w.Handle,0x112,new IntPtr(0xf120),IntPtr.Zero);Application.DoEvents();
        Assert(w.Size==original);
        bool requested=false;
        w.FormClosing+=(s,e)=>{requested=true;e.Cancel=true;};
        close.PerformClick();
        Assert(requested && !w.IsDisposed);
        Console.WriteLine("PASS caption drag, resize, maximize, restore, minimize, cancellable close");
    }
    internal static void Capture(Wizard form,string file) {
        if(!form.Visible) {
            form.StartPosition=FormStartPosition.Manual;
            form.Location=new Point(-24000,-24000);
            form.ShowInTaskbar=false;
            form.Opacity=0;
            form.Show();
        }
        Application.DoEvents();
        using(var bitmap=new Bitmap(form.Width,form.Height)) {
            form.DrawToBitmap(bitmap,new Rectangle(Point.Empty,form.Size));
            bitmap.Save(file,System.Drawing.Imaging.ImageFormat.Png);
        }
    }
    [DllImport("winsqlite3.dll")]static extern int sqlite3_open16([MarshalAs(UnmanagedType.LPWStr)]string path,out IntPtr db);
    [DllImport("winsqlite3.dll")]static extern int sqlite3_exec(IntPtr db,string sql,IntPtr call,IntPtr ctx,IntPtr err);
    [DllImport("winsqlite3.dll")]static extern int sqlite3_close(IntPtr db);
    static void MakeSample(string path,string sql){
        Directory.CreateDirectory(Path.GetDirectoryName(path));
        Files.NewFile(path);
        IntPtr db;
        Assert(sqlite3_open16(path,out db)==0);
        try{Assert(sqlite3_exec(db,sql,IntPtr.Zero,IntPtr.Zero,IntPtr.Zero)==0);}
        finally{sqlite3_close(db);}
    }
    static void CheckUpgrade(string parent,Product p,Lab lab,Layout l){
        lab.SimulateSmoke=true;
        string next=Path.Combine(parent,"next.exe");
        lab.NextSetup=Files.Hash(next);lab.NextApp=Files.Hash(Path.Combine(parent,"fixture.dll"));
        using(var f=Files.Open(next)){
            Assert(Files.PathOf(f)==next);
            Release.CheckMachine(f);
        }
        foreach(var v in new[]{"1.0.0.0","0.9.0.0","0.8.9.0","6.5.1.0","1.0.1","0.9.1","1.00.1.0","0.09.1.0"})
            Expect("VERSION",()=>Release.Newer(v));
        Expect("SIGNATURE",()=>Release.Read(next,new Signed(),null));
        p.Install(true,_=>{},()=>false);
        var release=p.PreviewUpdate(next);
        string db=Path.Combine(l.Data,"Workspace","workspace.db");
        string history=Path.Combine(l.Data,"History","metrics-"+Guid.NewGuid().ToString("N")+".db");
        MakeSample(db,"CREATE TABLE workspace(id INTEGER PRIMARY KEY,wrapped BLOB,sealed BLOB); INSERT INTO workspace VALUES(1,x'01',x'02')");
        MakeSample(history,"CREATE TABLE series(id INTEGER PRIMARY KEY); CREATE TABLE vault(wrapped BLOB,proof BLOB); INSERT INTO vault VALUES(x'01',x'02')");
        string old=Files.Hash(l.Receipt),a=Files.Hash(db),h=Files.Hash(history);
        Action original=()=>{
            Assert(!p.Interrupted && lab.Registry["DisplayVersion"]==Product.Version && Files.Hash(l.App)==Package.Hash &&
                Files.Hash(l.Receipt)==old && Files.Hash(db)==a && Files.Hash(history)==h);
        };
        lab.NoSpace=true;
        Expect("SPACE",()=>p.Upgrade(release,_=>{},()=>false));
        lab.NoSpace=false;
        File.WriteAllText(db+"-wal","marker");
        Expect("DATA",()=>p.Upgrade(release,_=>{},()=>false));
        Assert(!File.Exists(db+"-shm") && File.ReadAllText(db+"-wal")=="marker");
        File.Delete(db+"-wal");
        byte[] copy=File.ReadAllBytes(history);
        using(var f=File.OpenWrite(history))f.SetLength(512);
        Expect("DATA",()=>p.Upgrade(release,_=>{},()=>false));
        File.WriteAllBytes(history,copy);original();
        int phase=0;
        try{p.Upgrade(release,i=>phase=i,()=>phase==2);throw new Exception("cancel ignored");}
        catch(OperationCanceledException){original();}
        Expect("STAGE",()=>p.Upgrade(release,i=>{
            if(i!=2)return;
            string stage=Directory.GetDirectories(Path.GetDirectoryName(l.Root),Edition.Name+".stage-*")[0];
            foreach(string entry in Directory.GetFiles(stage))
                if(Path.GetFileName(entry)!="prepared")File.Delete(entry);
        },()=>false));
        original();
        Console.WriteLine("PASS stage phase downgrade blocked before switch");
        Expect("REVERTED",()=>p.Upgrade(release,i=>{
            if(i==6){lab.Registry.Remove("DisplayVersion");throw new InvalidDataException("STOP");}
        },()=>false));original();
        Console.WriteLine("PASS receipt-bound partial registration restored");

        foreach(string issue in new[]{"register","foreign","empty"}){
            int starts=-1;
            byte[] saved=null;
            Dictionary<string,string> approved=null,observed=null;
            string registrationProof=Path.Combine(p.Pending,"register");
            Expect("RECOVERY",()=>p.Upgrade(release,i=>{
                if(i!=6)return;
                starts=lab.Runs;
                approved=new Dictionary<string,string>(lab.Registry);
                if(issue=="register"){
                    saved=File.ReadAllBytes(registrationProof);
                    File.Delete(registrationProof);
                }else if(issue=="foreign")lab.Registry["Foreign"]="keep";
                else lab.Registry.Clear();
                observed=new Dictionary<string,string>(lab.Registry);
                throw new InvalidDataException("STOP");
            },()=>false));
            for(int attempt=0;attempt<3;attempt++){
                if(attempt>0)Expect("RECOVERY",()=>p.Recover());
                Assert(p.Interrupted && lab.Runs==starts && lab.Matches(observed));
                Assert(Files.Hash(db)==a && Files.Hash(history)==h);
                Assert(Files.Hash(l.App)==lab.NextApp &&
                    Files.Hash(Path.Combine(p.Pending,"prior",Path.GetFileName(l.App)))==Package.Hash &&
                    !Files.Exists(Path.Combine(p.Pending,"failed")));
            }
            // Restore the original evidence only in the synthetic test fixture.
            if(saved!=null)File.WriteAllBytes(registrationProof,saved);
            lab.Registry=approved;
            Assert(!p.Recover());original();
            Console.WriteLine("PASS ledger preflight preserved files and registration "+issue);
        }

        string quarantine=history+".blocked";
        string rebuilt=Path.Combine(l.Data,"History","metrics-"+Guid.NewGuid().ToString("N")+".db");
        File.WriteAllBytes(quarantine,new byte[0]);
        Expect("DATA",()=>p.Upgrade(release,_=>{},()=>false));
        File.Copy(history,rebuilt);
        File.WriteAllText(quarantine,"x");
        Expect("DATA",()=>p.Upgrade(release,_=>{},()=>false));
        File.WriteAllBytes(quarantine,new byte[0]);
        File.Delete(history);
        Expect("DATA",()=>p.Upgrade(release,_=>{},()=>false));
        File.WriteAllBytes(history,new byte[]{1,2,3});
        string damaged=Files.Hash(history);
        Expect("REVERTED",()=>p.Upgrade(release,i=>{
            if(i!=6)return;
            Assert(Files.Hash(Path.Combine(p.Pending,Path.GetFileName(history)))==damaged);
            Assert(Files.Hash(Path.Combine(p.Pending,Path.GetFileName(quarantine)))==Files.Hash(quarantine));
            throw new InvalidDataException("STOP");
        },()=>false));
        Assert(Files.Hash(history)==damaged && new FileInfo(quarantine).Length==0 && Files.Hash(rebuilt)==h);
        // A substituted snapshot marker must block both commit and recovery.
        Expect("RECOVERY",()=>p.Upgrade(release,i=>{
            if(i==7)File.WriteAllText(Path.Combine(p.Pending,Path.GetFileName(quarantine)),"x");
        },()=>false));
        Expect("RECOVERY",()=>p.Recover());
        Assert(p.Interrupted && Files.Hash(l.App)==lab.NextApp && Files.Hash(history)==damaged);
        File.WriteAllBytes(Path.Combine(p.Pending,Path.GetFileName(quarantine)),new byte[0]);
        Assert(!p.Recover() && Files.Hash(history)==damaged && Files.Hash(rebuilt)==h);
        File.Delete(quarantine);File.Delete(rebuilt);File.WriteAllBytes(history,copy);
        original();
        Console.WriteLine("PASS quarantined history paired, copied and verified on rollback");

        byte[] plan=null;
        Expect("RECOVERY",()=>p.Upgrade(release,i=>{
            if(i!=7)return;
            var path=Path.Combine(p.Pending,"plan");
            plan=File.ReadAllBytes(path);
            File.AppendAllText(path,"x");
        },()=>false));
        Assert(p.Interrupted && !File.Exists(Path.Combine(p.Pending,"commit")));
        Expect("RECOVERY",()=>p.Recover());
        File.WriteAllBytes(Path.Combine(p.Pending,"plan"),plan);
        Assert(!p.Recover());original();
        Console.WriteLine("PASS damaged plan refused before commit");

        int runs=-1;
        Expect("RECOVERY",()=>p.Upgrade(release,i=>{
            if(i!=6)return;
            runs=lab.Runs;
            foreach(var marker in new[]{"check","intent","commit"})
                File.Copy(Path.Combine(p.Pending,"register"),Path.Combine(p.Pending,marker));
            throw new InvalidDataException("STOP");
        },()=>false));
        Expect("RECOVERY",()=>p.Recover());
        Assert(p.Interrupted && lab.Runs==runs);
        foreach(var marker in new[]{"check","intent","commit"})File.Delete(Path.Combine(p.Pending,marker));
        Assert(!p.Recover());original();
        Console.WriteLine("PASS wrong phase proof blocked");
        lab.RejectNext=true;
        Expect("REVERTED",()=>p.Upgrade(release,_=>{},()=>false));
        lab.RejectNext=false;original();
        for(int cut=1;cut<=7;cut++){
            Expect(cut<3?"STOP":"REVERTED",()=>p.Upgrade(release,i=>{
                if(i==cut)throw new InvalidDataException("STOP");
            },()=>false));
            original();Console.WriteLine("PASS upgrade boundary "+cut);
        }
        Expect("RECOVERY",()=>p.Upgrade(release,i=>{
            if(i!=4)return;
            File.AppendAllText(Path.Combine(p.Pending,"workspace.db"),"bad");
            throw new InvalidDataException("STOP");
        },()=>false));
        Assert(p.Interrupted);
        Expect("RECOVERY",p.Uninstall);
        Expect("RECOVERY",()=>p.Recover());
        File.WriteAllBytes(Path.Combine(p.Pending,"workspace.db"),File.ReadAllBytes(db));
        Assert(!p.Recover());original();
        File.WriteAllBytes(rebuilt,new byte[]{1,2,3});
        File.WriteAllBytes(rebuilt+".blocked",new byte[0]);
        byte[] decision=null,intent=null,permit=null;
        string permitPath=Path.Combine(p.Pending,"rollback");
        Expect("RECOVERY",()=>p.Upgrade(release,i=>{
            if(i==7)permit=File.ReadAllBytes(permitPath);
            if(i!=8)return;
            Assert(!Files.Exists(permitPath));
            string marker=Path.Combine(p.Pending,"commit");
            decision=File.ReadAllBytes(marker);
            File.Delete(marker);
        },()=>false));
        Expect("RECOVERY",()=>p.Recover());
        Assert(p.Interrupted && Files.Hash(l.App)==lab.NextApp);
        string intentPath=Path.Combine(p.Pending,"intent");
        intent=File.ReadAllBytes(intentPath);
        File.Delete(intentPath);
        runs=lab.Runs;
        for(int retry=0;retry<3;retry++){
            Expect("RECOVERY",()=>p.Recover());
            Expect("RECOVERY",p.Uninstall);
            Expect("RECOVERY",()=>p.PreviewUpdate(next));
            Assert(p.Interrupted && lab.Runs==runs && Files.Hash(l.App)==lab.NextApp &&
                Files.Hash(l.Remove)==lab.NextSetup && lab.Registry["DisplayVersion"]==release.Version &&
                Files.Hash(db)==a && Files.Hash(history)==h && Directory.Exists(Path.Combine(p.Pending,"prior")) &&
                !Files.Exists(Path.Combine(p.Pending,"failed")));
        }
        // Recreating a retired proof with identical bytes must not authorize rollback.
        File.WriteAllBytes(permitPath,permit);
        Expect("RECOVERY",()=>p.Recover());
        Assert(p.Interrupted && lab.Runs==runs && Files.Hash(l.App)==lab.NextApp);
        File.WriteAllBytes(intentPath,intent);
        File.WriteAllBytes(Path.Combine(p.Pending,"commit"),decision);
        Expect("RECOVERY",()=>p.Recover());
        File.Delete(permitPath);
        Console.WriteLine("PASS lost intent and commit, replayed rollback proof and conflicting decision blocked");
        string oldReceipt=Path.Combine(p.Pending,"prior","install.sha256");
        byte[] oldBytes=File.ReadAllBytes(oldReceipt);
        File.AppendAllText(oldReceipt,"x");
        Expect("RECOVERY",()=>p.Recover());
        File.WriteAllBytes(oldReceipt,oldBytes);
        Assert(p.Recover());
        Console.WriteLine("PASS missing decision and corrupt prior block post-commit recovery");
        Assert(!p.Interrupted && lab.Registry["DisplayVersion"]==release.Version && Files.Hash(l.App)==lab.NextApp &&
            Files.Hash(l.Remove)==lab.NextSetup && Files.Hash(db)==a && Files.Hash(history)==h);
        Assert(Files.Hash(rebuilt)==damaged && new FileInfo(rebuilt+".blocked").Length==0);
        Console.WriteLine("PASS upgrade committed with isolated history and intact empty marker");
        Console.WriteLine("PASS upgrade committed, preserved workspace/history, recovery set tamper blocked");
    }
    static void StageGuards(string stage,Product p,Layout l){
        string db=Path.Combine(stage,"workspace.db"),marker=Path.Combine(stage,"copied");
        string prior=stage+".held",payload=Path.Combine(stage,"next","YamiVPS.exe");
        var hash=Files.Hash(payload);
        Action preserve=()=>{
            p.ReconcileStages();
            Assert(p.StageWarning && Files.Hash(payload)==hash && Files.Exists(db));
        };
        string extra=Path.Combine(stage,"unowned");
        File.WriteAllText(extra,"sentinel");preserve();
        Assert(File.ReadAllText(extra)=="sentinel");File.Delete(extra);
        File.Move(db,prior);File.Copy(prior,db);preserve();
        File.Delete(db);File.Move(prior,db);
        Assert(CreateHardLink(prior,db,IntPtr.Zero));preserve();File.Delete(prior);
        foreach(string file in new[]{marker,db,l.Receipt}){
            byte[] raw=File.ReadAllBytes(file);
            File.AppendAllText(file,"x");
            if(file==marker)File.WriteAllBytes(marker,new byte[20]);
            preserve();File.WriteAllBytes(file,raw);
        }
        File.Move(marker,prior);preserve();File.Move(prior,marker);
        string next=Path.Combine(stage,"next");
        Directory.Move(next,prior);
        Directory.CreateDirectory(next);
        foreach(string file in Directory.GetFiles(prior))File.Move(file,Path.Combine(next,Path.GetFileName(file)));
        preserve();
        foreach(string file in Directory.GetFiles(next))File.Move(file,Path.Combine(prior,Path.GetFileName(file)));
        Directory.Delete(next,false);Directory.Move(prior,next);
        string other=l.Root+".stage-"+Guid.NewGuid().ToString("N");
        Directory.Move(stage,other);p.ReconcileStages();
        Assert(p.StageWarning && Files.Exists(other));Directory.Move(other,stage);
        Console.WriteLine("PASS stage guards: foreign, same bytes replacement, hardlink, proof, snapshot, receipt, missing proof, replaced directory, renamed");
    }
    static void CrashFixture(string parent,string id,int cut,bool child){
        Guid token;
        Assert(Guid.TryParseExact(id,"N",out token) && (cut>=1 && cut<=8));
        string root=Path.Combine(parent,id);
        var l=new Layout(root,Path.Combine(root,"menu"),Path.Combine(root,"desk"),id);
        var lab=new Lab{SimulateSmoke=true,NextSetup=Files.Hash(Path.Combine(parent,"next.exe")),NextApp=Files.Hash(Path.Combine(parent,"fixture.dll"))};
        var p=new Product(l,lab,lab);
        string ledger=Path.Combine(root,"test-ledger");
        if(child){
            Files.NewFile(root);
            Directory.CreateDirectory(Path.GetDirectoryName(l.Menu));
            Directory.CreateDirectory(Path.GetDirectoryName(l.Root));
            p.Install(false,_=>{},()=>false);
            MakeSample(Path.Combine(l.Data,"Workspace","workspace.db"),
                "CREATE TABLE workspace(id INTEGER PRIMARY KEY,wrapped BLOB,sealed BLOB); INSERT INTO workspace VALUES(1,x'01',x'02')");
            var input=p.PreviewUpdate(Path.Combine(parent,"next.exe"));
            p.Upgrade(input,i=>{
                if(i!=cut)return;
                using(var f=new FileStream(ledger,FileMode.CreateNew,FileAccess.Write,FileShare.None))
                using(var writer=new BinaryWriter(f)){
                    writer.Write(lab.Registry!=null);
                    if(lab.Registry!=null)foreach(var pair in lab.Registry){writer.Write(pair.Key);writer.Write(pair.Value);}
                    writer.Flush();f.Flush(true);
                }
                Environment.Exit(80+i);
            },()=>false);
            throw new Exception("missing crash");
        }
        Files.NewFile(root);
        using(var process=Platform.Start(Assembly.GetExecutingAssembly().Location,"--test-crash "+id+" "+cut)){
            Assert(process.WaitForExit(60000) && process.ExitCode==80+cut);
        }
        Assert(p.Interrupted==(cut>=3));
        using(var stream=Files.Open(ledger))
        using(var read=new BinaryReader(stream)){
            if(read.ReadBoolean()){
                lab.Registry=new Dictionary<string,string>();
                while(stream.Position<stream.Length)lab.Registry.Add(read.ReadString(),read.ReadString());
            } else Assert(cut==5);
        }
        if(cut<=2){
            string stage=Directory.GetDirectories(Path.GetDirectoryName(l.Root),Edition.Name+".stage-*")[0];
            string active=Path.Combine(l.Data,"Workspace","workspace.db");
            string old=Files.Hash(active),receipt=Files.Hash(l.Receipt);
            using(l.Enter())Expect("BUSY",p.ReconcileStages);
            if(cut==2)StageGuards(stage,p,l);
            p.ReconcileStages();
            Assert(!p.StageWarning && !Files.Exists(stage) && Files.Hash(active)==old && Files.Hash(l.Receipt)==receipt);
            p.ReconcileStages();
            Assert(!p.StageWarning);
        }else{
            if(cut==8){
                // Drop successively longer suffixes after a real process exit.
                // Even an empty phase list is not authority to roll back.
                string active=Path.Combine(l.Data,"Workspace","workspace.db");
                string data=Files.Hash(active),receipt=Files.Hash(l.Receipt);
                string[] phases={"commit","intent","check","register","activate","switch"};
                foreach(string tag in phases){
                    File.Move(Path.Combine(p.Pending,tag),Path.Combine(root,tag));
                    Expect("RECOVERY",()=>p.Recover());
                    Assert(p.Interrupted && lab.Runs==0 && Files.Hash(l.App)==lab.NextApp &&
                        Files.Hash(l.Remove)==lab.NextSetup && Files.Hash(l.Receipt)==receipt &&
                        lab.Registry["DisplayVersion"]==Lab.Next && Files.Hash(active)==data &&
                        Directory.Exists(Path.Combine(p.Pending,"prior")) && !Files.Exists(Path.Combine(p.Pending,"failed")));
                }
                foreach(string tag in phases)File.Move(Path.Combine(root,tag),Path.Combine(p.Pending,tag));
                Console.WriteLine("PASS fresh process refuses all six truncated commit sequences without mutation");
            }
            Assert(p.Recover()==(cut==8));
        }
        Assert(!p.Interrupted && Files.Hash(l.App)==(cut==8?lab.NextApp:Package.Hash));
        Assert(lab.Registry["DisplayVersion"]==(cut==8?Lab.Next:Product.Version));
        Console.WriteLine("PASS fresh process recovery after forced exit "+cut);
        Files.Local(root);
        Assert(Path.GetDirectoryName(root)==parent && Path.GetFileName(root)==id);
        Directory.Delete(root,true);
    }
    // Paths of one edition must never be discovery hints for the other.
    static void CheckEdition(Layout l){
        bool preview=Edition.Major==0;
        string other=preview?"YamiVPS":"YamiVPS-Preview",name=Path.GetFileName(l.Root);
        Assert(name==(preview?"YamiVPS-Preview":"YamiVPS") && Path.GetFileName(l.Menu)==(preview?"YamiVPS Preview.lnk":"YamiVPS.lnk"));
        Assert(Path.GetFileName(l.HelperFor("0")).StartsWith(name+"-Maintenance-",StringComparison.Ordinal));
        foreach(string suffix in new[]{".pending",".stage-","-Maintenance-"})Assert(!(other+suffix).StartsWith(name+suffix,StringComparison.Ordinal));
        Assert(Edition.Release.Contains(preview?"|preview|":"|stable|") && Edition.Lock!=(preview?"YamiVPS.M7":"YamiVPS.M90"));
        Console.WriteLine("PASS edition "+name);
    }
    static void TimestampTests(string unsignedSetup) {
        // A missing pin rejects even earlier. Exercise WinTrust directly as well.
        using(var f=File.OpenRead(unsignedSetup))
            Expect(Trust.SignatureError,()=>Trust.VerifiedSigner(f));
        Trust.CheckTime(10,10,20,10,20,5,15);
        Trust.CheckTime(15,15,15,10,20,5,15);
        Expect(Trust.TimestampError,()=>Trust.CheckTime(0,0,20,0,20,0,20));
        Expect(Trust.TimestampError,()=>Trust.CheckTime(12,13,20,10,20,5,15));
        Expect(Trust.TimestampError,()=>Trust.CheckTime(12,12,11,10,20,5,15));
        Expect(Trust.TimestampError,()=>Trust.CheckTime(9,9,20,10,20,5,15));
        Expect(Trust.TimestampError,()=>Trust.CheckTime(21,21,25,10,20,5,25));
        Expect(Trust.TimestampError,()=>Trust.CheckTime(10,10,20,10,20,11,15));
        Expect(Trust.TimestampError,()=>Trust.CheckTime(16,16,20,10,20,5,15));
        Console.WriteLine("PASS unsigned setup and timestamp boundaries");
    }
    [STAThread] static int Main(string[] args) {
        if(args.Length==1 && args[0]=="--test-timeout"){Thread.Sleep(10000);return 1;}
        string id="YV-"+Guid.NewGuid().ToString("N").Substring(0,16);
        string parent=Path.GetDirectoryName(Assembly.GetExecutingAssembly().Location);
        if(args.Length==3 && args[0]=="--live-helper"){
            try{return LiveChild(parent,args[1],args[2]);}
            catch(Exception e){Console.Error.WriteLine(e);return 2;}
        }
        if(args.Length==3 && args[0]=="--test-crash"){CrashFixture(parent,args[1],int.Parse(args[2]),true);return 1;}
        string root=Path.Combine(parent,id);
        var l=new Layout(root,Path.Combine(root,"Menu"),Path.Combine(root,"Desk"),id);
        try {
            Directory.CreateDirectory(Path.GetDirectoryName(l.Menu));
            Directory.CreateDirectory(Path.GetDirectoryName(l.Desk));
            Directory.CreateDirectory(l.Data);
            string keep=Path.Combine(l.Data,"marker");
            File.WriteAllText(keep,"preserve");
            var lab=new Lab();
            var p=new Product(l,lab,lab);
            Assert(l.Data==Path.Combine(root,"YamiVPS",Edition.Workspace) && p.ReserveEntry()==null);
            CheckEdition(l);
            string oldData=Path.Combine(root,"YamiVPS","Workspace");
            Directory.CreateDirectory(oldData);
            string oldFile=Path.Combine(oldData,"workspace.db");
            File.WriteAllText(oldFile,"preview");
            LiveRetirement(parent,"uninstall");
            LiveRetirement(parent,"upgrade");
            Application.EnableVisualStyles();
            // Neutral example paths for UI evidence. No write operations use these paths.
            var sample=new Product(new Layout(@"C:\Users\Demo\AppData\Local",@"C:\Menu",@"C:\Desk",id),lab,lab);
            using(var w=new Wizard(sample,false)){
                Capture(w,Path.Combine(parent,"welcome.png"));
                w.CheckSummary();
                w.CaptureSolid(Path.Combine(parent,"solid.png"));
                var full=w.Size;
                w.Size=new Size(600,440);
                Capture(w,Path.Combine(parent,"compact.png"));
                w.CheckSummary();
                w.CaptureSolid(Path.Combine(parent,"small.png"));
                w.Size=full;
                Capture(w,Path.Combine(parent,"restored.png"));
                p.Check(false);
                sample.Required=p.Required;
                w.Options();
                w.CheckVisuals();
                Capture(w,Path.Combine(parent,"options.png"));
                w.CaptureSolid(Path.Combine(parent,"choices.png"));
                Assert(!((CheckBox)typeof(Wizard).GetField("desk",BindingFlags.Instance|BindingFlags.NonPublic).GetValue(w)).Checked);
                w.Size=new Size(600,440);
                w.Fail(new InvalidDataException("SIGNATURE"));
                Capture(w,Path.Combine(parent,"blocked.png"));
                CheckFrame(w);
            }
            using(var overlap=new EventWaitHandle(false,EventResetMode.ManualReset,l.Lock)){
                using(l.Enter())Assert(!Entry.WhenFree(()=>p.ReserveMaintenance().Dispose(),()=>false));
                using(p.ReserveMaintenance())
                using(var w=new Wizard(p,true)){
                    w.CheckReservedHome();
                    Expect("BUSY",()=>l.Enter().Dispose());
                    Expect("BUSY",()=>p.ReserveMaintenance().Dispose());
                    System.Threading.Tasks.Task.Run(()=>p.ReconcileStages()).GetAwaiter().GetResult();
                    Expect("BUSY",()=>l.Enter().Dispose());
                }
                using(l.Enter()){}
                Console.WriteLine("PASS maintenance window reserves actual profile across threads and releases on close");
            }
            using(var w=new Wizard(sample,true)){
                Capture(w,Path.Combine(parent,"remove.png"));
                w.CaptureSolid(Path.Combine(parent,"uninstall.png"));
                var button=(Button)typeof(Wizard).GetField("primary",BindingFlags.Instance|BindingFlags.NonPublic).GetValue(w);
                Assert(!button.Enabled);
                var consent=(CheckBox)typeof(Wizard).GetField("confirm",BindingFlags.Instance|BindingFlags.NonPublic).GetValue(w);
                consent.Checked=true;
                Assert(button.Enabled);
                Capture(w,Path.Combine(parent,"confirmed.png"));
                consent.Checked=false;
                Assert(!button.Enabled);
            }
            TimestampTests(args[0]);
            var signed=new Signed();
            using(var setup=Files.Open(args[0]))Expect("SIGNATURE",()=>signed.Verify(setup,false));
            Expect("SIGNATURE",()=>new Product(l,signed,lab).Install(false,_=>{},()=>false));
            Assert(!Files.Exists(l.Root) && lab.Runs==0);
            var assembly=Assembly.ReflectionOnlyLoadFrom(args[0]);
            Assert(assembly.GetType("Lab")==null && assembly.GetType("Tests")==null);
            Assert(Files.Need(100,100)>=(64L<<20));
            lab.NoSpace=true;
            Expect("SPACE",()=>p.Check(false));
            lab.NoSpace=false;
            using(l.Enter()){
                Expect("BUSY",()=>p.Install(false,_=>{},()=>false));
                Expect("BUSY",()=>l.Enter().Dispose());
            }
            using(var legacy=new Mutex(false,l.Lock)){
                Expect("BUSY",()=>l.Enter().Dispose());
                Assert(!Entry.WhenFree(p.ReconcileStages,()=>false));
            }
            foreach(string dacl in new[]{"D:P(A;;RC;;;OW)","D:P(A;;0x100000;;;OW)","D:P(D;;GA;;;OW)"}){
                var security=new System.Security.AccessControl.MutexSecurity();
                security.SetSecurityDescriptorSddlForm(dacl);
                bool created;
                using(var restricted=new Mutex(false,l.Lock,out created,security)){
                    Assert(created);
                    if(dacl.Contains("RC"))Expect("BUSY",()=>l.Enter().Dispose());
                    else using(l.Enter())Expect("BUSY",()=>l.Enter().Dispose());
                }
            }
            Console.WriteLine("PASS legacy owner-read, synchronize-only and denied with exclusive profile");
            using(var unrelated=new EventWaitHandle(false,EventResetMode.ManualReset,l.Lock)){
                using(l.Enter())Expect("BUSY",()=>l.Enter().Dispose());
            }
            using(var lease=l.Enter()){
                int attempts=0;
                Assert(Entry.WhenFree(p.ReconcileStages,()=>{lease.Dispose();return ++attempts==1;}));
                Assert(attempts==1);
            }
            File.WriteAllText(l.LockFile,"foreign");
            Expect("LOCK",()=>l.Enter().Dispose());
            Assert(File.ReadAllText(l.LockFile)=="foreign");
            File.Delete(l.LockFile);
            using(l.Enter()){}
            Console.WriteLine("PASS exclusive profile lease, release, legacy and unexpected file");
            File.WriteAllText(l.Menu,"unowned");
            Expect("OCCUPIED",()=>p.Check(false));
            Assert(File.ReadAllText(l.Menu)=="unowned");
            File.Delete(l.Menu);
            Assert(CreateHardLink(l.Menu,keep,IntPtr.Zero));
            Expect("IDENTITY",()=>Files.Remove(l.Menu,Package.Hash));
            File.Delete(l.Menu);
            using(var child=Platform.Start(Assembly.GetExecutingAssembly().Location,"--test-timeout")){
                Assert(!Platform.WaitSmoke(child,150) && child.HasExited);
            }
            Console.WriteLine("PASS timeout of isolated child");
            Expect("OCCUPIED",()=>p.Install(false,i=>{
                if(i==2)File.WriteAllText(l.Root,"foreign");
            },()=>false));
            Assert(File.ReadAllText(l.Root)=="foreign" && !lab.Present() && !p.Residue);
            File.Delete(l.Root);
            for(int cut=1;cut<=5;cut++){
                Expect("INTERRUPT",()=>p.Install(true,i=>{
                    if(i==cut)throw new InvalidDataException("INTERRUPT");
                },()=>false));
                Assert(!p.Residue && !Files.Exists(l.Root) && !Files.Exists(l.Menu) && !Files.Exists(l.Desk)
                    && !lab.Present() && File.ReadAllText(keep)=="preserve");
            }
            Console.WriteLine("PASS five controlled failures and target substitution");
            lab.Runs=0;
            int step=0;
            try{p.Install(false,i=>step=i,()=>step==2);throw new Exception("cancel ignored");}
            catch(OperationCanceledException){Assert(!Files.Exists(l.Root) && !p.Residue && lab.Runs==0);}
            Console.WriteLine("PASS cancel");
            lab.FailSmoke=true;
            Expect("SMOKE",()=>p.Install(false,_=>{},()=>false));
            Assert(!p.Residue && !Files.Exists(l.Root) && !lab.Present());
            lab.FailSmoke=false;
            lab.FailRegistration=true;
            Expect("REGISTRY",()=>p.Install(true,_=>{},()=>false));
            Assert(!p.Residue && !Files.Exists(l.Root) && !Files.Exists(l.Menu) && !Files.Exists(l.Desk));
            lab.FailRegistration=false;
            p.Install(true,_=>{},()=>false);
            Assert(lab.Registry["UninstallString"]=="\""+l.Remove+"\"" && Files.Exists(l.Desk));
            Expect("OCCUPIED",()=>p.Check(false));
            using(l.Enter())Expect("BUSY",p.Uninstall);
            using(var lease=p.ReserveEntry()){
                Assert(lease!=null);
                using(var w=new Wizard(p,true))w.CheckReservedHome();
                Expect("BUSY",()=>l.Enter().Dispose());
            }
            Assert(lab.Present() && Files.Exists(l.App) && !Files.Exists(l.Helper));
            Expect("SIGNATURE",()=>new Product(l,new Signed(),lab).ReserveEntry());
            lab.Registry["DisplayVersion"]="0.0.1.0";
            Expect("REGISTRY",()=>p.ReserveEntry());
            lab.Registry["DisplayVersion"]=Product.Version;
            Console.WriteLine("PASS external maintenance opt-in, cancel, signature, version and held lease");
            byte[] receipt=File.ReadAllBytes(l.Receipt);
            File.AppendAllText(l.Receipt,"tamper");
            Expect("REGISTRY",()=>p.ReserveEntry());
            Expect("REGISTRY",p.Uninstall);
            Assert(lab.Present() && File.Exists(l.App) && File.Exists(l.Desk));
            File.WriteAllBytes(l.Receipt,receipt);
            lab.FailRemove=true;
            Expect("REGISTRY",()=>p.Uninstall());
            Assert(!p.Residue && lab.Present() && File.Exists(l.Remove) && File.Exists(l.Menu) && File.Exists(l.App));
            lab.FailRemove=false;
            string original=lab.Registry["UninstallString"];
            lab.Registry["UninstallString"]="foreign";
            Expect("REGISTRY",()=>p.Uninstall());
            lab.Registry["UninstallString"]=original;
            byte[] old=File.ReadAllBytes(l.Menu);
            File.WriteAllText(l.Menu,"unowned");
            Expect("CHANGED",()=>p.Uninstall());
            Assert(File.Exists(l.App) && File.ReadAllText(l.Menu)=="unowned");
            Assert(p.RetainedNotice().Contains("开始菜单快捷方式"));
            Console.WriteLine("PASS retained shortcut identified");
            File.WriteAllBytes(l.Menu,old);
            File.AppendAllText(l.App,"x");
            Expect("CHANGED",()=>p.Uninstall());
            using(var f=File.OpenWrite(l.App))f.SetLength(f.Length-1);
            File.Copy(p.Source,l.Helper);
            using(var lease=p.ReserveEntry()){
                Assert(lease!=null && !p.FromHelper);
                p.Uninstall();
            }
            Assert(File.Exists(p.Source) && File.ReadAllText(oldFile)=="preview" && File.ReadAllText(keep)=="preserve");
            Console.WriteLine("PASS external package uninstall preserves source and both data roots");
            Assert(!p.HelperRetained && !Files.Exists(l.Helper));
            Assert(!Files.Exists(l.Root) && !lab.Present() && !Files.Exists(l.Desk) && !Files.Exists(l.Menu));
            File.WriteAllText(l.Desk,"keep");
            Expect("DESKTOP",()=>p.Check(true));
            p.Install(false,_=>{},()=>false);
            File.WriteAllText(Path.Combine(l.Root,"foreign"),"keep");
            File.WriteAllText(l.Helper,"unowned");
            p.Uninstall();
            Assert(p.HelperRetained && File.ReadAllText(l.Helper)=="unowned");
            Console.WriteLine("PASS verified helper retired, unowned copy preserved");
            Assert(p.Residue && File.ReadAllText(Path.Combine(l.Root,"foreign"))=="keep" && File.ReadAllText(l.Desk)=="keep" &&
                File.ReadAllText(keep)=="preserve" && !lab.Present());
            Console.WriteLine("PASS isolated install, locked smoke, uninstall, reinstall, preserve data, foreign file");
            var update=new Layout(Path.Combine(root,"other"),Path.Combine(root,"other-menu"),Path.Combine(root,"other-desk"),id);
            Directory.CreateDirectory(Path.GetDirectoryName(update.Menu));
            Directory.CreateDirectory(Path.GetDirectoryName(update.Desk));
            Directory.CreateDirectory(Path.GetDirectoryName(update.Root));
            CheckUpgrade(parent,new Product(update,lab,lab),lab,update);
            for(int cut=1;cut<=8;cut++)CrashFixture(parent,Guid.NewGuid().ToString("N"),cut,false);
            return 0;
        } catch(Exception e){Console.Error.WriteLine(e);return 1;}
        finally {
            if(Directory.Exists(root) && Path.GetFileName(root)==id && Path.GetDirectoryName(root)==parent) {
                Files.Local(root);
                Directory.Delete(root,true);
            }
        }
    }
}
