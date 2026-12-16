using System;
using System.IO;
using System.Reflection;

static class PackageTests
{
    static void Check(bool ok,string name) { if(!ok) throw new Exception(name); }
    static void Reject(Action run,string name)
    {
        try { run(); }
        catch(InvalidDataException) { return; }
        throw new Exception("unexpected acceptance: "+name);
    }
    [STAThread]
    static int Main()
    {
        string path=Path.Combine(Path.GetTempPath(),"YamiVPS-test-"+Guid.NewGuid().ToString("N"));
        try {
            Installer.Local(path);
            Directory.CreateDirectory(path);
            Test(path);
            Console.WriteLine("PASS M6.5.1 install, isolated smoke, menu, identity, snapshot, rollback, retention");
            return 0;
        } catch(Exception ex) { Console.Error.WriteLine(ex); return 1; }
        finally {
            Installer.Local(path);
            if(Directory.Exists(path)) Directory.Delete(path,true);
        }
    }
    static void Test(string path)
    {
        var s=new Installer(path,path);
        string oldRoot=Directory.CreateDirectory(Path.Combine(path,"Programs","YamiVPS")).FullName;
        string oldData=Directory.CreateDirectory(Path.Combine(path,"YamiVPS","Desktop-M5")).FullName;
        string[] legacy={Path.Combine(oldRoot,"YamiVPS.exe"),Path.Combine(path,"YamiVPS.lnk"),Path.Combine(oldData,"workspace.db")};
        foreach(string entry in legacy) File.WriteAllText(entry,"preserve legacy");
        var current=new Version(6,5,1,0);
        Trust.Newer(new Version(6,5,0,0),current);
        Reject(delegate{Trust.Newer(current,current);},"same version");
        Reject(delegate{Trust.Newer(current,new Version(6,4,0,0));},"downgrade");
        Trust.Newer(current,new Version(6,5,1,1));
        Reject(delegate{Installer.Local(@"\\invalid\share\program.exe");},"UNC");
        Reject(delegate{Installer.Local(s.App+":stream");},"ADS");
        using(var self=File.OpenRead(Assembly.GetExecutingAssembly().Location)) {
            Reject(delegate{Trust.VerifiedSigner(self);},"unsigned");
            Reject(delegate{Trust.Desktop(self);},"wrong product");
        }
        File.WriteAllText(s.Link,"foreign");
        Reject(s.Install,"existing shortcut");
        Check(File.ReadAllText(s.Link)=="foreign","shortcut overwritten");
        File.Delete(s.Link);
        s.Install();
        Check(File.Exists(s.Link)&&new FileInfo(s.Link).Length>64,"shortcut");
        using(var app=File.OpenRead(s.App)) {
            Check(Trust.Hash(app)==Package.Hash && Trust.Desktop(app)==current,"version or hash");
            if(Package.Pin.Length==0) {
                Reject(delegate{Trust.CheckPublisher(app);},"no pin");
                Reject(delegate{s.Upgrade(s.App,Package.Hash,delegate{return true;});},"unsigned update");
            } else Trust.CheckPublisher(app);
        }
        Reject(s.Install,"overwrite");
        Directory.CreateDirectory(Path.GetDirectoryName(s.Database));
        File.WriteAllText(s.Database,new String('x',500));
        string stage=Path.Combine(s.Root,"staged.exe");
        File.WriteAllText(stage,"synthetic update - never execute");
        File.WriteAllText(s.Database+"-wal","busy");
        Reject(delegate{s.ReplaceChecked(stage,"",delegate{throw new Exception("unexpected smoke");});},"WAL");
        File.Delete(s.Database+"-wal");
        using(var db=File.Open(s.Database,FileMode.Open,FileAccess.ReadWrite,FileShare.None)) {
            bool busy=false;
            try { s.ReplaceChecked(stage,"",delegate{throw new Exception("unexpected smoke");}); }
            catch(IOException) { busy=true; }
            Check(busy,"busy database");
        }
        bool injected=false;
        Reject(delegate{s.ReplaceChecked(stage,"",delegate(string app,string hash) {
            injected=File.ReadAllText(app).StartsWith("synthetic");
            throw new Exception("simulated failure");
        });},"failed smoke");
        Check(injected && !File.Exists(stage),"test reached replacement");
        using(var app=File.OpenRead(s.App)) Check(Trust.Hash(app)==Package.Hash,"rollback");
        string[] copies=Directory.GetFiles(Path.GetDirectoryName(s.Database),"*.bak");
        Check(copies.Length==1&&File.ReadAllText(copies[0])==File.ReadAllText(s.Database),"snapshot");
        File.Copy(s.App,stage);
        s.ReplaceChecked(stage,Package.Hash,delegate(string app,string expected) {
            using(var f=File.OpenRead(app)) Check(Trust.Hash(f)==expected,"commit");
        });
        Check(!File.Exists(Path.Combine(s.Root,"previous.exe")),"previous file");
        string other=Path.Combine(s.Root,"personal.txt");
        File.WriteAllText(other,"keep");
        Check(!s.Remove()&&!File.Exists(s.Link)&&!File.Exists(s.App),"uninstall");
        Check(File.Exists(copies[0])&&File.Exists(s.Database)&&File.ReadAllText(other)=="keep","retention");
        s.Install();
        File.WriteAllText(s.Link,"changed");
        Check(s.Remove()&&File.ReadAllText(s.Link)=="changed","changed shortcut");
        foreach(string entry in legacy) Check(File.ReadAllText(entry)=="preserve legacy","M5 isolation");
    }
}
