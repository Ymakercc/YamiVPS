package main

import (
	"testing"
)

// Every level above a directory is checked, also when the last one is real.
func TestDirectoryLinks(t *testing.T) {
	m, _, id := mockManaged(t, "links", "viewer", "agent")
	check(t, m.Connect(id, false))
	st, e := m.Status()
	check(t, e)
	for path, ok := range map[string]bool{"/real": true, "/real/sub": true, "/link": false, "/link/sub": false, "/real/hop": false, "/real/hop/deep": false, "/real/none": false, "/real/file": false} {
		v, e := m.Read(id, st.Token, "files", path)
		if (e == nil) != ok || ok && (v.Files == nil || v.Files.Path != path) {
			t.Fatal(path, e)
		}
	}
}
