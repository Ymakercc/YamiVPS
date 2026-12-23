package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"github.com/Ymakercc/YamiVPS/internal/storage"
	"golang.org/x/sys/windows"
)

// Keep the parent, private directory and both inputs pinned for OpenSSH.
// Only remove the original objects. Never walk unrecognised directory entries.
type channelFiles struct {
	once   sync.Once
	parent windows.Handle
	dir    *os.File
	inputs []*os.File
}

func channelDirectory(root string) (*channelFiles, error) {
	if strings.Contains(root, "%") || strings.Contains(root, "${") {
		return nil, storage.ErrPermissions
	}
	parent, e := storage.PinDirectory(root)
	if e != nil {
		return nil, e
	}
	ok := false
	defer func() {
		if !ok {
			windows.CloseHandle(parent)
		}
	}()
	user, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil {
		return nil, e
	}
	sd, e := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + user.User.Sid.String() + ")")
	if e != nil {
		return nil, e
	}
	path := filepath.Join(root, "YamiVPS-session-"+randomID())
	name, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	if e = windows.CreateDirectory(name, &sa); e != nil {
		return nil, e
	}
	// No delete sharing. A failed disposition (e.g. non-empty) leaves
	// the directory intact rather than deleting unrelated contents.
	h, e := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES|windows.READ_CONTROL|windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if e != nil {
		return nil, e
	}
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != windows.FILE_ATTRIBUTE_DIRECTORY || !storage.TrustedHandle(h) {
		windows.CloseHandle(h)
		return nil, storage.ErrPermissions
	}
	ok = true
	return &channelFiles{parent: parent, dir: os.NewFile(uintptr(h), path)}, nil
}

func markChannelDelete(f *os.File) {
	remove := [4]byte{1}
	_ = windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileDispositionInfo, &remove[0], 4)
}

func (d *channelFiles) add(leaf string, data []byte) error {
	if leaf != "identity.pub" && leaf != "known_hosts" {
		return storage.ErrPermissions
	}
	path := filepath.Join(d.dir.Name(), leaf)
	name, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	h, e := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE, 0, nil, windows.CREATE_NEW, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return e
	}
	f := os.NewFile(uintptr(h), path)
	original, e := f.Stat()
	if e != nil || !storage.TrustedFile(f) {
		f.Close()
		return storage.ErrPermissions
	}
	if _, e = f.Write(data); e != nil {
		markChannelDelete(f)
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	h, e = windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return e
	}
	pin := os.NewFile(uintptr(h), path)
	actual, e := pin.Stat()
	if e != nil || !os.SameFile(original, actual) || !storage.TrustedFile(pin) {
		pin.Close()
		return storage.ErrPermissions
	}
	d.inputs = append(d.inputs, pin)
	contents, e := io.ReadAll(io.LimitReader(pin, int64(len(data))+1))
	if e != nil || !bytes.Equal(data, contents) {
		return storage.ErrPermissions
	}
	return nil
}

func (d *channelFiles) close() {
	if d == nil {
		return
	}
	d.once.Do(func() {
		defer windows.CloseHandle(d.parent)
		defer d.dir.Close()
		for _, f := range d.inputs {
			original, e := f.Stat()
			f.Close()
			if e != nil {
				continue
			}
			path, err := windows.UTF16PtrFromString(f.Name())
			if err != nil {
				continue
			}
			h, err := windows.CreateFile(path, windows.READ_CONTROL|windows.DELETE|windows.FILE_READ_ATTRIBUTES, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
			if err != nil {
				continue
			}
			owned := os.NewFile(uintptr(h), f.Name())
			if actual, err := owned.Stat(); err == nil && os.SameFile(original, actual) && storage.TrustedFile(owned) {
				markChannelDelete(owned)
			}
			owned.Close()
		}
		if storage.TrustedHandle(windows.Handle(d.dir.Fd())) {
			markChannelDelete(d.dir)
		}
	})
}

func newChannelFiles() (*channelFiles, error) {
	local, _ := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	return sessionDirectory(filepath.Clean(os.TempDir()), local)
}
func sessionDirectory(temp, local string) (*channelFiles, error) {
	d, e := channelDirectory(temp)
	if e == nil {
		return d, nil
	}
	return channelDirectory(local)
}
