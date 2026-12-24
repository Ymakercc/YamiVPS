using System;
using System.IO;
using System.Threading;
using Microsoft.Win32;
using Microsoft.Win32.SafeHandles;
using System.Security.Principal;
using System.Diagnostics;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Security.Cryptography.X509Certificates;
using System.Collections.Generic;

internal sealed class Layout {
    internal readonly string Root,App,Remove,Menu,Desk,Receipt,Data,Lock,Helper,LockFile;
    internal Layout(string local,string menu,string desk,string product) {
        Root=Path.Combine(local,"Programs",Edition.Name);
        Data=Path.Combine(local,"YamiVPS",Edition.Workspace);
        App=Path.Combine(Root,"YamiVPS.exe");
        Remove=Path.Combine(Root,"Uninstall.exe");
        Menu=Path.Combine(menu,Edition.Title+".lnk");
        Desk=Path.Combine(desk,Edition.Title+".lnk");
        Receipt=Path.Combine(Root,"install.sha256");
        Helper=HelperFor(Package.Hash);
        LockFile=Path.Combine(local,product+".lock");
        Lock=@"Global\"+product+"."+Files.User;
    }
    internal string HelperFor(string digest){
        return Path.Combine(Path.GetDirectoryName(Root),Edition.Name+"-Maintenance-"+digest+".exe");
    }
    internal static Layout Current() {
        return new Layout(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
            Environment.GetFolderPath(Environment.SpecialFolder.Programs),
            Environment.GetFolderPath(Environment.SpecialFolder.DesktopDirectory),Edition.Lock);
    }
    static bool OurOwner(SafeWaitHandle h){
        var owner=Owner(h);
        return owner==Files.User || owner=="S-1-5-18" || owner=="S-1-5-32-544";
    }
    internal IDisposable Enter() {
        var file=Files.ProfileLock(LockFile);
        try {return new ProfileLease(file,LegacyGuard());}
        catch {file.Dispose();throw;}
    }
    // Companion for old RC1 binaries. A foreign mutex must not act as an
    // authority over the profile. Keep its name occupied until release.
    [DllImport("kernel32.dll",CharSet=CharSet.Unicode,SetLastError=true)]
    static extern SafeWaitHandle CreateMutex(IntPtr attributes,bool own,string name);
    [DllImport("kernel32.dll",CharSet=CharSet.Unicode,SetLastError=true)]
    static extern SafeWaitHandle OpenMutex(uint access,bool inherit,string name);
    SafeWaitHandle LegacyGuard(){
        var h=CreateMutex(IntPtr.Zero,false,Lock);
        int error=Marshal.GetLastWin32Error();
        try {
            if(!h.IsInvalid && error!=183)return h;
            if(h.IsInvalid){
                if(error==6)return h; // different object type, not an older client
                Files.Require(error==5,"LOCK");
                // Use the owner's READ_CONTROL right directly, as in claimProfile.
                h.Dispose();h=OpenMutex(0x20000,false,Lock);
                if(h.IsInvalid && Marshal.GetLastWin32Error()==5){
                    // Pin a synchronizable name, then recheck. A private
                    // foreign object can deny even SYNCHRONIZE. The verified
                    // per-profile file is still held throughout this lease.
                    h.Dispose();h=OpenMutex(0x100000,false,Lock);
                    Files.Require(!h.IsInvalid || Marshal.GetLastWin32Error()==5,"LOCK");
                    var readable=OpenMutex(0x20000,false,Lock);
                    if(readable.IsInvalid && Marshal.GetLastWin32Error()==5){
                        readable.Dispose();return h;
                    }
                    h.Dispose();h=readable;
                }
                Files.Require(!h.IsInvalid,"LOCK");
            }
            Files.Require(!OurOwner(h),"BUSY");
            return h;
        } catch {h.Dispose();throw;}
    }
    [DllImport("advapi32.dll")]
    static extern uint GetSecurityInfo(SafeWaitHandle handle,int type,uint info,out IntPtr owner,IntPtr group,IntPtr dacl,IntPtr sacl,out IntPtr descriptor);
    [DllImport("kernel32.dll")]static extern IntPtr LocalFree(IntPtr value);
    static string Owner(SafeWaitHandle h) {
        IntPtr owner,descriptor;
        Files.Require(GetSecurityInfo(h,6,1,out owner,IntPtr.Zero,IntPtr.Zero,IntPtr.Zero,out descriptor)==0,"LOCK");
        try {return new SecurityIdentifier(owner).Value;}
        finally {LocalFree(descriptor);}
    }
    sealed class ProfileLease:IDisposable {
        readonly SafeFileHandle file;
        readonly SafeWaitHandle companion;
        internal ProfileLease(SafeFileHandle f,SafeWaitHandle m){file=f;companion=m;}
        public void Dispose(){companion.Dispose();file.Dispose();}
    }
}
internal interface Registration {
    bool Present();
    string[] Names();
    void Add(Dictionary<string,string> values);
    bool Matches(Dictionary<string,string> values);
    void Remove(Dictionary<string,string> values);
}
internal sealed class CurrentUser : Registration {
    const string Key=@"Software\Microsoft\Windows\CurrentVersion\Uninstall\"+Edition.Name;
    [DllImport("advapi32.dll",CharSet=CharSet.Unicode)]
    static extern int RegCreateKeyEx(IntPtr root,string name,int reserved,string kind,int options,int rights,IntPtr attr,out IntPtr key,out int disposition);
    [DllImport("advapi32.dll")] static extern int RegCloseKey(IntPtr key);
    public bool Present(){using(var k=Registry.CurrentUser.OpenSubKey(Key))return k!=null;}
    public string[] Names(){
        using(var k=Registry.CurrentUser.OpenSubKey(Key)){
            Files.Require(k!=null && k.SubKeyCount==0 && k.ValueCount<=7,"REGISTRY");
            return k.GetValueNames();
        }
    }
    public void Add(Dictionary<string,string> values) {
        IntPtr handle;int disposition;
        Files.Require(RegCreateKeyEx(new IntPtr(unchecked((int)0x80000001)),Key,0,null,0,0x2001f,IntPtr.Zero,out handle,out disposition)==0,"REGISTRY");
        RegCloseKey(handle);
        Files.Require(disposition==1,"OCCUPIED");
        var written=new Dictionary<string,string>();
        try {
            using(var k=Registry.CurrentUser.OpenSubKey(Key,true)) {
                const string anchor="ReceiptSHA256";
                k.SetValue(anchor,values[anchor],RegistryValueKind.String);
                written.Add(anchor,values[anchor]);
                k.Flush();
                foreach(var v in values) {
                    if(v.Key==anchor)continue;
                    k.SetValue(v.Key,v.Value,RegistryValueKind.String); written.Add(v.Key,v.Value);
                }
                k.Flush();
            }
            Files.Require(Matches(values),"REGISTRY");
        } catch {
            if(Matches(written))Remove(written);
            throw;
        }
    }
    public bool Matches(Dictionary<string,string> values) {
        using(var k=Registry.CurrentUser.OpenSubKey(Key)) {
            if(k==null || k.ValueCount!=values.Count || k.SubKeyCount!=0)return false;
            foreach(var v in values)if(k.GetValue(v.Key,null,RegistryValueOptions.DoNotExpandEnvironmentNames) as string!=v.Value ||
                k.GetValueKind(v.Key)!=RegistryValueKind.String)return false;
            return true;
        }
    }
    public void Remove(Dictionary<string,string> values) {
        Files.Require(Matches(values),"CHANGED");
        Registry.CurrentUser.DeleteSubKey(Key,true);
    }
}
internal static class Platform {
    [StructLayout(LayoutKind.Sequential,CharSet=CharSet.Unicode)]
    struct VersionInfo {
        public int Size,Major,Minor,Build,Platform;
        [MarshalAs(UnmanagedType.ByValTStr, SizeConst=128)] public string Name;
    }
    [DllImport("ntdll.dll")] static extern int RtlGetVersion(ref VersionInfo version);
    internal static void Check() {
        var v=new VersionInfo{Size=Marshal.SizeOf(typeof(VersionInfo))};
        Files.Require(Environment.Is64BitProcess && RtlGetVersion(ref v)==0 && v.Major==10 && v.Build>=22000,"WINDOWS");
        const string path=@"\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}";
        foreach(string root in new[]{@"HKEY_CURRENT_USER\Software",@"HKEY_LOCAL_MACHINE\Software\WOW6432Node"}) {
            Version ver;
            if(Version.TryParse(Registry.GetValue(root+path,"pv",null) as string,out ver) && ver>new Version(0,0,0,0))return;
        }
        throw new InvalidDataException("WEBVIEW");
    }
    internal static void Shortcut(string file,Layout l,bool create) {
        if(create)Files.NewFile(file);else Files.Parent(file);
        object shell=null,link=null;
        try {
            shell=Activator.CreateInstance(Type.GetTypeFromProgID("WScript.Shell",true));
            link=shell.GetType().InvokeMember("CreateShortcut",BindingFlags.InvokeMethod,null,shell,new object[]{file});
            if(create) {
                link.GetType().InvokeMember("TargetPath",BindingFlags.SetProperty,null,link,new object[]{l.App});
                link.GetType().InvokeMember("WorkingDirectory",BindingFlags.SetProperty,null,link,new object[]{l.Root});
                link.GetType().InvokeMember("Save",BindingFlags.InvokeMethod,null,link,null);
            }
            Func<string,string> get=key=>(string)link.GetType().InvokeMember(key,BindingFlags.GetProperty,null,link,null);
            Files.Require(String.Equals(get("TargetPath"),l.App,StringComparison.OrdinalIgnoreCase) &&
                String.Equals(get("WorkingDirectory"),l.Root,StringComparison.OrdinalIgnoreCase) && String.IsNullOrEmpty(get("Arguments")),"LINK");
        } finally {
            if(link!=null)Marshal.FinalReleaseComObject(link);
            if(shell!=null)Marshal.FinalReleaseComObject(shell);
        }
    }
    internal static Process Start(string path,string arg) {
        var info=new ProcessStartInfo(path,arg){WorkingDirectory=Path.GetDirectoryName(path),UseShellExecute=false,CreateNoWindow=true};
        return Process.Start(info);
    }
    internal static bool Smoke(string path) {
        using(var child=Start(path,Edition.Smoke))return WaitSmoke(child,25000);
    }
    internal static bool WaitSmoke(Process child,int timeout) {
        if(child.WaitForExit(timeout))return child.ExitCode==0;
        if(!child.HasExited)child.Kill();
        child.WaitForExit(5000);
        return false;
    }
}
internal abstract class Policy {
    internal abstract string Publisher {get;}
    internal abstract void Verify(FileStream file,bool app);
    internal virtual string VerifyRelease(FileStream file,bool app){
        throw new InvalidDataException("SIGNATURE");
    }
    internal abstract void Check();
    internal abstract bool Smoke(string path);
    internal virtual long Space(string root){return new DriveInfo(Path.GetPathRoot(root)).AvailableFreeSpace;}
}
internal sealed class Signed : Policy {
    string name;
    internal override string Publisher { get{return name;} }
    internal override void Check(){Platform.Check();}
    internal override bool Smoke(string path){return Platform.Smoke(path);}
    internal override void Verify(FileStream file,bool app) {
        Files.Require(VerifyRelease(file,app)==Product.Version,"VERSION");
    }
    internal override string VerifyRelease(FileStream file,bool app){
        string path=Files.PathOf(file);
        Files.Require(Package.Pin.Length==64 && Trust.VerifiedSigner(file,path)==Package.Pin,"SIGNATURE");
        Release.CheckMachine(file);
        var version=FileVersionInfo.GetVersionInfo(path);
        Files.Require(version.ProductName=="YamiVPS" &&
            version.FileDescription==(app?"YamiVPS Desktop":"YamiVPS Setup"),"VERSION");
        using(var cert=new X509Certificate2(X509Certificate.CreateFromSignedFile(path))) {
            using(var raw=new MemoryStream(cert.RawData))Files.Require(Trust.Hash(raw)==Package.Pin,"SIGNATURE");
            name=cert.GetNameInfo(X509NameType.SimpleName,false);
            Files.Require(!String.IsNullOrWhiteSpace(name),"SIGNATURE");
            return version.FileVersion;
        }
    }
}
