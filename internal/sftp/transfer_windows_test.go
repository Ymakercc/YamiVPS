package sftp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestTransferBoundaries(t *testing.T) {
	for _, p := range []string{"/a/../b", "//b", "/x\u202e.txt", "/file\x00"} {
		if SafePath(p) {
			t.Fatal(p)
		}
	}
	if !Private("/home/demo/.ssh/key") || Portable("NUL.txt") || !Portable("report.txt") {
		t.Fatal("path policy")
	}
	const data = "ok"
	for _, x := range []struct {
		total int64
		want  error
	}{{1, ErrConflict}, {3, ErrConflict}, {MaxTransfer + 1, ErrUnsafePath}} {
		if _, err := Copy(context.Background(), io.Discard, strings.NewReader(data), x.total, nil); err != x.want {
			t.Fatal(x, err)
		}
	}
	var dst bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Copy(ctx, &dst, strings.NewReader(data), 2, nil); err != ErrCancelled || dst.Len() != 0 {
		t.Fatal("cancel")
	}
	sum, e := Copy(context.Background(), &dst, strings.NewReader(data), 2, nil)
	if e != nil || dst.String() != data || sum != fmt.Sprintf("%x", sha256.Sum256([]byte(data))) {
		t.Fatal(e, sum)
	}
}
