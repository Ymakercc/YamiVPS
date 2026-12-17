using System;
using System.Diagnostics;
using System.IO;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Text;
using System.Text.RegularExpressions;
using System.Windows.Forms;

sealed class Installer
{
    internal readonly string Root, App, Link, Database;
    readonly string receipt, previous;
    internal Installer(string local,string menu)
    {
        Root=Path.Combine(local,"Programs","YamiVPS M6");
        App=Path.Combine(Root,"YamiVPS.exe");
        Link=Path.Combine(menu,"YamiVPS M6.lnk");
        Database=Path.Combine(local,"YamiVPS","Desktop-M6","workspace.db");
        receipt=Path.Combine(Root,"menu.sha256");
        previous=Path.Combine(Root,"previous.exe");
    }

    // No user-supplied destination or recursive deletion. Check all existing
    // components, including dangling links which File.Exists can miss.
    internal static void Local(string path)
    {
        if(!Regex.IsMatch(path,@"^[a-zA-Z]:\\") || path.IndexOf(':',2)>=0 ||
           !String.Equals(path,Path.GetFullPath(path),StringComparison.OrdinalIgnoreCase) ||
           new DriveInfo(Path.GetPathRoot(path)).DriveType!=DriveType.Fixed)
            throw new InvalidDataException("只支持本机固定磁盘上的普通路径。");
        for(string p=path;p!=null;p=Path.GetDirectoryName(p)) {
            try {
                if((File.GetAttributes(p)&FileAttributes.ReparsePoint)!=0)
                    throw new InvalidDataException("路径中含链接或重解析点，已停止。");
            } catch(FileNotFoundException) {} catch(DirectoryNotFoundException) {}
        }
    }
    static FileStream Read(string path)
    {
        Local(path);
        return new FileStream(path,FileMode.Open,FileAccess.Read,FileShare.Read);
    }
    static string Digest(string path)
    {
        using(var f=Read(path)) return Trust.Hash(f);
    }
    static void WriteNew(Stream source,string destination)
    {
        Local(destination);
        using(var writer=new FileStream(destination,FileMode.CreateNew,FileAccess.Write,FileShare.None)) {
            source.Position=0;
            source.CopyTo(writer);
            writer.Flush(true);
        }
    }
    string Temp(string suffix)
    {
        return Path.Combine(Root,Guid.NewGuid().ToString("N")+suffix);
    }
    void CheckPaths()
    {
        Local(Root); Local(App); Local(previous); Local(receipt); Local(Link);
        if(File.Exists(previous)) throw new InvalidDataException("发现未清理的上一版，请先按 M6.5.1 指南核对并恢复，禁止覆盖。");
    }
    static void Match(string actual,string expected)
    {
        if(!String.Equals(actual,expected,StringComparison.OrdinalIgnoreCase))
            throw new InvalidDataException("文件校验失败，已停止。");
    }
    Version Installed()
    {
        using(var f=Read(App)) {
            if(Package.Pin.Length==0) Match(Trust.Hash(f),Package.Hash);
            else Trust.CheckPublisher(f);
            return Trust.Desktop(f);
        }
    }
    static void Closed(string path)
    {
        // Windows can retain an image mapping briefly after the smoke process exits.
        // Only retry sharing/lock violations. Never stop the user's desktop.
        for(int i=0;;i++) {
            try {
                using(new FileStream(path,FileMode.Open,FileAccess.ReadWrite,FileShare.None)) {}
                return;
            } catch(IOException e) {
                int code=e.HResult & 0xffff;
                if(i>=30 || (code!=32 && code!=33)) throw;
                System.Threading.Thread.Sleep(100);
            }
        }
    }
    static bool Smoke(string path)
    {
        var start=new ProcessStartInfo(path,"--smoke") {
            UseShellExecute=false,CreateNoWindow=true,WorkingDirectory=Path.GetDirectoryName(path)
        };
        using(var child=Process.Start(start)) {
            if(!child.WaitForExit(25000)) {
                // Only our own isolated smoke process, never a desktop session.
                child.Kill(); child.WaitForExit(5000);
                return false;
            }
            return child.ExitCode==0;
        }
    }
    static void CheckedRun(string path,string expected)
    {
        using(var f=Read(path)) {
            Match(Trust.Hash(f),expected);
            Trust.Desktop(f);
            if(Package.Pin.Length!=0) Trust.CheckPublisher(f);
            if(!Smoke(path)) throw new InvalidDataException("桌面启动自检失败，请核实 WebView2。");
        }
    }
    void Shortcut()
    {
        string temp=Temp(".lnk");
        object shell=null, link=null;
        try {
            shell=Activator.CreateInstance(Type.GetTypeFromProgID("WScript.Shell",true));
            link=shell.GetType().InvokeMember("CreateShortcut",BindingFlags.InvokeMethod,null,shell,new object[]{temp});
            link.GetType().InvokeMember("TargetPath",BindingFlags.SetProperty,null,link,new object[]{App});
            link.GetType().InvokeMember("WorkingDirectory",BindingFlags.SetProperty,null,link,new object[]{Root});
            link.GetType().InvokeMember("Save",BindingFlags.InvokeMethod,null,link,null);
            using(var input=Read(temp)) {
                string digest=Trust.Hash(input);
                using(var bytes=new MemoryStream(Encoding.ASCII.GetBytes(digest))) WriteNew(bytes,receipt);
                try { WriteNew(input,Link); }
                catch { File.Delete(receipt); throw; }
            }
        } finally {
            if(link!=null) Marshal.FinalReleaseComObject(link);
            if(shell!=null) Marshal.FinalReleaseComObject(shell);
            File.Delete(temp);
        }
    }
    internal void Install()
    {
        CheckPaths();
        if(File.Exists(App)||File.Exists(receipt)||File.Exists(Link))
            throw new InvalidDataException("已有同名程序或快捷方式，不会覆盖。请核对来源。");
        Directory.CreateDirectory(Root);
        string stage=Temp(".exe");
        try {
            using(var src=Assembly.GetExecutingAssembly().GetManifestResourceStream("Desktop"))
                WriteNew(src,stage);
            Match(Digest(stage),Package.Hash);
            File.Move(stage,App);
            try {
                CheckedRun(App,Package.Hash);
                Shortcut();
            } catch {
                if(Digest(App)==Package.Hash) File.Delete(App);
                throw;
            }
        } finally { File.Delete(stage); }
    }
    internal bool Remove()
    {
        CheckPaths();
        Installed(); Closed(App);
        bool preserve=File.Exists(Link) && (!File.Exists(receipt) || new FileInfo(receipt).Length!=64 ||
            Digest(Link)!=File.ReadAllText(receipt));
        File.Delete(App);
        if(!preserve) File.Delete(Link);
        if(File.Exists(receipt) && new FileInfo(receipt).Length==64 &&
           Regex.IsMatch(File.ReadAllText(receipt),"^[0-9A-F]{64}$")) File.Delete(receipt);
        if(Directory.GetFileSystemEntries(Root).Length==0) Directory.Delete(Root,false);
        return preserve;
    }
    FileStream Snapshot()
    {
        Local(Database);
        foreach(string ext in new[]{"-wal","-shm","-journal"}) {
            Local(Database+ext);
            if(File.Exists(Database+ext)) throw new InvalidDataException("工作区存在事务文件，请先退出 M6.5.1 并核实数据。");
        }
        if(!File.Exists(Database)) return null;
        var db=new FileStream(Database,FileMode.Open,FileAccess.Read,FileShare.None);
        try {
            if(db.Length<100 || db.Length>16*1024*1024) throw new InvalidDataException("工作区大小异常。");
            string copy=Database+".preupgrade-"+Guid.NewGuid().ToString("N")+".bak";
            WriteNew(db,copy);
            Match(Digest(copy),Trust.Hash(db));
            return db;
        } catch { db.Dispose(); throw; }
    }
    // A lock on the encrypted workspace spans replacement and the isolated smoke check.
    // No migration or production account is opened during this operation.
    internal void ReplaceChecked(string stage,string hash,Action<string,string> verify)
    {
        string old=Digest(App);
        using(Snapshot()) {
            Closed(App);
            File.Replace(stage,App,previous);
            try {
                Match(Digest(previous),old);
                verify(App,hash);
            } catch {
                Match(Digest(previous),old);
                Closed(App);
                File.Replace(previous,App,null);
                Match(Digest(App),old);
                throw new InvalidDataException("升级后验证失败，已回退并核对原程序。");
            }
            File.Delete(previous);
        }
    }
    internal void Upgrade(string source,string expected,Func<Version,Version,bool> confirm)
    {
        CheckPaths();
        if(Package.Pin.Length!=64) throw new InvalidDataException("本机测试包未设置发布证书，升级已禁用。");
        if(!Regex.IsMatch(expected,@"\A[0-9a-fA-F]{64}\z")) throw new InvalidDataException("请填写独立核实的 SHA-256。");
        Version current=Installed(),next;
        string stage=Temp(".exe");
        try {
            using(var f=Read(source)) {
                if(f.Length<1 || f.Length>200*1024*1024) throw new InvalidDataException("升级文件大小异常。");
                WriteNew(f,stage);
            }
            using(var f=Read(stage)) {
                Match(Trust.Hash(f),expected);
                Trust.CheckPublisher(f);
                next=Trust.Desktop(f);
                Trust.Newer(current,next);
                if(!confirm(current,next)) return;
            }
            if(Installed()!=current) throw new InvalidDataException("已安装版本发生变化，请重新检查。");
            Match(Digest(stage),expected);
            ReplaceChecked(stage,expected,CheckedRun);
        } finally { File.Delete(stage); }
    }
}
