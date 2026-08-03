package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The marker file records when the last full scan completed.
//
// Why this exists: in --diff mode an input that stops moving is never looked
// at again. That is exactly backwards from the risk — the longer a pin sits
// untouched, the more time its owner has had to rename the account or delete
// the repo. Without an escalation, a stale reference to a freed namespace is
// invisible to anyone who only ever runs --diff.
const markerName = "last-full-run"

func markerPath(cacheDir string) string {
	return filepath.Join(cacheDir, markerName)
}

// lastFullRun reports when the last full scan finished. The zero time means
// "never", which is also what a corrupt or unreadable marker maps to: erring
// towards an extra full scan is cheap, skipping one is not.
func lastFullRun(cacheDir string) time.Time {
	raw, err := os.ReadFile(markerPath(cacheDir))
	if err != nil {
		return time.Time{}
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(sec, 0)
}

// recordFullRun stamps the marker with the current time. Failures are silent:
// losing the marker only costs an extra full scan next time.
func recordFullRun(cacheDir string) {
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return
	}
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	_ = os.WriteFile(markerPath(cacheDir), []byte(stamp), 0o644)
}

// fullRunDue reports whether a --diff run should escalate to a full scan.
// everyDays of 0 disables escalation entirely.
func fullRunDue(cacheDir string, everyDays int, now time.Time) bool {
	if everyDays <= 0 {
		return false
	}
	last := lastFullRun(cacheDir)
	if last.IsZero() {
		return true
	}
	return now.Sub(last) >= time.Duration(everyDays)*24*time.Hour
}
