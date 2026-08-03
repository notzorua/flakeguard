package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFullRunDueWhenNeverRun(t *testing.T) {
	dir := t.TempDir()
	if !fullRunDue(dir, 7, time.Now()) {
		t.Fatal("with no marker at all, a full scan must be due")
	}
}

func TestFullRunNotDueRightAfterOne(t *testing.T) {
	dir := t.TempDir()
	recordFullRun(dir)

	if fullRunDue(dir, 7, time.Now()) {
		t.Fatal("a full scan must not be due immediately after one completed")
	}
}

func TestFullRunDueAfterInterval(t *testing.T) {
	dir := t.TempDir()
	recordFullRun(dir)

	// Six days in: not yet. Eight days in: due.
	if fullRunDue(dir, 7, time.Now().AddDate(0, 0, 6)) {
		t.Fatal("not due before the interval elapses")
	}
	if !fullRunDue(dir, 7, time.Now().AddDate(0, 0, 8)) {
		t.Fatal("due once the interval has elapsed")
	}
}

func TestFullRunDisabledByZero(t *testing.T) {
	dir := t.TempDir()
	// No marker, so a scan would normally be due; 0 must override that.
	if fullRunDue(dir, 0, time.Now()) {
		t.Fatal("--full-every 0 must disable escalation entirely")
	}
}

// A corrupt marker must read as "never", not as "just now". Erring towards an
// extra scan is cheap; silently skipping one is the failure that matters.
func TestCorruptMarkerCountsAsNever(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, markerName), []byte("not a number"), 0o644); err != nil {
		t.Fatal(err)
	}

	if !lastFullRun(dir).IsZero() {
		t.Fatal("a corrupt marker must parse as the zero time")
	}
	if !fullRunDue(dir, 7, time.Now()) {
		t.Fatal("a corrupt marker must make a full scan due")
	}
}

func TestRecordFullRunCreatesMissingDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "does", "not", "exist")
	recordFullRun(dir)

	if lastFullRun(dir).IsZero() {
		t.Fatal("recordFullRun must create the cache directory as needed")
	}
}

func TestRoundTripIsRecent(t *testing.T) {
	dir := t.TempDir()
	recordFullRun(dir)

	got := lastFullRun(dir)
	if delta := time.Since(got); delta < 0 || delta > time.Minute {
		t.Fatalf("stamp should be roughly now, got %v (delta %v)", got, delta)
	}
}
