package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
)

// Locked mirrors the "locked" block of a flake.lock node:
// what is actually pinned, as opposed to what was requested.
type Locked struct {
	Type         string `json:"type"`
	Owner        string `json:"owner"`
	Repo         string `json:"repo"`
	Rev          string `json:"rev"`
	Ref          string `json:"ref"`
	NarHash      string `json:"narHash"`
	LastModified int64  `json:"lastModified"`
	URL          string `json:"url"`
}

type node struct {
	Locked *Locked `json:"locked,omitempty"`
}

type lockFile struct {
	Nodes   map[string]node `json:"nodes"`
	Root    string          `json:"root"`
	Version int             `json:"version"`
}

// Input is a single flake input ready to be checked.
type Input struct {
	Name   string
	Locked Locked
}

// IsGitHub reports whether we can check this input through the GitHub API.
func (i Input) IsGitHub() bool {
	return i.Locked.Type == "github" && i.Locked.Owner != "" && i.Locked.Repo != ""
}

// Slug renders the input's address for display.
func (i Input) Slug() string {
	switch i.Locked.Type {
	case "github":
		return fmt.Sprintf("github:%s/%s", i.Locked.Owner, i.Locked.Repo)
	case "gitlab", "sourcehut":
		return fmt.Sprintf("%s:%s/%s", i.Locked.Type, i.Locked.Owner, i.Locked.Repo)
	case "":
		return "(untyped)"
	default:
		if i.Locked.URL != "" {
			return i.Locked.URL
		}
		return i.Locked.Type
	}
}

// ShortRev returns the first 7 characters of the commit, as git does.
func (i Input) ShortRev() string {
	if len(i.Locked.Rev) > 7 {
		return i.Locked.Rev[:7]
	}
	return i.Locked.Rev
}

// ParseLock reads a flake.lock and returns its inputs sorted by name.
// The root node is skipped: it has no locked block, it is our own repo.
func ParseLock(path string) ([]Input, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}

	var lf lockFile
	if err := json.Unmarshal(raw, &lf); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON: %w", path, err)
	}
	if len(lf.Nodes) == 0 {
		return nil, fmt.Errorf("%s: no nodes found", path)
	}

	var inputs []Input
	for name, n := range lf.Nodes {
		if name == lf.Root || n.Locked == nil {
			continue
		}
		inputs = append(inputs, Input{Name: name, Locked: *n.Locked})
	}

	sort.Slice(inputs, func(a, b int) bool { return inputs[a].Name < inputs[b].Name })
	return inputs, nil
}

// DiffLocks returns only those inputs of the new lock file that changed
// relative to the old one, plus any that are entirely new.
//
// This is where the savings are: a typical `nix flake update` moves two to
// five inputs, not all thirty. The rest are still covered by their previous
// narHash, so there is nothing to check.
func DiffLocks(old, new []Input) []Input {
	prev := make(map[string]string, len(old))
	for _, i := range old {
		prev[i.Name] = i.Locked.Rev
	}

	var changed []Input
	for _, i := range new {
		if was, existed := prev[i.Name]; !existed || was != i.Locked.Rev {
			changed = append(changed, i)
		}
	}
	return changed
}
