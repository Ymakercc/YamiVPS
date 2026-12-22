package main

import (
	"context"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func grantTestWrite(t *testing.T, dir string) error {
	t.Helper()
	token, e := windows.GetCurrentProcessToken().GetTokenUser()
	check(t, e)
	sd, e := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + token.User.Sid.String() + ")(A;OICI;FW;;;BU)")
	check(t, e)
	acl, _, e := sd.DACL()
	check(t, e)
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

func TestWebProfileParent(t *testing.T) {
	temp, base := t.TempDir(), t.TempDir()
	for _, want := range []string{temp, base} {
		profile, err := makeWebProfile(temp, base)
		check(t, err)
		if filepath.Dir(profile) != want {
			t.Fatal("unexpected profile parent")
		}
		check(t, os.Remove(profile))
		check(t, grantTestWrite(t, want))
	}
	if profile, err := makeWebProfile(temp, base); err == nil || profile != "" {
		t.Fatal("accepted two untrusted parents")
	}
}

func TestPrivatePublishChange(t *testing.T) {
	for _, race := range []bool{false, true} {
		dir := t.TempDir()
		dst := filepath.Join(dir, "only.txt")
		if !race {
			check(t, grantTestWrite(t, dir))
		}
		err := localPublish(context.Background(), dst, strings.NewReader("body"), 4, nil, func() error {
			if !race {
				t.Fatal("wrote to unsafe directory")
			}
			return grantTestWrite(t, dir)
		})
		if err != unsafeDestination {
			t.Fatal(err)
		}
		if _, err = os.Stat(dst); !os.IsNotExist(err) {
			t.Fatal("published to unsafe directory")
		}
	}
}
func TestDownloadHandlePublish(t *testing.T) {
	dir := t.TempDir()
	part, dst := filepath.Join(dir, "a.part"), filepath.Join(dir, "a.txt")
	f, e := openDownloadPart(part, false)
	check(t, e)
	_, e = f.WriteString("data")
	check(t, e)
	check(t, f.Close())
	f, e = openDownloadPart(part, true)
	check(t, e)
	defer f.Close()
	check(t, os.WriteFile(dst, []byte("prior"), 0600))
	if publishByHandle(f, dst) == nil {
		t.Fatal("replaced existing file")
	}
	raw, e := os.ReadFile(dst)
	check(t, e)
	if string(raw) != "prior" {
		t.Fatal("lost original")
	}
	check(t, publishByHandle(f, dst+".new"))
	check(t, f.Close())
	raw, e = os.ReadFile(dst + ".new")
	check(t, e)
	if string(raw) != "data" {
		t.Fatal("wrong bytes")
	}
}
