package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// fakeGitLab stubs the project and user endpoints. Keys for projects are the
// plain "owner/repo"; the handler decodes the %2F-escaped path GitLab uses.
func fakeGitLab(t *testing.T, projects, users map[string]string, withToken bool) (*GitLabClient, *httptest.Server) {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case len(r.URL.Path) > 10 && r.URL.Path[:10] == "/projects/":
			id, err := url.PathUnescape(r.URL.Path[10:])
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			body, ok := projects[id]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"message":"404 Project Not Found"}`)
				return
			}
			fmt.Fprint(w, body)

		case r.URL.Path == "/users":
			body, ok := users[r.URL.Query().Get("username")]
			if !ok {
				fmt.Fprint(w, `[]`)
				return
			}
			fmt.Fprint(w, body)

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	c := NewGitLabClient(t.TempDir(), time.Hour)
	c.SetBaseURL(srv.URL)
	c.NoCache = true
	if withToken {
		c.setAuth("PRIVATE-TOKEN", "test-token")
	} else {
		c.setAuth("", "")
	}
	return c, srv
}

func TestGitLabDetectsMissingProject(t *testing.T) {
	c, _ := fakeGitLab(t, map[string]string{}, map[string]string{}, false)

	in := Input{Name: "gone", Locked: Locked{
		Type: "gitlab", Owner: "nobody", Repo: "nothing", LastModified: time.Now().Unix(),
	}}
	res, err := Check([]Input{in}, Providers{c.Kind(): c}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if sev, ok := rules(res)["repo_gone"]; !ok || sev != SevCritical {
		t.Fatalf("expected critical repo_gone, got %+v", res.Findings)
	}
}

func TestGitLabDetectsRename(t *testing.T) {
	c, _ := fakeGitLab(t,
		map[string]string{"olduser/tool": `{"path_with_namespace":"newuser/tool","archived":false}`},
		map[string]string{}, false)

	in := Input{Name: "tool", Locked: Locked{
		Type: "gitlab", Owner: "olduser", Repo: "tool",
		LastModified: time.Now().AddDate(0, 0, -5).Unix(),
	}}
	res, err := Check([]Input{in}, Providers{c.Kind(): c}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if sev, ok := rules(res)["moved"]; !ok || sev != SevWarn {
		t.Fatalf("expected warn moved, got %+v", res.Findings)
	}
}

// Without a token GitLab hides account creation dates. The rule must stay
// silent rather than guess, and the gap must be reported.
func TestGitLabWithoutTokenReportsReducedCoverage(t *testing.T) {
	c, _ := fakeGitLab(t,
		map[string]string{"vasya/tool": `{"path_with_namespace":"vasya/tool","archived":false}`},
		map[string]string{"vasya": `[{"username":"vasya","created_at":"2026-07-01T00:00:00Z"}]`},
		false)

	pinned := time.Date(2024, 3, 11, 0, 0, 0, 0, time.UTC)
	in := Input{Name: "tool", Locked: Locked{
		Type: "gitlab", Owner: "vasya", Repo: "tool", LastModified: pinned.Unix(),
	}}
	res, err := Check([]Input{in}, Providers{c.Kind(): c}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, found := rules(res)["owner_reborn"]; found {
		t.Fatal("owner_reborn must not fire without a token: the date was never fetched")
	}
	if !res.Incomplete || len(res.Partial) != 1 {
		t.Fatalf("reduced coverage must be reported, got %+v", res)
	}
}

// With a token the flagship rule works on GitLab too.
func TestGitLabWithTokenDetectsOwnerReborn(t *testing.T) {
	c, _ := fakeGitLab(t,
		map[string]string{"vasya/tool": `{"path_with_namespace":"vasya/tool","archived":false}`},
		map[string]string{"vasya": `[{"username":"vasya","created_at":"2026-07-01T00:00:00Z"}]`},
		true)

	pinned := time.Date(2024, 3, 11, 0, 0, 0, 0, time.UTC)
	in := Input{Name: "tool", Locked: Locked{
		Type: "gitlab", Owner: "vasya", Repo: "tool", LastModified: pinned.Unix(),
	}}
	res, err := Check([]Input{in}, Providers{c.Kind(): c}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if sev, ok := rules(res)["owner_reborn"]; !ok || sev != SevCritical {
		t.Fatalf("expected critical owner_reborn with a token, got %+v", res.Findings)
	}
	if len(res.Partial) != 0 {
		t.Fatalf("coverage is full with a token, got %+v", res.Partial)
	}
}

func fakeSourceHut(t *testing.T, existing map[string]bool) *SourceHutClient {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if existing[r.URL.Path] {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	c := NewSourceHutClient(t.TempDir(), time.Hour)
	c.SetBaseURL(srv.URL)
	return c
}

func TestSourceHutDetectsMissingRepo(t *testing.T) {
	c := fakeSourceHut(t, map[string]bool{})

	in := Input{Name: "gone", Locked: Locked{
		Type: "sourcehut", Owner: "someone", Repo: "nothing", LastModified: time.Now().Unix(),
	}}
	res, err := Check([]Input{in}, Providers{c.Kind(): c}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if sev, ok := rules(res)["repo_gone"]; !ok || sev != SevCritical {
		t.Fatalf("expected critical repo_gone, got %+v", res.Findings)
	}
}

// The tilde is conventional on sr.ht and may be absent from flake.lock;
// both spellings must reach the same URL.
func TestSourceHutTildeIsOptional(t *testing.T) {
	c := fakeSourceHut(t, map[string]bool{"/~someone/tool": true})

	for _, owner := range []string{"someone", "~someone"} {
		in := Input{Name: "tool", Locked: Locked{
			Type: "sourcehut", Owner: owner, Repo: "tool",
			LastModified: time.Now().AddDate(0, 0, -5).Unix(),
		}}
		res, err := Check([]Input{in}, Providers{c.Kind(): c}, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if _, found := rules(res)["repo_gone"]; found {
			t.Fatalf("owner %q should have resolved, got %+v", owner, res.Findings)
		}
	}
}

func TestSourceHutAlwaysReportsItsLimits(t *testing.T) {
	c := fakeSourceHut(t, map[string]bool{"/~someone/tool": true})

	in := Input{Name: "tool", Locked: Locked{
		Type: "sourcehut", Owner: "someone", Repo: "tool",
		LastModified: time.Now().AddDate(0, 0, -5).Unix(),
	}}
	res, err := Check([]Input{in}, Providers{c.Kind(): c}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Incomplete || len(res.Partial) != 1 {
		t.Fatalf("sourcehut coverage is always partial and must say so, got %+v", res)
	}
}

// Reduced coverage is a property of the forge, not of each input, so ten
// gitlab inputs must still produce exactly one note.
func TestPartialCoverageReportedOncePerForge(t *testing.T) {
	projects := map[string]string{}
	var inputs []Input
	for i := 0; i < 10; i++ {
		name := fmt.Sprintf("proj%d", i)
		projects["owner/"+name] = fmt.Sprintf(`{"path_with_namespace":"owner/%s","archived":false}`, name)
		inputs = append(inputs, Input{Name: name, Locked: Locked{
			Type: "gitlab", Owner: "owner", Repo: name,
			LastModified: time.Now().AddDate(0, 0, -5).Unix(),
		}})
	}
	c, _ := fakeGitLab(t, projects, map[string]string{}, false)

	res, err := Check(inputs, Providers{c.Kind(): c}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Partial) != 1 {
		t.Fatalf("expected one note for ten inputs, got %+v", res.Partial)
	}
	if res.Checked != 10 {
		t.Fatalf("all ten inputs should have been checked, got %d", res.Checked)
	}
}

// An unknown forge must be listed as skipped, never silently passed over.
func TestUnknownForgeIsSkippedLoudly(t *testing.T) {
	in := Input{Name: "tar", Locked: Locked{Type: "tarball", URL: "https://example.com/x.tar.gz"}}

	res, err := Check([]Input{in}, Providers{}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Incomplete || len(res.Skipped) != 1 {
		t.Fatalf("an unsupported input must land in skipped: %+v", res)
	}
	if res.Checked != 0 {
		t.Fatalf("nothing was checked, got Checked=%d", res.Checked)
	}
}
