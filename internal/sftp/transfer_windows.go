package sftp

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

const MaxTransfer = 1 << 30

var ErrUnsafePath = errors.New("仅支持普通文件。请检查名称、链接、权限和大小")
var ErrConflict = errors.New("版本或目标已变化，已停止。请刷新后重新核对")
var ErrCancelled = errors.New("已取消操作")
var ErrFile = errors.New("文件操作不可用，请检查目录权限、文件类型或 SFTP 支持")

func LegalName(s string) bool {
	return s != "" && s != "." && s != ".." && len(s) <= 255 && utf8.ValidString(s) && !strings.ContainsAny(s, "/\\") && !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}
func SafePath(p string) bool {
	if p == "/" {
		return true
	}
	if len(p) > 2048 || !path.IsAbs(p) || path.Clean(p) != p {
		return false
	}
	for _, part := range strings.Split(p[1:], "/") {
		if !LegalName(part) {
			return false
		}
	}
	return true
}
func Private(p string) bool {
	l := strings.ToLower(p)
	for _, k := range []string{"/.ssh", "/.gnupg", "/.aws", "/.kube", "/.docker", "/proc/", "/sys/", "/dev/", "/run/", "/shadow", "/.env", "id_rsa", "id_ed25519", "private", "credential", "secret", "password", "token", ".key", ".pem", ".pfx", ".db", "history", "/etc/ssh", "/etc/ssl"} {
		if strings.Contains(l, k) {
			return true
		}
	}
	return false
}

var keyFile = regexp.MustCompile(`(?i)^(?:id_(?:rsa|dsa|ecdsa|ed25519|xmss)(?:_sk)?(?:[._-].*)?|ssh_host_.*_key|keystore|secring\.gpg|.*\.(?:key|ppk|p12|pfx|kdbx?|jks|keystore))$`)

// KeyFile matches names used for private keys, not public ones.
func KeyFile(name string) bool {
	return keyFile.MatchString(name) && !strings.HasSuffix(strings.ToLower(name), ".pub")
}

var device = regexp.MustCompile("(?i)^(con|prn|aux|nul|conin[$]|conout[$]|(com|lpt)[0-9¹²³]) *([.]|$)")

func Portable(s string) bool {
	if device.MatchString(s) {
		return false
	}
	return LegalName(s) && filepath.IsLocal(s) && len(s) <= 180 && !strings.ContainsAny(s, ":*?\"<>|") && strings.TrimLeft(s, " ") == s && strings.TrimRight(s, " .") == s
}
func LocalSafe(file string) bool {
	if !filepath.IsAbs(file) || len(filepath.VolumeName(file)) != 2 || filepath.Clean(file) != file || !Portable(filepath.Base(file)) {
		return false
	}
	for dir := file; ; dir = filepath.Dir(dir) {
		u, e := windows.UTF16PtrFromString(dir)
		if e != nil {
			return false
		}
		attr, e := windows.GetFileAttributes(u)
		if e != nil {
			if dir != file || !errors.Is(e, windows.ERROR_FILE_NOT_FOUND) {
				return false
			}
		} else if attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return false
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	return true
}
func Copy(ctx context.Context, dst io.Writer, src io.Reader, total int64, notify func(string)) (string, error) {
	if total < 0 || total > MaxTransfer {
		return "", ErrUnsafePath
	}
	sum := sha256.New()
	w := io.MultiWriter(dst, sum)
	buf := make([]byte, 128*1024)
	var n int64
	var update time.Time
	for {
		if ctx.Err() != nil {
			return "", ErrCancelled
		}
		count, e := src.Read(buf)
		if count > 0 {
			n += int64(count)
			if n > total {
				return "", ErrConflict
			}
			if _, err := w.Write(buf[:count]); err != nil {
				return "", ErrFile
			}
			if notify != nil && time.Since(update) > 150*time.Millisecond {
				notify(fmt.Sprintf("传输 %d%% · %d / %d KiB", n*100/max(total, 1), n/1024, total/1024))
				update = time.Now()
			}
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return "", ErrFile
		}
	}
	if n != total {
		return "", ErrConflict
	}
	return fmt.Sprintf("%x", sum.Sum(nil)), nil
}
