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

    [StructLayout(LayoutKind.Sequential)]
    struct Signer {
        public uint Size;
        public System.Runtime.InteropServices.ComTypes.FILETIME AsOf;
        public uint Certificates;
        public IntPtr Chain;
        public uint Type;
        public IntPtr Info;
        public uint Error, CounterCount;
        public IntPtr Counters, ChainContext;
    }
    [StructLayout(LayoutKind.Sequential)]
    struct Blob { public uint Size; public IntPtr Data; }
    [StructLayout(LayoutKind.Sequential)]
    struct Algorithm { public IntPtr Oid; public Blob Parameters; }
    [StructLayout(LayoutKind.Sequential)]
    struct MessageSigner {
        public uint Version;
        public Blob Issuer, Serial;
        public Algorithm Digest, Encryption;
        public Blob Signature;
        public Attributes SignedAttributes, UnsignedAttributes;
    }
    [StructLayout(LayoutKind.Sequential)]
    struct Attributes { public uint Count; public IntPtr Items; }
    [StructLayout(LayoutKind.Sequential)]
    struct AttributeInfo { public IntPtr Oid; public uint Count; public IntPtr Values; }
    [StructLayout(LayoutKind.Sequential)]
    struct ChainStatus { public uint Size, Error, Info, Count; }
    [StructLayout(LayoutKind.Sequential)]
    struct TimestampContext { public Blob Encoded; public IntPtr Info; }
    [StructLayout(LayoutKind.Sequential)]
    struct TimestampInfo {
        public uint Version;
        public IntPtr Policy;
        public Algorithm Digest;
        public Blob Imprint, Serial;
        public System.Runtime.InteropServices.ComTypes.FILETIME Time;
    }
    [DllImport("crypt32.dll",ExactSpelling=true)]
    static extern bool CryptVerifyTimeStampSignature(IntPtr token,uint size,IntPtr signature,uint length,
        IntPtr store,out IntPtr context,out IntPtr certificate,IntPtr outputStore);
    [DllImport("crypt32.dll",ExactSpelling=true)] static extern void CryptMemFree(IntPtr pointer);
    [DllImport("crypt32.dll",ExactSpelling=true)] static extern bool CertFreeCertificateContext(IntPtr certificate);

    internal const string SignatureError="Windows 未能验证签名、证书链或吊销状态。";
    internal const string TimestampError="无法验证签名的可信时间戳。请检查系统时间并获取带有可信时间戳的正式安装包。";
    const string Rfc3161="1.3.6.1.4.1.311.3.3.1";
    const string Sha256="2.16.840.1.101.3.4.2.1";
    const string Timestamping="1.3.6.1.5.5.7.3.8";

    static void RequireTime(bool ok) {
        if(!ok) throw new InvalidDataException(TimestampError);
    }

    // Structures with a cbStruct/cbSize prefix may grow in future Windows versions.
    static T Read<T>(IntPtr ptr) where T:struct {
        RequireTime(ptr!=IntPtr.Zero);
        return (T)Marshal.PtrToStructure(ptr,typeof(T));
    }
    static T Sized<T>(IntPtr ptr) where T:struct {
        RequireTime(ptr!=IntPtr.Zero && Marshal.ReadInt32(ptr)>=Marshal.SizeOf(typeof(T)));
        return Read<T>(ptr);
    }
    static Signer TrustedSigner(IntPtr pointer) {
        var signer=Sized<Signer>(pointer);
        RequireTime(signer.Error==0 && signer.Certificates!=0 && signer.Chain!=IntPtr.Zero);
        var status=Sized<ChainStatus>(signer.ChainContext);
        RequireTime(status.Error==0 && status.Count!=0);
        return signer;
    }
    static X509Certificate2 Leaf(IntPtr signer) {
        var cert=Sized<Certificate>(WTHelperGetProvCertFromChain(signer,0));
        RequireTime(cert.Context!=IntPtr.Zero);
        return new X509Certificate2(cert.Context);
    }
    static long FileTime(System.Runtime.InteropServices.ComTypes.FILETIME t) {
        return ((long)t.dwHighDateTime<<32) | (uint)t.dwLowDateTime;
    }

    // YamiVPS release format: exactly one RFC 3161 token on this primary signature.
    // A signingTime attribute or a legacy Authenticode countersignature is insufficient.
    static Blob Token(Attributes attrs) {
        RequireTime(attrs.Count==1);
        var attr=Read<AttributeInfo>(attrs.Items);
        RequireTime(Marshal.PtrToStringAnsi(attr.Oid)==Rfc3161 && attr.Count==1);
        var token=Read<Blob>(attr.Values);
        RequireTime(token.Data!=IntPtr.Zero && token.Size>0);
        return token;
    }

    internal static void CheckTime(long time,long asOf,long now,long from,long until,long tsaFrom,long tsaUntil) {
        RequireTime(time>0 && time==asOf && time<=now && time>=from && time<=until &&
                    time>=tsaFrom && time<=tsaUntil);
    }

    static void VerifyTimestamp(Signer signer,X509Certificate2 publisher,X509Certificate2 trustedTsa) {
        var msg=Read<MessageSigner>(signer.Info);
        var token=Token(msg.UnsignedAttributes);
        RequireTime(msg.Signature.Size!=0 && msg.Signature.Data!=IntPtr.Zero);
        IntPtr context=IntPtr.Zero,certificate=IntPtr.Zero;
        try {
            // Verify the token against the actual publisher signature, not the file digest.
            RequireTime(CryptVerifyTimeStampSignature(token.Data,token.Size,msg.Signature.Data,
                msg.Signature.Size,IntPtr.Zero,out context,out certificate,IntPtr.Zero));
            var ts=Read<TimestampInfo>(Read<TimestampContext>(context).Info);
            RequireTime(certificate!=IntPtr.Zero && ts.Version==1 && ts.Imprint.Size==32 &&
                        Marshal.PtrToStringAnsi(ts.Digest.Oid)==Sha256);
            using(var tsa=new X509Certificate2(certificate)) {
                // CryptVerifyTimeStampSignature alone does not establish TSA trust.
                // Bind its signer to the exact counter-chain validated by WinVerifyTrust.
                RequireTime(tsa.GetRawCertDataString()==trustedTsa.GetRawCertDataString());
                var eku=tsa.Extensions["2.5.29.37"] as X509EnhancedKeyUsageExtension;
                RequireTime(eku!=null && eku.Critical && eku.EnhancedKeyUsages.Count==1 &&
                            eku.EnhancedKeyUsages[0].Value==Timestamping);
                CheckTime(FileTime(ts.Time),FileTime(signer.AsOf),DateTime.UtcNow.ToFileTimeUtc(),
                    publisher.NotBefore.ToFileTimeUtc(),publisher.NotAfter.ToFileTimeUtc(),
                    tsa.NotBefore.ToFileTimeUtc(),tsa.NotAfter.ToFileTimeUtc());
            }
        } finally {
            if(certificate!=IntPtr.Zero) CertFreeCertificateContext(certificate);
            if(context!=IntPtr.Zero) CryptMemFree(context);
        }
    }

    internal static string Hash(Stream input)
    {
        input.Position=0;
        using(var sha=SHA256.Create()) return BitConverter.ToString(sha.ComputeHash(input)).Replace("-","");
    }

    // Pin the leaf returned by the *verified* signer chain. No network downloads,
    // no UI, fail closed when local revocation evidence is unavailable.
    internal static string VerifiedSigner(FileStream input,string verifiedPath=null)
    {
        Guid action=new Guid("00AAC56B-CD44-11d0-8CC2-00C04FC295EE");
        var file=new Subject {
            Size=(uint)Marshal.SizeOf(typeof(Subject)),Path=Marshal.StringToCoTaskMemUni(verifiedPath??input.Name),
            Handle=input.SafeFileHandle.DangerousGetHandle()
        };
        var data=new Data {
            Size=(uint)Marshal.SizeOf(typeof(Data)),UI=2,Revocation=1,Choice=1,
            File=Marshal.AllocHGlobal((int)file.Size),Action=1,Flags=0x1000|0x80|0x2000
        };
        try {
            Marshal.StructureToPtr(file,data.File,false);
            if(WinVerifyTrust(new IntPtr(-1),ref action,ref data)!=0 || data.State==IntPtr.Zero)
                throw new InvalidDataException(SignatureError);
            IntPtr provider=WTHelperProvDataFromStateData(data.State);
            if(provider==IntPtr.Zero) throw new InvalidDataException(SignatureError);
            IntPtr primary=WTHelperGetProvSignerFromChain(provider,0,false,0);
            var signer=TrustedSigner(primary);
            RequireTime(signer.CounterCount==1 && signer.Counters!=IntPtr.Zero);
            IntPtr counter=WTHelperGetProvSignerFromChain(provider,0,true,0);
            RequireTime(TrustedSigner(counter).Type==0x10); // SGNR_TYPE_TIMESTAMP
            using(var leaf=Leaf(primary))
            using(var tsa=Leaf(counter)) {
                VerifyTimestamp(signer,leaf,tsa);
                using(var stream=new MemoryStream(leaf.RawData)) return Hash(stream);
            }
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
