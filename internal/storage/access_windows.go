package storage

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var ErrPermissions = errors.New("目录或文件的所有者、访问权限无法确认。请使用仅当前账户可写的本地目录")

const fileDeleteChild = 0x0040 // FILE_DELETE_CHILD
const dangerous = windows.GENERIC_ALL | windows.GENERIC_WRITE | windows.FILE_WRITE_DATA |
	windows.FILE_APPEND_DATA | windows.FILE_WRITE_EA | windows.FILE_WRITE_ATTRIBUTES |
	fileDeleteChild | windows.DELETE | windows.WRITE_DAC | windows.WRITE_OWNER

// A deliberately conservative allow-list, not an effective-access calculator.
// Do not infer safety from a deny ACE: another token may have different groups.
func trustedDescriptor(sd *windows.SECURITY_DESCRIPTOR, user *windows.SID) bool {
	defer runtime.KeepAlive(sd)
	trusted := func(s *windows.SID) bool {
		return s != nil && s.IsValid() && (s.Equals(user) || s.IsWellKnown(windows.WinLocalSystemSid) || s.IsWellKnown(windows.WinBuiltinAdministratorsSid))
	}
	owner, _, err := sd.Owner()
	if err != nil || !trusted(owner) {
		return false
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return false
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var a *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(acl, i, &a) != nil || a == nil {
			return false
		}
		if a.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if a.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return false
		}
		if a.Mask&dangerous == 0 {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&a.SidStart))
		if a.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 && sid.IsWellKnown(windows.WinCreatorOwnerSid) {
			continue
		}
		if !trusted(sid) {
			return false
		}
	}
	return true
}

// TrustedHandle always consults the object we opened, never a name looked up later.
func TrustedHandle(h windows.Handle) bool {
	token, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	return err == nil && sd != nil && trustedDescriptor(sd, token.User.Sid)
}
func TrustedFile(f *os.File) bool {
	defer runtime.KeepAlive(f)
	h := windows.Handle(f.Fd())
	return singleFile(h) && TrustedHandle(h)
}

// Pin an existing local directory through the lifetime of a publication.
func PinDirectory(dir string) (windows.Handle, error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || len(filepath.VolumeName(dir)) != 2 || strings.Contains(dir[2:], ":") {
		return 0, ErrPermissions
	}
	root, err := windows.UTF16PtrFromString(dir[:2] + "\\")
	if err != nil || windows.GetDriveType(root) != windows.DRIVE_FIXED {
		return 0, ErrPermissions
	}
	for p := dir; ; p = filepath.Dir(p) {
		s, err := windows.UTF16PtrFromString(p)
		if err != nil {
			return 0, ErrPermissions
		}
		attr, err := windows.GetFileAttributes(s)
		if err != nil || attr&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != windows.FILE_ATTRIBUTE_DIRECTORY {
			return 0, ErrPermissions
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	return pin(dir, true, false)
}
func PrivateDirectory(dir string) bool {
	h, err := PinDirectory(dir)
	if err != nil {
		return false
	}
	windows.CloseHandle(h)
	return true
}
