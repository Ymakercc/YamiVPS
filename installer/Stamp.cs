// Carry the framework compiler's native resources into the Go PE before signing.
using System;
using System.Collections.Generic;
using System.ComponentModel;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Runtime.InteropServices;
using System.Reflection;
[assembly: AssemblyProduct("YamiVPS")]
[assembly: AssemblyTitle("YamiVPS Desktop")]
#if PREVIEW87
[assembly: AssemblyFileVersion("0.8.8.1")]
#elif CURRENT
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
    static byte[] Resource(int type,int id)
    {
        IntPtr self=Process.GetCurrentProcess().MainModule.BaseAddress;
        IntPtr info=FindResource(self,new IntPtr(id),new IntPtr(type));
        if(info==IntPtr.Zero) throw new Win32Exception();
        uint length=SizeofResource(self,info);
        IntPtr data=LockResource(LoadResource(self,info));
        if (length==0 || data==IntPtr.Zero) throw new Win32Exception();
        byte[] bytes=new byte[length];
        Marshal.Copy(data,bytes,0,bytes.Length);
        return bytes;
    }
    static void Main(string[] args)
    {
        var types=new SortedDictionary<int,SortedDictionary<int,byte[]>>();
        types[16]=new SortedDictionary<int,byte[]>{{1,Resource(16,1)}};
#if CURRENT
        // csc assigns IDI_APPLICATION to the group. Wails expects group 3.
        var group=Resource(14,32512);
        types[14]=new SortedDictionary<int,byte[]>{{3,group}};
        var images=types[3]=new SortedDictionary<int,byte[]>();
        int count=BitConverter.ToUInt16(group,4);
        if(count==0 || group.Length!=6+14*count) throw new InvalidDataException("Invalid icon group");
        for(int i=0;i<count;i++){
            int id=BitConverter.ToUInt16(group,6+14*i+12);
            images.Add(id,Resource(3,id));
        }
#endif
        // .rsrc is a sorted type -> ID -> neutral language tree. Each leaf
        // has a 16-byte data entry with one AMD64 ADDR32NB relocation.
        var entries=types.Values.SelectMany(t=>t.Values).ToArray();
        int ids=16+8*types.Count;
        int languages=ids+16*types.Count+8*entries.Length;
        int records=languages+24*entries.Length;
        int payload=records+16*entries.Length;
        int size=payload+entries.Sum(b=>Aligned(b.Length));
        using(var w=new BinaryWriter(File.Create(args[0]))) {
            w.Write((ushort)0x8664); w.Write((ushort)1); w.Write(0u);
            w.Write(60+size+10*entries.Length); w.Write(1u); w.Write(0u);
            byte[] nameBytes=System.Text.Encoding.ASCII.GetBytes(".rsrc\0\0\0");
            w.Write(nameBytes); w.Write(0L); w.Write(size);
            w.Write(60u); w.Write(60+size); w.Write(0u); w.Write(entries.Length); w.Write(0x40300040u);
            Header(w,types.Count);
            foreach(var type in types){
                w.Write(type.Key);w.Write(0x80000000u | (uint)ids);
                ids+=16+8*type.Value.Count;
            }
            foreach(var type in types.Values){
                Header(w,type.Count);
                foreach(int id in type.Keys){
                    w.Write(id);w.Write(0x80000000u | (uint)languages);
                    languages+=24;
                }
            }
            for(int i=0;i<entries.Length;i++){
                Header(w,1);w.Write(0);w.Write(records+16*i);
            }
            foreach(var bytes in entries){
                w.Write(payload);w.Write(bytes.Length);w.Write(0L);
                payload+=Aligned(bytes.Length);
            }
            foreach(var bytes in entries){
                w.Write(bytes);w.Write(new byte[Aligned(bytes.Length)-bytes.Length]);
            }
            for(int i=0;i<entries.Length;i++){
                w.Write(records+16*i);w.Write(0u);w.Write((ushort)3);
            }
            w.Write(nameBytes); w.Write(0u); w.Write(1u); w.Write((ushort)3);
            w.Write(4u);
        }
    }
    static int Aligned(int n){return (n+3)&~3;}
    static void Header(BinaryWriter w,int count)
    {
        w.Write(0L);w.Write(0u);w.Write((ushort)0);w.Write(checked((ushort)count));
    }
}
