package storage

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
)

var errIdentity = errors.New("workspace file identity unavailable")

// Pin the directory and the database without delete sharing for the entire
// SQLite lifetime. File names and a successful DPAPI unwrap do not prove ownership.
type workspaceGuard struct {
	path    string
	dir, db windows.Handle
}

func (g *workspaceGuard) close() {
	if g == nil {
		return
	}
	for _, h := range []windows.Handle{g.db, g.dir} {
		if h != 0 && h != windows.InvalidHandle {
			windows.CloseHandle(h)
		}
	}
}
func singleFile(h windows.Handle) bool {
	var i windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(h, &i) == nil && i.NumberOfLinks == 1 && i.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) == 0
}
func pin(path string, dir, create bool) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, errIdentity
	}
	attr, mode, access := uint32(windows.FILE_FLAG_OPEN_REPARSE_POINT), uint32(windows.OPEN_EXISTING), uint32(windows.FILE_READ_ATTRIBUTES)
	if dir {
		attr |= windows.FILE_FLAG_BACKUP_SEMANTICS
		access |= windows.FILE_LIST_DIRECTORY
	}
	if !dir && filepath.Base(path) == "workspace.db" {
		access = windows.GENERIC_READ
	}
	if create {
		mode = windows.CREATE_NEW
		access = windows.GENERIC_READ | windows.GENERIC_WRITE
	}
	h, err := windows.CreateFile(p, access|windows.READ_CONTROL, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, mode, attr, 0)
	if err != nil {
		return 0, errIdentity
	}
	var i windows.ByHandleFileInformation
	buf := make([]uint16, len(padPrefix)+len(path)+1)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err != nil || n == 0 || n >= uint32(len(buf)) || !strings.EqualFold(windows.UTF16ToString(buf), padPrefix+path) ||
		windows.GetFileInformationByHandle(h, &i) != nil || i.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		(i.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != dir || !dir && !singleFile(h) {
		windows.CloseHandle(h)
		return 0, errIdentity
	}
	if !TrustedHandle(h) {
		windows.CloseHandle(h)
		return 0, ErrPermissions
	}
	return h, nil
}

const padPrefix = "\\\\?\\"

func (g *workspaceGuard) check() error {
	if g == nil || !singleFile(g.db) {
		return errIdentity
	}
	if !TrustedHandle(g.dir) || !TrustedHandle(g.db) {
		return ErrPermissions
	}
	// SQLite manages its own journal handles. Do not remove or repair a sidecar.
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		path := g.path + suffix
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			continue
		}
		h, e := pin(path, false, false)
		if e != nil {
			return e
		}
		windows.CloseHandle(h)
	}
	return nil
}
func pinWorkspace(dir string) (*workspaceGuard, bool, error) {
	dir = filepath.Clean(dir)
	vol := filepath.VolumeName(dir)
	if !filepath.IsAbs(dir) || len(vol) != 2 || strings.Contains(dir[2:], ":") {
		return nil, false, errIdentity
	}
	root := vol + "\\"
	drive, e := windows.UTF16PtrFromString(root)
	if e != nil || windows.GetDriveType(drive) != windows.DRIVE_FIXED {
		return nil, false, errIdentity
	}
	// Check existing parents before creating any missing directories.
	for _, name := range strings.Split(strings.TrimPrefix(dir, root), "\\") {
		root = filepath.Join(root, name)
		if _, err := os.Lstat(root); os.IsNotExist(err) {
			break
		}
		p, e := windows.UTF16PtrFromString(root)
		if e != nil {
			return nil, false, errIdentity
		}
		attr, e := windows.GetFileAttributes(p)
		if e != nil || attr&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != windows.FILE_ATTRIBUTE_DIRECTORY {
			return nil, false, errIdentity
		}
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, false, e
	}
	dh, e := pin(dir, true, false)
	if e != nil {
		return nil, false, e
	}
	g := &workspaceGuard{dir: dh, path: filepath.Join(dir, "workspace.db")}
	info, e := os.Lstat(g.path)
	fresh := os.IsNotExist(e)
	if !fresh && (e != nil || !info.Mode().IsRegular() || info.Size() < 100 || info.Size() > 16<<20) {
		g.close()
		return nil, false, errIdentity
	}
	if fresh {
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, err := os.Lstat(g.path + suffix); !os.IsNotExist(err) {
				g.close()
				return nil, false, errIdentity
			}
		}
	}
	g.db, e = pin(g.path, false, fresh)
	if e == nil {
		e = g.check()
	}
	if e != nil {
		g.close()
		return nil, false, e
	}
	return g, fresh, nil
}
