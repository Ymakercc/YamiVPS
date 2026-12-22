using System;
using System.IO;
using System.Security.AccessControl;
using System.Security.Principal;
using System.Runtime.InteropServices;
using Microsoft.Win32.SafeHandles;
using System.Text;

internal static class Files
{
    [StructLayout(LayoutKind.Sequential)]
    struct Info {
        public uint Attr;
        public System.Runtime.InteropServices.ComTypes.FILETIME Created,Access,Written;
        public uint Volume,High,Low,Links,IndexHigh,IndexLow;
    }
    [DllImport("kernel32.dll",CharSet=CharSet.Unicode,SetLastError=true)]
    static extern SafeFileHandle CreateFile(string path,uint access,uint share,IntPtr security,uint create,uint flags,IntPtr template);
    [DllImport("kernel32.dll")] static extern bool GetFileInformationByHandle(SafeFileHandle h,out Info info);
    [DllImport("kernel32.dll",CharSet=CharSet.Unicode)]
    static extern uint GetFinalPathNameByHandle(SafeFileHandle h,StringBuilder path,uint max,uint flags);
    [DllImport("kernel32.dll")]
    static extern bool SetFileInformationByHandle(SafeFileHandle h,int kind,ref int value,int size);
    internal static readonly string User=WindowsIdentity.GetCurrent().User.Value;
    internal static void Require(bool ok,string code) { if(!ok) throw new InvalidDataException(code); }
    internal static bool Exists(string path) {
        try { File.GetAttributes(path);return true; }
        catch(FileNotFoundException){return false;}
        catch(DirectoryNotFoundException){return false;}
    }
    static void Access(FileSystemSecurity acl) {
        string owner=acl.GetOwner(typeof(SecurityIdentifier)).Value;
        Require(owner==User || owner=="S-1-5-18" || owner=="S-1-5-32-544","ACL");
        foreach(FileSystemAccessRule rule in acl.GetAccessRules(true,true,typeof(SecurityIdentifier))) {
            if(rule.AccessControlType!=AccessControlType.Allow || (rule.PropagationFlags & PropagationFlags.InheritOnly)!=0) continue;
            string sid=rule.IdentityReference.Value;
            if(sid==User || sid=="S-1-5-18" || sid=="S-1-5-32-544" || sid=="S-1-3-0")continue;
            const FileSystemRights writes=FileSystemRights.Write|FileSystemRights.Delete|FileSystemRights.ChangePermissions|
                FileSystemRights.TakeOwnership|FileSystemRights.DeleteSubdirectoriesAndFiles;
            Require((rule.FileSystemRights & writes)==0,"ACL");
        }
    }
    internal static void Local(string path) {
        Require(!String.IsNullOrEmpty(path) && path.Length>3 && path[1]==':' && path[2]=='\\' &&
            path.IndexOf(':',2)<0 && path==Path.GetFullPath(path) &&
            new DriveInfo(Path.GetPathRoot(path)).DriveType==DriveType.Fixed,"PATH");
        for(string p=path;p!=null;p=Path.GetDirectoryName(p)) {
            if(!Exists(p))continue;
            Require((File.GetAttributes(p)&FileAttributes.ReparsePoint)==0,"PATH");
        }
    }
    internal static void Parent(string path) {
        Local(path);
        string dir=Path.GetDirectoryName(path);
        while(!Directory.Exists(dir))dir=Path.GetDirectoryName(dir);
        Access(Directory.GetAccessControl(dir));
    }
    internal static void NewFile(string path) {
        Parent(path);
        Require(!Exists(path),"OCCUPIED");
    }
    // The name alone is not a lock. Only a live, exclusive handle to a
    // verified, empty file in the user's own profile allows maintenance.
    internal static SafeFileHandle ProfileLock(string path) {
        Parent(path);
        var h=CreateFile(path,0xc0000000u,0,IntPtr.Zero,4,0x00200000,IntPtr.Zero);
        int error=Marshal.GetLastWin32Error();
        try {
            if(h.IsInvalid)throw new InvalidDataException(error==32?"BUSY":"LOCK");
            Info i;
            string actual=Identity(h);
            var name=new StringBuilder(2048);
            Require(actual.Length>0 && GetFileInformationByHandle(h,out i) && i.Links==1 &&
                (i.Attr&0x410)==0 && i.High==0 && i.Low==0 &&
                GetFinalPathNameByHandle(h,name,2048,0)>0 &&
                String.Equals(name.ToString(),@"\\?\"+path,StringComparison.OrdinalIgnoreCase),"LOCK");
            Access(File.GetAccessControl(path));
            return h;
        } catch { h.Dispose();throw; }
    }
    internal static FileStream Open(string path,bool remove=false) {
        return OpenChecked(path,remove,false);
    }
    internal static FileStream OpenForRetirement(string path) {
        return OpenChecked(path,true,true);
    }
    static FileStream OpenChecked(string path,bool remove,bool retire) {
        Parent(path);
        uint access=0x80000000u|(remove?0x10000u:0u)|(retire?0x40000000u:0u);
        var h=CreateFile(path,access,retire?0u:1u,IntPtr.Zero,3,0x00200000,IntPtr.Zero);
        try {
            Info info;
            var name=new StringBuilder(2048);
            Require(!h.IsInvalid && GetFileInformationByHandle(h,out info) && info.Links==1 &&
                (info.Attr&0x410)==0 && GetFinalPathNameByHandle(h,name,2048,0)>0 &&
                String.Equals(name.ToString(),@"\\?\"+path,StringComparison.OrdinalIgnoreCase),"IDENTITY");
            Access(File.GetAccessControl(path));
            return new FileStream(h,retire?FileAccess.ReadWrite:FileAccess.Read);
        } catch { h.Dispose();throw; }
    }
    // A FileStream constructed from a SafeFileHandle has no reliable Name.
    internal static string PathOf(FileStream file) {
        var path=new StringBuilder(4096);
        uint n=GetFinalPathNameByHandle(file.SafeFileHandle,path,4096,0);
        Require(n>4 && n<4096 && path.ToString().StartsWith(@"\\?\",StringComparison.Ordinal),"PATH");
        string value=path.ToString().Substring(4);
        Local(value);
        return value;
    }
    internal static string Hash(string path) { using(var f=Open(path))return Trust.Hash(f); }
    // Pin both stage directories while verifying and deleting their contents.
    internal static SafeFileHandle StageDirectory(string path,bool remove) {
        Parent(path);
        var h=CreateFile(path,0x80u|(remove?0x10000u:0u),3,IntPtr.Zero,3,0x02200000,IntPtr.Zero);
        try {
            Info info;
            var name=new StringBuilder(2048);
            Require(!h.IsInvalid && GetFileInformationByHandle(h,out info) && (info.Attr&0x410)==0x10 &&
                GetFinalPathNameByHandle(h,name,2048,0)>0 &&
                String.Equals(name.ToString(),@"\\?\"+path,StringComparison.OrdinalIgnoreCase),"IDENTITY");
            Access(Directory.GetAccessControl(path));
            return h;
        } catch {h.Dispose();throw;}
    }
    internal static string Identity(SafeFileHandle handle) {
        Info info;
        Require(GetFileInformationByHandle(handle,out info) && ((info.Attr&16)!=0 || info.Links==1),"IDENTITY");
        return String.Format("{0:X8}{1:X8}{2:X8}{3:X8}{4:X8}",info.Volume,info.IndexHigh,info.IndexLow,
            info.Created.dwHighDateTime,info.Created.dwLowDateTime);
    }
    internal static void DeleteOpened(SafeFileHandle handle) {
        int yes=1;
        Require(SetFileInformationByHandle(handle,4,ref yes,4),"BUSY");
    }
    internal static void Remove(string path,string digest) {
        using(var f=Open(path,true)) {
            Require(Trust.Hash(f)==digest,"CHANGED");
            DeleteOpened(f.SafeFileHandle);
        }
    }
    internal static void Write(Stream data,string path) {
        NewFile(path);
        using(var f=new FileStream(path,FileMode.CreateNew,FileAccess.Write,FileShare.None)) {
            data.Position=0;data.CopyTo(f);f.Flush(true);
        }
    }
    internal static long Need(long payload,long setup) {
        long n=checked(payload+setup+1024*1024);
        return checked(n+Math.Max(n/10,64L<<20));
    }
}
