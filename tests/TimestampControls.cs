using System;
using System.IO;
using System.Security.Cryptography.X509Certificates;

// Standalone negative-control harness. Compile with installer/Trust.cs only.
// Inputs are local data files, never loaded as assemblies or started.
static class Package {
    internal static readonly string Pin=new string('0',64);

    static void Valid(string path) {
        using(var f=File.OpenRead(path))
        using(var cert=new X509Certificate2(X509Certificate.CreateFromSignedFile(path)))
        using(var bytes=new MemoryStream(cert.RawData)) {
            var actual=Trust.VerifiedSigner(f);
            if(actual!=Trust.Hash(bytes) || actual==Pin)throw new Exception("Wrong signer");
            Console.WriteLine("PASS trusted RFC3161 signature");
            try {Trust.CheckPublisher(f);}
            catch(InvalidDataException e) {
                if(e.Message==Trust.TimestampError || e.Message==Trust.SignatureError)throw;
                Console.WriteLine("PASS different publisher rejected");
                return;
            }
            throw new Exception("Foreign publisher accepted");
        }
    }

    static void Reject(string path,string label,bool requireTimestampError) {
        using(var f=File.OpenRead(path)) {
            try {Trust.VerifiedSigner(f);}
            catch(InvalidDataException e) {
                if(e.Message!=Trust.TimestampError && (requireTimestampError || e.Message!=Trust.SignatureError))throw;
                Console.WriteLine("PASS "+label+" rejected");
                return;
            }
        }
        throw new Exception("Unexpected acceptance: "+label);
    }

    static int Main(string[] args) {
        if(args.Length!=5) {
            Console.Error.WriteLine("Expected local controls: RFC3161 missing legacy damaged mismatched");
            return 2;
        }
        Valid(args[0]);
        Reject(args[1],"missing timestamp",true);
        Reject(args[2],"legacy timestamp",true);
        Reject(args[3],"damaged token",false);
        Reject(args[4],"token from a different signature",false);
        return 0;
    }
}
