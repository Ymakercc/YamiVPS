package main

import (
	"errors"
	"github.com/Ymakercc/YamiVPS/internal/storage"
	"os"
	"path/filepath"
	"strings"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	"golang.org/x/sys/windows"
)

// Unpatched previews only know the old data root. Never fall back to it,
// even when the stable workspace is absent, unreadable or damaged.
func stableWorkspace(base string) string {
	return filepath.Join(base, "YamiVPS", "Stable", "Workspace")
}

func prepareStableWorkspace(base string) (string, error) {
	return prepareWorkspace(base, stableWorkspace(base))
}
func prepareWorkspace(base, root string) (string, error) {
	for _, dir := range []string{filepath.Join(base, "YamiVPS"), filepath.Dir(root), root, dataFolder(root, "History"), dataFolder(root, "Backups")} {
		if !fileops.LocalSafe(dir) || os.MkdirAll(dir, 0700) != nil || !storage.PrivateDirectory(dir) {
			return "", storage.ErrPermissions
		}
	}
	return root, nil
}

func dataFolder(root, kind string) string {
	if (currentChannel == "1" || currentChannel == "87") && filepath.Base(root) == "Workspace" {
		return filepath.Join(filepath.Dir(root), kind)
	}
	if kind == "History" {
		return root
	}
	return filepath.Join(root, kind)
}

var errDesktopBusy = errors.New("已有 YamiVPS 或维护程序正在运行，请先关闭后再试")

// The primary lock is the same exclusive, zero-byte file used by Layout.Enter.
// A stale file is harmless: only the live kernel handle establishes occupancy.
func claimDesktop(base string) (func(), error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return claimProfile(base, "YamiVPS.M7", u.User.Sid)
}
func claimProfile(base, product string, user *windows.SID) (func(), error) {
	dir, err := storage.PinDirectory(base)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(dir)
	path := filepath.Join(base, product+".lock")
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return nil, errDesktopBusy
	}
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), path)
	if n, e := localPart(f); e != nil || n != 0 || !storage.TrustedFile(f) || !storage.TrustedHandle(dir) {
		f.Close()
		return nil, storage.ErrPermissions
	}
	legacy, e := legacyGuard(product, user)
	if e != nil {
		f.Close()
		return nil, e
	}
	return func() {
		if legacy != 0 {
			windows.CloseHandle(legacy)
		}
		f.Close()
	}, nil
}

// Keep an old RC1 client from claiming its original name while the file
// lock is held. An existing object owned by a different standard user
// cannot represent our old client. Keep it alive to exclude that client.
func legacyGuard(product string, user *windows.SID) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString("Global\\" + product + "." + user.String())
	if err != nil {
		return 0, err
	}
	h, err := windows.CreateMutex(nil, false, name)
	if err == nil {
		return h, nil
	}
	// A different object type cannot be an RC1 client. Never let it
	// deny access to an otherwise valid exclusive profile lease.
	if errors.Is(err, windows.ERROR_INVALID_HANDLE) {
		return 0, nil
	}
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		// Read the owner on the very handle we retain. A normal RC1
		// mutex grants READ_CONTROL to its owner, even without full access.
		h, err = windows.OpenMutex(windows.READ_CONTROL, false, name)
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			// Keep the name pinned if the peer allows synchronization.
			// A fully private foreign mutex grants no handle at all.
			// Only the already verified exclusive profile lock authorizes
			// this session. A disappearing object or other error fails closed.
			ref, e := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
			if e != nil && !errors.Is(e, windows.ERROR_ACCESS_DENIED) {
				return 0, e
			}
			h, err = windows.OpenMutex(windows.READ_CONTROL, false, name)
			if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
				return ref, nil
			}
			if ref != 0 {
				windows.CloseHandle(ref)
			}
		}
		if err != nil {
			return 0, err
		}
	} else if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return 0, err
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err == nil {
		owner, _, e := sd.Owner()
		if e == nil && owner != nil && owner.IsValid() {
			if !owner.Equals(user) && !owner.IsWellKnown(windows.WinLocalSystemSid) && !owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
				return h, nil
			}
			err = errDesktopBusy
		} else {
			err = storage.ErrPermissions
		}
	}
	windows.CloseHandle(h)
	return 0, err
}

// Folder name used by this edition's installer, see installer/current/Edition.cs.
func installName() string {
	if currentChannel == "87" {
		return "YamiVPS-Preview"
	}
	return "YamiVPS"
}

// Called under the per-user maintenance mutex, before opening any data.
func maintenanceSettled(base string) bool {
	programs := filepath.Join(base, "Programs")
	if !fileops.LocalSafe(programs) {
		return false
	}
	if _, err := os.Lstat(programs); os.IsNotExist(err) {
		return true
	}
	path := filepath.Join(programs, installName()+".pending")
	if !fileops.LocalSafe(path) {
		return false
	}
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

// The desktop never removes installer artifacts or executes a discovered path.
func hasUpgradeStage(base string) bool {
	programs := filepath.Join(base, "Programs")
	if !fileops.LocalSafe(programs) {
		return false
	}
	entries, err := os.ReadDir(programs)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if id, ok := strings.CutPrefix(entry.Name(), installName()+".stage-"); ok && idPattern.MatchString(id) {
			return true
		}
	}
	return false
}
