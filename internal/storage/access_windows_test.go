package storage

import (
	"bytes"
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"testing"
)

func TestPrivateWorkspaceACL(t *testing.T) {
	token, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, extra string
		ok          bool
	}{
		{"private", "", true}, {"readonly", "(A;OICI;GR;;;BU)", true},
		{"modify", "(A;OICI;FW;;;BU)", false}, {"delete-child", "(A;;0x40;;;AU)", false},
		{"inherit-only-write", "(A;OIIO;GW;;;WD)", false}, {"owner-change", "(A;;WO;;;BU)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := filepath.Join(t.TempDir(), "synthetic")
			sd, e := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + token.User.Sid.String() + ")" + tc.extra)
			if e != nil {
				t.Fatal(e)
			}
			ptr, _ := windows.UTF16PtrFromString(d)
			if err := windows.CreateDirectory(ptr, &windows.SecurityAttributes{SecurityDescriptor: sd}); err != nil {
				t.Fatal(err)
			}
			guard, _, e := pinWorkspace(d)
			if guard != nil {
				guard.close()
			}
			if (e == nil) != tc.ok {
				t.Fatalf("policy: %v", e)
			}
			if !tc.ok {
				if !errors.Is(e, ErrPermissions) {
					t.Fatal(e)
				}
				if _, e = os.Stat(filepath.Join(d, "workspace.db")); !os.IsNotExist(e) {
					t.Fatal("created in unsafe directory")
				}
			}
		})
	}
}
func TestForeignOwnerOrNullDACL(t *testing.T) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"O:BUD:(A;;FA;;;SY)", "O:SYD:NO_ACCESS_CONTROL", "O:SYD:(A;;WD;;;BU)"} {
		sd, e := windows.SecurityDescriptorFromString(raw)
		if e != nil {
			t.Fatal(e)
		}
		if trustedDescriptor(sd, u.User.Sid) {
			t.Fatal("accepted unsafe security descriptor")
		}
	}
}

func TestWorkspaceFilePermissionError(t *testing.T) {
	for _, suffix := range []string{"", "-wal", "-journal", "-shm"} {
		t.Run("db"+suffix, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "workspace.db")
			data := bytes.Repeat([]byte{1}, 512)
			if e := os.WriteFile(path, data, 0600); e != nil {
				t.Fatal(e)
			}
			if suffix != "" {
				if e := os.WriteFile(path+suffix, data, 0600); e != nil {
					t.Fatal(e)
				}
			}
			token, e := windows.GetCurrentProcessToken().GetTokenUser()
			if e != nil {
				t.Fatal(e)
			}
			sd, e := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + token.User.Sid.String() + ")(A;;FW;;;BU)")
			if e != nil {
				t.Fatal(e)
			}
			acl, _, e := sd.DACL()
			if e != nil {
				t.Fatal(e)
			}
			if e = windows.SetNamedSecurityInfo(path+suffix, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); e != nil {
				t.Fatal(e)
			}
			guard, _, e := pinWorkspace(dir)
			if guard != nil {
				guard.close()
			}
			if !errors.Is(e, ErrPermissions) {
				t.Fatalf("expected permissions, got %v", e)
			}
			for _, f := range []string{path, path + suffix} {
				got, err := os.ReadFile(f)
				if err != nil || !bytes.Equal(got, data) {
					t.Fatal("unexpected mutation", err)
				}
			}
		})
	}
}
