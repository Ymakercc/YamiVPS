package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"unsafe"
)

type Profile struct {
	SOCKS           bool
	ProxyPort       int
	ID              string
	Name            string
	Group           string
	Address         string
	Port            int
	User            string
	Identity        string
	FilesUser       string
	FilesKey        string
	Admin           string
	AdminKey        string
	ServiceAccess   string
	ContainerAccess string
	Favorite        bool
}
type saved struct {
	Profile
	Pin string
}
type Event struct {
	At     int64
	Target string
	Action string
	Result string
}
type book struct {
	Performance historyPolicy               `json:",omitempty"`
	Inspections map[string]inspectionRecord `json:",omitempty"`
	KeyDates    map[string]int64            `json:",omitempty"`
	Bills       map[string]billRecord       `json:",omitempty"`
	Alerts      AlertConfig
	Settings    Preferences
	Transfers   []transfer
	Changes     []Record
	Shortcuts   []Shortcut
	Favorites   []string
	Hosts       []saved
	Events      []Event
}
type vault struct {
	db  *sql.DB
	key []byte
	book
}

func randomID() string { b := make([]byte, 16); rand.Read(b); return hex.EncodeToString(b) }
func wrap(raw []byte, decrypt bool) ([]byte, error) {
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

const aad = "YamiVPS/1/workspace/1/encrypted"

func (v *vault) close() {
	clear(v.key)
	if v.db != nil {
		v.db.Close()
	}
	*v = vault{}
}
func (v *vault) aead() (cipher.AEAD, error) {
	b, e := aes.NewCipher(v.key)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCMWithRandomNonce(b)
}
func (v *vault) save(data book) error {
	g, e := v.aead()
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
	blob := g.Seal(nil, nil, b, []byte(aad))
	r, e := v.db.Exec("UPDATE workspace SET sealed=? WHERE id=1", blob)
	if e != nil {
		return e
	}
	if n, e := r.RowsAffected(); e != nil || n != 1 {
		return errors.New("workspace missing")
	}
	v.book = data
	return nil
}
func openVault(dir string) (*vault, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "workspace.db")
	fi, err := os.Lstat(path)
	fresh := errors.Is(err, os.ErrNotExist)
	if !fresh && (err != nil || !fi.Mode().IsRegular() || fi.Size() < 100 || fi.Size() > 16<<20) {
		return nil, fmt.Errorf("invalid workspace file")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	v := &vault{db: db}
	ok := false
	defer func() {
		if !ok {
			v.close()
		}
	}()
	if _, err = db.Exec("PRAGMA trusted_schema=OFF; PRAGMA temp_store=MEMORY; PRAGMA synchronous=FULL; PRAGMA locking_mode=EXCLUSIVE"); err != nil {
		return nil, err
	}
	if fresh {
		v.key = make([]byte, 32)
		rand.Read(v.key)
		k, e := wrap(v.key, false)
		if e != nil {
			return nil, e
		}
		g, e := v.aead()
		if e != nil {
			return nil, e
		}
		tx, e := db.Begin()
		if e != nil {
			return nil, e
		}
		defer tx.Rollback()
		if _, e = tx.Exec("CREATE TABLE workspace(id INTEGER PRIMARY KEY CHECK(id=1),wrapped BLOB NOT NULL,sealed BLOB NOT NULL)"); e != nil {
			return nil, e
		}
		if _, e = tx.Exec("INSERT INTO workspace VALUES(1,?,?)", k, g.Seal(nil, nil, []byte("{}"), []byte(aad))); e != nil {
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
		v.key, err = wrap(k, true)
		if err != nil || len(v.key) != 32 {
			return nil, errors.New("key unavailable")
		}
		g, e := v.aead()
		if e != nil {
			return nil, e
		}
		plain, e := g.Open(nil, nil, blob, []byte(aad))
		if e != nil {
			return nil, e
		}
		defer clear(plain)
		if err = json.Unmarshal(plain, &v.book); err != nil {
			return nil, err
		}
	}
	if v.Settings == (Preferences{}) {
		v.Settings = defaults()
	}
	if !v.Settings.valid() || !v.Alerts.valid() || !validBills(v.Hosts, v.Bills) || !v.validInspections() {
		return nil, invalid
	}
	ok = true
	return v, nil
}
