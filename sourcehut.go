package main

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

// SourceHutClient checks whether a sr.ht repository still exists.
//
// This is the thinnest provider by necessity. SourceHut's metadata lives
// behind a GraphQL API that requires a personal token for every call, and
// there is no public equivalent of GitHub's account endpoint. Requiring a
// token just to learn "does this URL still resolve" is a bad trade, so this
// provider does one HTTP HEAD and reports only repo_gone.
//
// That still covers the precondition for a hijack — a freed namespace — even
// though it cannot tell you the namespace changed hands.
type SourceHutClient struct {
	*fetcher
	baseURL string
}

func NewSourceHutClient(cacheDir string, ttl time.Duration) *SourceHutClient {
	return &SourceHutClient{
		fetcher: newFetcher(cacheDir, ttl),
		baseURL: apiBaseURL("SOURCEHUT_URL", "https://git.sr.ht"),
	}
}

func (c *SourceHutClient) Kind() string { return "sourcehut" }

func (c *SourceHutClient) Limits() string {
	return "existence only; rename, archival and owner age unavailable"
}

func (c *SourceHutClient) SetBaseURL(u string) { c.baseURL = strings.TrimSuffix(u, "/") }

func (c *SourceHutClient) Repo(loc Locked) (RepoStatus, error) {
	var out RepoStatus
	owner, repo := loc.Owner, loc.Repo

	// sr.ht owners carry a leading tilde; flake.lock may or may not include it.
	if !strings.HasPrefix(owner, "~") {
		owner = "~" + owner
	}

	status, err := c.head(fmt.Sprintf("%s/%s/%s", c.baseURL, owner, repo))
	if err != nil {
		return out, err
	}
	switch status {
	case http.StatusOK:
		return out, nil
	case http.StatusNotFound:
		out.NotFound = true
		return out, nil
	default:
		return out, fmt.Errorf("sourcehut returned %d for %s/%s", status, owner, repo)
	}
}

// Owner always reports "unknown": SourceHut publishes no account creation date.
func (c *SourceHutClient) Owner(string) (OwnerStatus, error) {
	return OwnerStatus{}, nil
}
