// Build tool. Use the framework compiler's VERSIONINFO before signing the Go PE.
using System;
using System.ComponentModel;
using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Reflection;
[assembly: AssemblyProduct("YamiVPS")]
[assembly: AssemblyTitle("YamiVPS Desktop")]
#if CURRENT
[assembly: AssemblyFileVersion("1.0.0.0")]
#else
[assembly: AssemblyFileVersion("6.5.1.0")]
#endif
class Stamp
{
    [DllImport("kernel32.dll",SetLastError=true)] static extern IntPtr FindResource(IntPtr module, IntPtr name, IntPtr kind);
    [DllImport("kernel32.dll",SetLastError=true)] static extern uint SizeofResource(IntPtr module, IntPtr info);
    [DllImport("kernel32.dll",SetLastError=true)] static extern IntPtr LoadResource(IntPtr module, IntPtr info);
    [DllImport("kernel32.dll",SetLastError=true)] static extern IntPtr LockResource(IntPtr data);
    static void Main(string[] args)
    {
        IntPtr self=Process.GetCurrentProcess().MainModule.BaseAddress;
        IntPtr kind=new IntPtr(16), name=new IntPtr(1);
        IntPtr info=FindResource(self,name,kind);
        uint length=SizeofResource(self,info);
        IntPtr data=LockResource(LoadResource(self,info));
        if (length==0 || data==IntPtr.Zero) throw new Win32Exception();
        byte[] bytes=new byte[length];
        Marshal.Copy(data,bytes,0,bytes.Length);
        // Minimal AMD64 COFF: one .rsrc section, one ADDR32NB relocation.
        // A resource directory with a single numeric entry occupies 24 bytes.
        uint size=88+length;
        using(var w=new System.IO.BinaryWriter(System.IO.File.Create(args[0]))) {
            w.Write((ushort)0x8664); w.Write((ushort)1); w.Write(0u);
            w.Write(60+size+10); w.Write(1u); w.Write(0u);
            byte[] nameBytes=System.Text.Encoding.ASCII.GetBytes(".rsrc\0\0\0");
            w.Write(nameBytes); w.Write(0L); w.Write(size);
            w.Write(60u); w.Write(60+size); w.Write(0u); w.Write(1u); w.Write(0x40300040u);
            Directory(w,16,0x80000018);
            Directory(w,1,0x80000030);
            Directory(w,0,72);
            w.Write(88u); w.Write(length); w.Write(0L);
            w.Write(bytes);
            w.Write(72u); w.Write(0u); w.Write((ushort)3);
            w.Write(nameBytes); w.Write(0u); w.Write(1u); w.Write((ushort)3);
            w.Write(4u);
        }
    }
    static void Directory(System.IO.BinaryWriter w,uint id,uint offset)
    {
        w.Write(0L); w.Write(0u); w.Write(0x10000u);
        w.Write(id); w.Write(offset);
    }
}
