package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestFileOutcomeReopen(t *testing.T) {
	for _, tc := range []struct {
		mode, want         string
		commits, mutations int
		locked             bool
	}{
		{"pre", "", 0, 0, true}, {"post", fileUnknown, 1, 1, true},
		{"refusal", fileRefused, 1, 0, false}, {"missing", fileUnknown, 1, 1, false},
		{"unknown", fileUnknown, 1, 1, false}, {"mismatch", fileUnknown, 1, 1, false},
		{"verified", fileVerified, 1, 1, false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			var calls, mutations atomic.Int32
			var receipt atomic.Value
			runner := func(data []byte) ([]byte, error) {
				var q fileWire
				if e := json.Unmarshal(bytes.SplitN(data, []byte{'\n'}, 2)[0], &q); e != nil {
					return nil, e
				}
				if !q.Commit {
					return json.Marshal(map[string]any{"Parent": digest(nil)})
				}
				calls.Add(1)
				receipt.Store(q.Attempt)
				if tc.mode != "refusal" {
					mutations.Add(1)
				}
				switch tc.mode {
				case "missing":
					return nil, nil
				case "unknown":
					return json.Marshal(map[string]any{"Error": "unknown", "Partial": true, "Attempt": q.Attempt})
				case "mismatch":
					q.Attempt = randomID()
					fallthrough
				case "refusal":
					return json.Marshal(map[string]any{"Error": "storage", "Partial": true, "NotCommitted": true, "Attempt": q.Attempt})
				}
				return json.Marshal(map[string]any{"Parent": q.Parent, "Attempt": q.Attempt})
			}
			m, _, id := mockManaged(t, "desk", "viewer", "password", runner)
			b := m.b
			check(t, m.Connect(id, false))
			st, e := m.Status()
			check(t, e)
			d := FileDesk{b: b, confirm: yesFile, run: func(ctx context.Context, c *ssh.Client, q fileWire, data []byte) (fileReply, error) {
				result, e := runFileScript(ctx, c, q, data)
				if q.Commit && tc.mode == "post" {
					b.mu.Lock()
					b.data.store.Close()
					b.mu.Unlock()
				}
				return result, e
			}}
			v, e := d.Propose(id, st.Token, FileDraft{Op: "mkdir", Path: testFolder})
			check(t, e)
			if tc.mode == "pre" {
				b.data.store.Close()
			}
			e = d.Apply(id, st.Token, v.Ticket)
			if (e == nil) != (tc.want == fileVerified) || b.data == nil != tc.locked {
				t.Fatal("apply/lock", e)
			}
			if d.Apply(id, st.Token, v.Ticket) == nil {
				t.Fatal("reused ticket")
			}
			if !tc.locked {
				m.Disconnect()
				b.Lock()
			}
			check(t, b.Unlock())
			check(t, m.Connect(id, false))
			st, e = m.Status()
			check(t, e)
			if d.Apply(id, st.Token, v.Ticket) == nil {
				t.Fatal("old ticket after reconnect")
			}
			list, e := d.Recent(id, st.Token)
			check(t, e)
			if int(calls.Load()) != tc.commits || int(mutations.Load()) != tc.mutations || len(list) != tc.commits {
				t.Fatalf("commits=%d mutations=%d records=%d", calls.Load(), mutations.Load(), len(list))
			}
			if tc.commits == 1 {
				r := list[0]
				if r.State != tc.want || r.ID != receipt.Load() || !idPattern.MatchString(r.ID) {
					t.Fatal("bad receipt", r.State)
				}
				events, final := 0, 0
				for _, a := range b.data.Events {
					if strings.HasSuffix(a.Action, r.ID) {
						events++
						if a.Result == tc.want {
							final++
						}
					}
				}
				if events != 1+final || final != 1 && tc.mode != "post" {
					t.Fatal("audit correlation", events, final)
				}
			}
			t.Logf("D08/E06 phase=%s submissions=%d simulated_mutations=%d locked=%t reopened=%q replay=0", tc.mode, tc.commits, tc.mutations, tc.locked, tc.want)
		})
	}
}

func TestFileOutcomeStrict(t *testing.T) {
	q := fileWire{Op: "mkdir", Parent: digest(nil), Attempt: randomID()}
	start := `{"Attempt":"` + q.Attempt + `",`
	negative := `"NotCommitted":true,"Error":"storage","Partial":false`
	for _, s := range []string{
		start + negative + `,"Error":"storage"}`, start + negative + `,"Parent":"` + q.Parent + `"}`,
		start + negative + `,"Extra":false}`, start + negative + `}{}`, start + negative + `}` + strings.Repeat(" ", 2048),
		start + `"NotCommitted":true,"Error":"storage","Partial":null}`,
		start + `"NotCommitted":false,"Error":"storage","Partial":false}`,
		start + `"NotCommitted":true,"Error":"unknown","Partial":true}`,
		start + `"NotCommitted":true,"Error":"storage"}`,
		start + `"Error":"storage","Partial":false}`, start + `"Parent":"wrong"}`,
		`{"Attempt":"` + randomID() + `",` + negative + `}`, `{` + negative + `}`,
	} {
		if _, e := decodeCommit([]byte(s), q); e != uncertainFile {
			t.Fatal("accepted ambiguous acknowledgement", e)
		}
	}
	q.Op = "upload"
	q.Hash = digest(nil)
	for _, suffix := range []string{"", `,"Size":null`, `,"Size":1`, `,"Size":0,"NotCommitted":true`} {
		s := start + `"Parent":"` + q.Parent + `","Hash":"` + q.Hash + `","Version":"` + digest(nil) + `"` + suffix + `}`
		if _, e := decodeCommit([]byte(s), q); e != uncertainFile {
			t.Fatal("ambiguous upload", e)
		}
	}
	r := fileReceipt{ID: randomID(), Op: "mkdir", State: filePending, At: 1, Hash: q.Hash, Target: q.Hash, Parent: q.Parent, Binding: q.Hash}
	valid := func() bool { return validReceipts([]fileReceipt{r}) }
	if !valid() || r.outcome() != fileUnknown || r.number() != r.ID {
		t.Fatal("legacy pending")
	}
	r.NotCommitted = true
	if valid() {
		t.Fatal("unbound refusal")
	}
	r.Attempt = q.Attempt
	if !valid() || r.outcome() != fileRefused {
		t.Fatal("bound refusal")
	}
	r.State = fileVerified
	if valid() {
		t.Fatal("contradictory record")
	}
	r.NotCommitted = false
	r.Attempt = "invalid"
	if valid() {
		t.Fatal("invalid attempt")
	}
}
