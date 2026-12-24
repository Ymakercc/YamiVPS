package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

// Captured from a827110. Review binding or wire-format changes before updating this baseline.
func TestLayoutContract(t *testing.T) {
	hosts := []Profile{{ID: "test1", Name: "测试", Group: "lab"}}
	data, err := json.Marshal([]any{State{Locked: true, Hosts: hosts}, snapshot{Version: 2, Hosts: hosts, Favorites: []string{"test1"}}})
	if err != nil {
		t.Fatal(err)
	}
	api := reflect.TypeOf((*Backend)(nil))
	// Check migration, archive, stale-transfer and portable backup bindings separately from the M6 wire format.
	extensions := map[string]string{
		"LockScreen":          "func(*main.Backend)",
		"ArchiveUnknown":      "func(*main.Backend, string) error",
		"StaleTransfers":      "func(*main.Backend) ([]main.StaleTransfer, error)",
		"ForgetStaleTransfer": "func(*main.Backend, string, string) error",
		"CancelM6":            "func(*main.Backend)", "HasM6": "func(*main.Backend) bool",
		"PreviewM6": "func(*main.Backend) (main.MigrationReview, error)", "ImportM6": "func(*main.Backend, string, bool) error",
		"ExportPortable": "func(*main.Backend) (string, error)", "CancelPortable": "func(*main.Backend)",
		"PreviewPortable": "func(*main.Backend) (main.PortableReview, error)", "ImportPortable": "func(*main.Backend, string) (main.PortableReview, error)",
	}
	methods := ""
	legacy := 0
	for i := 0; i < api.NumMethod(); i++ {
		fn := api.Method(i)
		if expected, ok := extensions[fn.Name]; ok {
			if fn.Type.String() != expected {
				t.Fatal("extension binding", fn.Name)
			}
			delete(extensions, fn.Name)
			continue
		}
		legacy++
		methods += fn.Name + fn.Type.String() + "\n"
	}
	got := fmt.Sprintf("%d:%x:%x", legacy, sha256.Sum256([]byte(methods)), sha256.Sum256(data))
	if len(extensions) != 0 || got != "70:dd76792fdcbf37dfd16c8285cd112328acf4299a7404b719b916c96442ad2ca4:8552571558477d2732f3b7619196ca551ceed6ef7e2f1b8c537ce496410b72a3" {
		t.Errorf("layout contract %s", got)
	}
}
