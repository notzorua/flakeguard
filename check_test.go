package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeGitHub spins up a stub in place of the real API.
// repos: "owner/repo" -> JSON, users: "login" -> JSON.
// A missing key yields 404, which is what "deleted" looks like.
func fakeGitHub(t *testing.T, repos, users map[string]string) Providers {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body string
		var ok bool

		switch {
		case len(r.URL.Path) > 7 && r.URL.Path[:7] == "/repos/":
			body, ok = repos[r.URL.Path[7:]]
		case len(r.URL.Path) > 7 && r.URL.Path[:7] == "/users/":
			body, ok = users[r.URL.Path[7:]]
		}

		if !ok {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"Not Found"}`)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)

	c := NewClient(t.TempDir(), time.Hour)
	c.SetBaseURL(srv.URL)
	c.NoCache = true
	return Providers{c.Kind(): c}
}

func input(name, owner, repo string, pinned time.Time) Input {
	return Input{
		Name: name,
		Locked: Locked{
			Type:         "github",
			Owner:        owner,
			Repo:         repo,
			Rev:          "abcdef1234567890abcdef1234567890abcdef12",
			LastModified: pinned.Unix(),
		},
	}
}

func rules(res *Result) map[string]Severity {
	m := map[string]Severity{}
	for _, f := range res.Findings {
		m[f.Rule] = f.Severity
	}
	return m
}

func TestCleanInputProducesNothing(t *testing.T) {
	pinned := time.Now().AddDate(0, 0, -10)
	gh := fakeGitHub(t,
		map[string]string{"NixOS/nixpkgs": `{"full_name":"NixOS/nixpkgs","archived":false}`},
		map[string]string{"NixOS": `{"login":"NixOS","created_at":"2003-01-01T00:00:00Z"}`},
	)

	res, err := Check([]Input{input("nixpkgs", "NixOS", "nixpkgs", pinned)}, gh, Options{StaleDays: 365})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Findings) != 0 {
		t.Fatalf("a healthy input must produce no findings, got: %+v", res.Findings)
	}
	if res.Worst() != SevOK {
		t.Fatalf("expected SevOK, got %v", res.Worst())
	}
}

// The key test: the owner account is younger than the commit we pin.
// That is what a hijacked namespace looks like.
func TestOwnerRebornIsCritical(t *testing.T) {
	pinned := time.Date(2024, 3, 11, 0, 0, 0, 0, time.UTC)
	gh := fakeGitHub(t,
		map[string]string{"vasya/tool": `{"full_name":"vasya/tool","archived":false}`},
		map[string]string{"vasya": `{"login":"vasya","created_at":"2026-07-01T00:00:00Z"}`},
	)

	res, err := Check([]Input{input("some-tool", "vasya", "tool", pinned)}, gh, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if sev, ok := rules(res)["owner_reborn"]; !ok || sev != SevCritical {
		t.Fatalf("expected critical owner_reborn, got %+v", res.Findings)
	}
}

// The inverse: an account older than the pin is normal and must stay quiet.
func TestOlderOwnerIsFine(t *testing.T) {
	pinned := time.Date(2024, 3, 11, 0, 0, 0, 0, time.UTC)
	gh := fakeGitHub(t,
		map[string]string{"vasya/tool": `{"full_name":"vasya/tool","archived":false}`},
		map[string]string{"vasya": `{"login":"vasya","created_at":"2015-01-01T00:00:00Z"}`},
	)

	res, err := Check([]Input{input("some-tool", "vasya", "tool", pinned)}, gh, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, found := rules(res)["owner_reborn"]; found {
		t.Fatalf("false positive on a normal account: %+v", res.Findings)
	}
}

func TestRepoGoneIsCritical(t *testing.T) {
	gh := fakeGitHub(t, map[string]string{}, map[string]string{})

	res, err := Check([]Input{input("dead", "nobody", "nothing", time.Now())}, gh, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if sev, ok := rules(res)["repo_gone"]; !ok || sev != SevCritical {
		t.Fatalf("expected critical repo_gone, got %+v", res.Findings)
	}
	// After repo_gone the remaining rules must not run: there is no
	// repository left to inspect.
	if len(res.Findings) != 1 {
		t.Fatalf("expected exactly one finding, got %+v", res.Findings)
	}
}

func TestMovedIsWarn(t *testing.T) {
	gh := fakeGitHub(t,
		map[string]string{"olduser/tool": `{"full_name":"newuser/tool","archived":false}`},
		map[string]string{"olduser": `{"login":"olduser","created_at":"2015-01-01T00:00:00Z"}`},
	)

	res, err := Check([]Input{input("tool", "olduser", "tool", time.Now().AddDate(0, 0, -5))}, gh, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if sev, ok := rules(res)["moved"]; !ok || sev != SevWarn {
		t.Fatalf("expected warn moved, got %+v", res.Findings)
	}
}

// GitHub names are case-insensitive: NixOS and nixos are the same address.
// Without this test it is easy to ship a noisy false positive.
func TestCaseDifferenceIsNotAMove(t *testing.T) {
	gh := fakeGitHub(t,
		map[string]string{"nixos/nixpkgs": `{"full_name":"NixOS/nixpkgs","archived":false}`},
		map[string]string{"nixos": `{"login":"NixOS","created_at":"2003-01-01T00:00:00Z"}`},
	)

	res, err := Check([]Input{input("nixpkgs", "nixos", "nixpkgs", time.Now().AddDate(0, 0, -5))}, gh, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, found := rules(res)["moved"]; found {
		t.Fatalf("a case difference must not count as a move: %+v", res.Findings)
	}
}

func TestArchivedAndStale(t *testing.T) {
	pinned := time.Now().AddDate(-2, 0, 0)
	gh := fakeGitHub(t,
		map[string]string{"someone/old": `{"full_name":"someone/old","archived":true}`},
		map[string]string{"someone": `{"login":"someone","created_at":"2010-01-01T00:00:00Z"}`},
	)

	res, err := Check([]Input{input("old", "someone", "old", pinned)}, gh, Options{StaleDays: 365})
	if err != nil {
		t.Fatal(err)
	}
	r := rules(res)
	if r["archived"] != SevWarn {
		t.Fatalf("expected warn archived: %+v", res.Findings)
	}
	if r["stale"] != SevInfo {
		t.Fatalf("expected info stale: %+v", res.Findings)
	}
	if res.Worst() != SevWarn {
		t.Fatalf("worst should be warn, got %v", res.Worst())
	}
}

func TestAllowSkipsInput(t *testing.T) {
	gh := fakeGitHub(t, map[string]string{}, map[string]string{})

	res, err := Check([]Input{input("dead", "nobody", "nothing", time.Now())}, gh,
		Options{Allow: map[string]bool{"dead": true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Findings) != 0 {
		t.Fatalf("an allowed input must not be checked: %+v", res.Findings)
	}
}

func TestNonGitHubInputIsSkippedHonestly(t *testing.T) {
	gh := fakeGitHub(t, map[string]string{}, map[string]string{})

	in := Input{Name: "tar", Locked: Locked{Type: "tarball", URL: "https://example.com/x.tar.gz"}}
	res, err := Check([]Input{in}, gh, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Incomplete || len(res.Skipped) != 1 {
		t.Fatalf("an uncheckable input must land in skipped: %+v", res)
	}
	if len(res.Findings) != 0 {
		t.Fatalf("an uncheckable input must produce no findings: %+v", res.Findings)
	}
}

// A failed check must name the input it failed on, and must stay recognisable
// as a rate limit so that main can print the token hint.
func TestErrorNamesInput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)

	c := NewClient(t.TempDir(), time.Hour)
	c.SetBaseURL(srv.URL)
	c.NoCache = true

	_, err := Check([]Input{input("nixpkgs", "NixOS", "nixpkgs", time.Now())},
		Providers{c.Kind(): c}, Options{})
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited, got %v", err)
	}
	if !strings.Contains(err.Error(), "input nixpkgs (github:NixOS/nixpkgs)") {
		t.Fatalf("error does not name the input: %v", err)
	}
}
