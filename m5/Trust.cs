using System;
using System.Diagnostics;
using System.IO;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Security.Cryptography.X509Certificates;

static class Trust
{
    [StructLayout(LayoutKind.Sequential)]
    struct Subject { public uint Size; public IntPtr Path, Handle, Known; }
    [StructLayout(LayoutKind.Sequential)]
    struct Data {
        public uint Size;
        public IntPtr Policy, Client;
        public uint UI, Revocation, Choice;
        public IntPtr File;
        public uint Action;
        public IntPtr State, Url;
        public uint Flags, Context;
        public IntPtr Settings;
    }
    [StructLayout(LayoutKind.Sequential)]
    struct Certificate { public uint Size; public IntPtr Context; }
    [DllImport("wintrust.dll",ExactSpelling=true)] static extern int WinVerifyTrust(IntPtr hwnd,ref Guid policy,ref Data data);
    [DllImport("wintrust.dll")] static extern IntPtr WTHelperProvDataFromStateData(IntPtr state);
    [DllImport("wintrust.dll")] static extern IntPtr WTHelperGetProvSignerFromChain(IntPtr provider,uint index,bool counter,uint counterIndex);
    [DllImport("wintrust.dll")] static extern IntPtr WTHelperGetProvCertFromChain(IntPtr signer,uint index);

    internal static string Hash(Stream input)
    {
        input.Position=0;
        using(var sha=SHA256.Create()) return BitConverter.ToString(sha.ComputeHash(input)).Replace("-","");
    }

    // Pin the leaf returned by the *verified* signer chain. No network downloads,
    // no UI, fail closed when local revocation evidence is unavailable.
    internal static string VerifiedSigner(FileStream input)
    {
        Guid action=new Guid("00AAC56B-CD44-11d0-8CC2-00C04FC295EE");
        var file=new Subject {
            Size=(uint)Marshal.SizeOf(typeof(Subject)),Path=Marshal.StringToCoTaskMemUni(input.Name),
            Handle=input.SafeFileHandle.DangerousGetHandle()
        };
        var data=new Data {
            Size=(uint)Marshal.SizeOf(typeof(Data)),UI=2,Revocation=1,Choice=1,
            File=Marshal.AllocHGlobal((int)file.Size),Action=1,Flags=0x1000|0x80|0x2000
        };
        try {
            Marshal.StructureToPtr(file,data.File,false);
            if(WinVerifyTrust(new IntPtr(-1),ref action,ref data)!=0 || data.State==IntPtr.Zero)
                throw new InvalidDataException("Windows 未能验证签名、证书链或吊销状态。");
            IntPtr provider=WTHelperProvDataFromStateData(data.State);
            IntPtr signer=provider==IntPtr.Zero ? IntPtr.Zero : WTHelperGetProvSignerFromChain(provider,0,false,0);
            IntPtr ptr=signer==IntPtr.Zero ? IntPtr.Zero : WTHelperGetProvCertFromChain(signer,0);
            if(ptr==IntPtr.Zero) throw new InvalidDataException("未取得已验证的签名证书。");
            var cert=(Certificate)Marshal.PtrToStructure(ptr,typeof(Certificate));
            using(var leaf=new X509Certificate2(cert.Context))
            using(var stream=new MemoryStream(leaf.RawData)) return Hash(stream);
        } finally {
            data.Action=2;
            if(data.State!=IntPtr.Zero) WinVerifyTrust(new IntPtr(-1),ref action,ref data);
            GC.KeepAlive(input);
            Marshal.FreeHGlobal(data.File);
            Marshal.FreeCoTaskMem(file.Path);
        }
    }

    internal static Version Desktop(FileStream file)
    {
        var v=FileVersionInfo.GetVersionInfo(file.Name);
        Version version;
        if(v.ProductName!="YamiVPS" || v.FileDescription!="YamiVPS Desktop" ||
           !Version.TryParse(v.FileVersion,out version) || version.Revision<0 || version.Major!=6)
            throw new InvalidDataException("文件不是兼容的 YamiVPS M6.5.1 桌面程序。");
        return version;
    }

    internal static void CheckPublisher(FileStream f)
    {
        if(Package.Pin.Length!=64 || VerifiedSigner(f)!=Package.Pin)
            throw new InvalidDataException("缺少受信任的发布证书或签名者不匹配，已禁止升级。");
    }

    internal static void Newer(Version current,Version next)
    {
        if(next<=current) throw new InvalidDataException("拒绝同版本覆盖或降级。");
    }
}
