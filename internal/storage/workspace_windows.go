package storage

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
	_ "modernc.org/sqlite"
)

// Workspace is owned by the application while unlocked. It never holds a decoded book.
type Workspace struct {
	DB    *sql.DB
	key   []byte
	guard *workspaceGuard
	aad   string
}

func Wrap(raw []byte, decrypt bool) ([]byte, error) {
	if len(raw) == 0 || len(raw) > 65536 {
		return nil, errors.New("unusable key")
	}
	in := windows.DataBlob{Size: uint32(len(raw)), Data: &raw[0]}
	var out windows.DataBlob
	var err error
	if decrypt {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	src := unsafe.Slice(out.Data, out.Size)
	defer clear(src)
	return append([]byte(nil), src...), nil
}

const WorkspaceSchema = "CREATE TABLE workspace(id INTEGER PRIMARY KEY CHECK(id=1),wrapped BLOB NOT NULL,sealed BLOB NOT NULL)"
const WorkspaceAAD = "YamiVPS/1/workspace/1/encrypted"

func (v *Workspace) Close() {
	clear(v.key)
	if v.DB != nil {
		v.DB.Close()
	}
	v.guard.close()
	*v = Workspace{}
}
func AEAD(key []byte) (cipher.AEAD, error) {
	b, e := aes.NewCipher(key)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCMWithRandomNonce(b)
}
func (v *Workspace) Save(data any) error {
	if err := v.guard.check(); err != nil {
		return err
	}
	g, e := AEAD(v.key)
	if e != nil {
		return e
	}
	b, e := json.Marshal(data)
	if e != nil {
		return e
	}
	defer clear(b)
	if len(b) > 2<<20 {
		return errors.New("vault limit")
	}
	blob := g.Seal(nil, nil, b, []byte(v.aad))
	r, e := v.DB.Exec("UPDATE workspace SET sealed=? WHERE id=1", blob)
	if e != nil {
		return e
	}
	if n, e := r.RowsAffected(); e != nil || n != 1 {
		return errors.New("workspace missing")
	}

	return nil
}
func Open(dir string, dest any) (*Workspace, error) {
	return openScoped(dir, dest, WorkspaceAAD)
}

// OpenPreview never falls back to a legacy workspace, even on the same account.
func OpenPreview(dir string, dest any) (*Workspace, error) {
	return openScoped(dir, dest, "YamiVPS/Preview-M86/0.8.6/workspace/1/encrypted")
}
func openScoped(dir string, dest any, aad string) (*Workspace, error) {
	guard, fresh, err := pinWorkspace(dir)
	if err != nil {
		return nil, err
	}
	path := guard.path
	// Never let SQLite replay a journal from an unverified preview copy.
	if aad != WorkspaceAAD && !fresh {
		for _, suffix := range []string{"-journal", "-wal", "-shm"} {
			if _, e := os.Lstat(path + suffix); !os.IsNotExist(e) {
				guard.close()
				return nil, errIdentity
			}
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		guard.close()
		return nil, err
	}
	db.SetMaxOpenConns(1)
	v := &Workspace{DB: db, guard: guard, aad: aad}
	ok := false
	defer func() {
		if !ok {
			v.Close()
		}
	}()
	if _, err = db.Exec("PRAGMA trusted_schema=OFF; PRAGMA temp_store=MEMORY; PRAGMA synchronous=FULL; PRAGMA locking_mode=EXCLUSIVE"); err != nil {
		return nil, err
	}
	if fresh {
		v.key = make([]byte, 32)
		rand.Read(v.key)
		k, e := Wrap(v.key, false)
		if e != nil {
			return nil, e
		}
		g, e := AEAD(v.key)
		if e != nil {
			return nil, e
		}
		tx, e := db.Begin()
		if e != nil {
			return nil, e
		}
		defer tx.Rollback()
		if _, e = tx.Exec(WorkspaceSchema); e != nil {
			return nil, e
		}
		if _, e = tx.Exec("INSERT INTO workspace VALUES(1,?,?)", k, g.Seal(nil, nil, []byte("{}"), []byte(v.aad))); e != nil {
			return nil, e
		}
		if e = tx.Commit(); e != nil {
			return nil, e
		}
	} else {
		var k, blob []byte
		if _, err = db.Exec("BEGIN EXCLUSIVE; COMMIT"); err != nil {
			return nil, err
		}
		if err = db.QueryRow("SELECT wrapped,sealed FROM workspace WHERE id=1").Scan(&k, &blob); err != nil {
			return nil, err
		}
		v.key, err = Wrap(k, true)
		if err != nil || len(v.key) != 32 {
			return nil, errors.New("key unavailable")
		}
		g, e := AEAD(v.key)
		if e != nil {
			return nil, e
		}
		plain, e := g.Open(nil, nil, blob, []byte(v.aad))
		if e != nil {
			return nil, e
		}
		defer clear(plain)
		if err = json.Unmarshal(plain, dest); err != nil {
			return nil, err
		}
	}

	ok = true
	return v, nil
}

// Publish copies the independently generated, verified row in one SQLite
// transaction, keeping the existing exclusive target handle throughout.
func (v *Workspace) Publish(staged *Workspace) error {
	if v.aad == "" || v.aad != staged.aad {
		return errors.New("workspace channel mismatch")
	}
	var k, data, gotKey, gotData []byte
	const query = "SELECT wrapped,sealed FROM workspace WHERE id=1"
	if err := v.guard.check(); err != nil {
		return err
	}
	if err := staged.guard.check(); err != nil {
		return err
	}
	if len(staged.key) != 32 || staged.DB.QueryRow(query).Scan(&k, &data) != nil {
		return errors.New("stage")
	}
	tx, err := v.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	changed, err := tx.Exec("UPDATE workspace SET wrapped=?,sealed=? WHERE id=1", k, data)
	if err != nil {
		return err
	}
	if n, err := changed.RowsAffected(); err != nil || n != 1 || tx.QueryRow(query).Scan(&gotKey, &gotData) != nil || !bytes.Equal(k, gotKey) || !bytes.Equal(data, gotData) {
		return errors.New("verification")
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	clear(v.key)
	v.key = bytes.Clone(staged.key)
	return nil
}

// OpenWorkspace87 isolates the multi-session preview from all prior profiles.
func OpenWorkspace87(dir string, dest any) (*Workspace, error) {
	return openScoped(dir, dest, WorkspaceAAD87)
}

// WorkspaceAAD87 also lets a newer preview read an M8.7/M8.8 workspace once.
const WorkspaceAAD87 = "YamiVPS/Preview-M87/0.8.7/workspace/1/encrypted"

// OpenWorkspace90 keeps M9.0 apart, because M8.8 cannot read its settings.
func OpenWorkspace90(dir string, dest any) (*Workspace, error) {
	return openScoped(dir, dest, "YamiVPS/Preview-M90/0.9.0/workspace/1/encrypted")
}
