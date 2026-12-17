package storage

import (
	"bytes"
	"testing"
)

func TestRoundTripAndTamper(t *testing.T) {
	dir := t.TempDir()
	type row struct{ Name string }
	var decoded row
	w, err := Open(dir, &decoded)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	want := row{"synthetic"}
	if err = w.Save(want); err != nil {
		t.Fatal(err)
	}
	key := w.key
	w.Close()
	if !bytes.Equal(key, make([]byte, 32)) {
		t.Fatal("key not cleared")
	}
	reopened, err := Open(dir, &decoded)
	if err != nil || decoded != want {
		t.Fatal(err, decoded)
	}
	defer reopened.Close()
	if _, err = reopened.DB.Exec("UPDATE workspace SET sealed=zeroblob(32)"); err != nil {
		t.Fatal(err)
	}
	reopened.Close()
	if bad, err := Open(dir, &decoded); err == nil {
		bad.Close()
		t.Fatal("tampered record opened")
	}
}
