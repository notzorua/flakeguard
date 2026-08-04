package main

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

// GitProvider handles plain git remotes: the `git+https://` and `git+http://`
// inputs that belong to no forge we can query.
//
// It uses `git ls-remote`, which needs no API, no token and no account. That
// buys exactly one thing — whether the remote still answers — and this
// provider claims nothing beyond it.
//
// In particular it does NOT report whether the pinned revision still exists.
// `git ls-remote` lists ref tips only, so a perfectly healthy commit three
// deep in a branch's history is absent from the output. Treating that absence
// as evidence would fire on almost every input, which is how a security tool
// gets switched off.
type GitProvider struct {
	timeout time.Duration
}

func NewGitProvider() *GitProvider {
	return &GitProvider{timeout: 20 * time.Second}
}

func (g *GitProvider) Kind() string { return "git" }

func (g *GitProvider) Limits() string {
	return "reachability only; no owner, rename or archival data exists for plain remotes"
}

// Repo asks the remote whether it still has any refs.
func (g *GitProvider) Repo(loc Locked) (RepoStatus, error) {
	var out RepoStatus

	remote, err := safeRemoteURL(loc.URL)
	if err != nil {
		return out, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), g.timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", "ls-remote", "--quiet", "--exit-code", "--", remote, "HEAD")

	// Without this git will happily block forever on a credential prompt when
	// a repository turns private, which reads as a hang rather than a finding.
	cmd.Env = append(cmd.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=",
		"SSH_ASKPASS=",
	)

	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return out, fmt.Errorf("timed out reaching %s", remote)
		}
		// git exits non-zero both for "gone" and for "cannot reach". We cannot
		// tell those apart without parsing localised stderr, so we report the
		// stronger claim only as what it is: the remote did not answer.
		out.NotFound = true
		return out, nil
	}

	return out, nil
}

// Owner is meaningless for a plain remote: there is no account behind a URL.
func (g *GitProvider) Owner(string) (OwnerStatus, error) {
	return OwnerStatus{}, nil
}

// safeRemoteURL refuses anything that is not plain HTTP(S).
//
// This is not paranoia. Git supports `ext::` remotes, which execute a shell
// command by design — `git ls-remote 'ext::sh -c whoami'` runs whoami. The URL
// here comes out of a lock file that a pull request can modify, so handing it
// to git unchecked would turn a security scanner into a way to run code on
// whatever machine scans the PR.
//
// Allowing only http and https, and rejecting anything that could be read as
// an option, keeps that door shut.
func safeRemoteURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "git+")

	if raw == "" {
		return "", fmt.Errorf("git input has no url")
	}
	if strings.HasPrefix(raw, "-") {
		return "", fmt.Errorf("refusing url that looks like a command-line option: %q", raw)
	}

	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("cannot parse git url %q: %w", raw, err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return "", fmt.Errorf("refusing non-http git url scheme %q (only http and https are checked)", u.Scheme)
	}
	if u.Host == "" {
		return "", fmt.Errorf("git url %q has no host", raw)
	}

	return u.String(), nil
}
