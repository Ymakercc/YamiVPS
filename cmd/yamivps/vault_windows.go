package main

import (
	"crypto/rand"
	"encoding/hex"
	"slices"

	"github.com/Ymakercc/YamiVPS/internal/storage"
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
	FileRecords []fileReceipt   `json:",omitempty"`
	Managed     []managedRecord `json:",omitempty"`
	// Host keys from an imported backup, by profile ID. They are compared on the
	// first connection and are not trust. M9.0 builds before this ignore the field.
	Expected    map[string]string           `json:",omitempty"`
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
	store *storage.Workspace
	book
}

func randomID() string { b := make([]byte, 16); rand.Read(b); return hex.EncodeToString(b) }

func (v *vault) close() {
	if v.store != nil {
		v.store.Close()
	}
	*v = vault{}
}
func (v *vault) save(data book) error {
	if err := v.store.Save(data); err != nil {
		return err
	}
	v.book = data
	return nil
}
func openVault(dir string) (*vault, error) {
	v := new(vault)
	open := storage.Open
	if currentChannel == "87" {
		open = storage.OpenWorkspace90
	}
	store, err := open(dir, &v.book)
	if err != nil {
		return nil, err
	}
	v.store = store
	if v.Settings == (Preferences{}) {
		v.Settings = defaults()
	}
	if !validReceipts(v.FileRecords) || !validManaged(v.Managed) || !v.Settings.valid() || !v.Alerts.valid() || !validBills(v.Hosts, v.Bills) || !v.validInspections() {
		v.close()
		return nil, invalid
	}

	// Earlier versions could leave shortcuts after removing their host.
	// Never attach them to a new host with the same name.
	hosts := make(map[string]bool, len(v.Hosts))
	for _, h := range v.Hosts {
		hosts[h.ID] = true
	}
	v.Shortcuts = slices.DeleteFunc(v.Shortcuts, func(q Shortcut) bool { return !hosts[q.Host] })
	return v, nil
}
