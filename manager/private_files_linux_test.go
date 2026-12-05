package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPrivateStateRequiresServiceOwnership(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("testing ownership changes requires an isolated root test host")
	}
	dir := privateStoreDir(t)
	path := filepath.Join(dir, "state.json")
	if err := writeJSON(path, true); err != nil {
		t.Fatal(err)
	}
	var value bool
	if err := readJSON(path, &value); err != nil || !value {
		t.Fatalf("owned state: %v, %v", value, err)
	}
	if err := os.Chown(path, 65534, 65534); err != nil {
		t.Fatal(err)
	}
	if err := readJSON(path, &value); !errors.Is(err, errStore) {
		t.Fatalf("foreign state was accepted: %v", err)
	}
	if err := os.Chown(dir, 65534, 65534); err != nil {
		t.Fatal(err)
	}
	if err := checkPrivateDir(dir); !errors.Is(err, errStore) {
		t.Fatalf("foreign private directory was accepted: %v", err)
	}
}
