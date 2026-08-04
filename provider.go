package main

import "time"

// RepoStatus is what a forge can tell us about a repository.
//
// The Knows* flags matter as much as the values. A forge that cannot report
// archival is different from one reporting "not archived", and collapsing the
// two would invent findings we have no evidence for.
type RepoStatus struct {
	NotFound bool

	// FullName is the canonical owner/repo after any rename. Empty when the
	// forge does not expose it, in which case the rename rule is skipped.
	FullName string

	Archived      bool
	KnowsArchived bool
}

// OwnerStatus is what a forge can tell us about an account.
type OwnerStatus struct {
	NotFound bool

	// CreatedAt drives the owner_reborn rule. Known is false when the forge
	// keeps account creation dates behind authentication, which is the case
	// for GitLab without a token and for SourceHut entirely.
	CreatedAt time.Time
	Known     bool
}

// Provider is one forge we know how to interrogate.
type Provider interface {
	// Kind matches the "type" field of a flake.lock entry: github, gitlab,
	// sourcehut.
	Kind() string

	Repo(loc Locked) (RepoStatus, error)
	Owner(login string) (OwnerStatus, error)

	// Limits describes, in one short phrase, what this provider cannot check.
	// Empty means full coverage. Surfaced under -v so nobody mistakes a quiet
	// run for a thorough one.
	Limits() string
}

// Providers maps a lock-file type to its implementation.
type Providers map[string]Provider

func (p Providers) For(kind string) (Provider, bool) {
	prov, ok := p[kind]
	return prov, ok
}

// DefaultProviders wires up every forge we support, sharing one cache.
func DefaultProviders(cacheDir string, ttl time.Duration, noCache bool) Providers {
	git := NewGitProvider()

	gh := NewClient(cacheDir, ttl)
	gh.NoCache = noCache

	gl := NewGitLabClient(cacheDir, ttl)
	gl.NoCache = noCache

	sh := NewSourceHutClient(cacheDir, ttl)
	sh.NoCache = noCache

	return Providers{
		git.Kind(): git,
		gh.Kind():  gh,
		gl.Kind():  gl,
		sh.Kind():  sh,
	}
}
