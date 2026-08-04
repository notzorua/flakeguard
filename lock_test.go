package main

import (
	"os"
	"path/filepath"
	"testing"
)

const sampleLock = `{
  "nodes": {
    "nixpkgs": {
      "locked": {"lastModified": 1753000000, "narHash": "sha256-a",
        "owner": "NixOS", "repo": "nixpkgs", "rev": "aaaa111", "type": "github"}
    },
    "tarball": {
      "locked": {"lastModified": 1740000000, "narHash": "sha256-b",
        "type": "tarball", "url": "https://example.com/x.tar.gz"}
    },
    "root": {"inputs": {"nixpkgs": "nixpkgs", "tarball": "tarball"}}
  },
  "root": "root",
  "version": 7
}`

func writeLock(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "flake.lock")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParseLockSkipsRoot(t *testing.T) {
	inputs, err := ParseLock(writeLock(t, sampleLock))
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 2 {
		t.Fatalf("expected 2 inputs (root does not count), got %d", len(inputs))
	}
	// Sorted by name: nixpkgs, tarball.
	if inputs[0].Name != "nixpkgs" || inputs[1].Name != "tarball" {
		t.Fatalf("inputs must be sorted: %v %v", inputs[0].Name, inputs[1].Name)
	}
	if !inputs[0].Addressable() {
		t.Error("nixpkgs must be recognised as github")
	}
	if inputs[1].Addressable() {
		t.Error("tarball must not be recognised as github")
	}
	if got := inputs[0].Slug(); got != "github:NixOS/nixpkgs" {
		t.Errorf("Slug: got %q", got)
	}
}

func TestParseLockRejectsGarbage(t *testing.T) {
	if _, err := ParseLock(writeLock(t, "not json")); err == nil {
		t.Fatal("a corrupt file must return an error")
	}
	if _, err := ParseLock(writeLock(t, `{"nodes":{},"root":"root"}`)); err == nil {
		t.Fatal("empty nodes must return an error")
	}
	if _, err := ParseLock("/no/such/file"); err == nil {
		t.Fatal("a missing file must return an error")
	}
}

func TestDiffLocksFindsOnlyChanged(t *testing.T) {
	old := []Input{
		{Name: "a", Locked: Locked{Rev: "1"}},
		{Name: "b", Locked: Locked{Rev: "2"}},
		{Name: "c", Locked: Locked{Rev: "3"}},
	}
	new := []Input{
		{Name: "a", Locked: Locked{Rev: "1"}},   // unchanged
		{Name: "b", Locked: Locked{Rev: "222"}}, // updated
		{Name: "c", Locked: Locked{Rev: "3"}},   // unchanged
		{Name: "d", Locked: Locked{Rev: "4"}},   // new
	}

	changed := DiffLocks(old, new)
	if len(changed) != 2 {
		t.Fatalf("expected 2 changes, got %d: %+v", len(changed), changed)
	}
	got := map[string]bool{changed[0].Name: true, changed[1].Name: true}
	if !got["b"] || !got["d"] {
		t.Fatalf("expected b and d, got %+v", got)
	}
}

func TestDiffLocksIdenticalIsEmpty(t *testing.T) {
	same := []Input{{Name: "a", Locked: Locked{Rev: "1"}}}
	if changed := DiffLocks(same, same); len(changed) != 0 {
		t.Fatalf("identical files must yield an empty diff: %+v", changed)
	}
}
