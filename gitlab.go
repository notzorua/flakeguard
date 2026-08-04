package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

type glProject struct {
	PathWithNamespace string `json:"path_with_namespace"`
	Archived          bool   `json:"archived"`
}

type glUser struct {
	Username  string    `json:"username"`
	CreatedAt time.Time `json:"created_at"`
}

// GitLabClient talks to a GitLab instance.
//
// Coverage is deliberately partial and says so. The project endpoint is public,
// which gives repo_gone, moved and archived. Account creation dates, however,
// sit behind authentication on GitLab: the single-user endpoint requires a
// signed-in request, and the public list endpoint returns a trimmed set of
// fields without created_at.
//
// So owner_reborn — the rule that actually catches a hijack — only runs when
// GITLAB_TOKEN is set. Rather than guess, we report the gap.
type GitLabClient struct {
	*fetcher
	baseURL string
}

func NewGitLabClient(cacheDir string, ttl time.Duration) *GitLabClient {
	c := &GitLabClient{
		fetcher: newFetcher(cacheDir, ttl),
		baseURL: apiBaseURL("GITLAB_API_URL", "https://gitlab.com/api/v4"),
	}
	if tok := discoverToken("GITLAB_TOKEN", "CI_JOB_TOKEN"); tok != "" {
		c.setAuth("PRIVATE-TOKEN", tok)
	}
	return c
}

func (c *GitLabClient) Kind() string { return "gitlab" }

func (c *GitLabClient) Limits() string {
	if c.hasAuth() {
		return ""
	}
	return "owner age not checked (set GITLAB_TOKEN)"
}

func (c *GitLabClient) SetBaseURL(u string) { c.baseURL = u }

func (c *GitLabClient) Repo(loc Locked) (RepoStatus, error) {
	var out RepoStatus
	owner, repo := loc.Owner, loc.Repo

	// GitLab addresses a project by its URL-encoded full path, so the slash
	// between owner and repo has to become %2F.
	id := url.PathEscape(owner + "/" + repo)
	status, body, err := c.get(fmt.Sprintf("%s/projects/%s", c.baseURL, id), nil)
	if err != nil {
		return out, err
	}
	if status == http.StatusNotFound {
		out.NotFound = true
		return out, nil
	}

	var p glProject
	if err := json.Unmarshal(body, &p); err != nil {
		return out, fmt.Errorf("cannot parse project response for %s/%s: %w", owner, repo, err)
	}
	out.FullName = p.PathWithNamespace
	out.Archived = p.Archived
	out.KnowsArchived = true
	return out, nil
}

func (c *GitLabClient) Owner(login string) (OwnerStatus, error) {
	var out OwnerStatus

	// Without a token the creation date is simply not available. Reporting
	// Known=false is the honest answer; inventing a zero date would silently
	// disable the rule while looking like it ran.
	if !c.hasAuth() {
		return out, nil
	}

	status, body, err := c.get(fmt.Sprintf("%s/users?username=%s", c.baseURL, url.QueryEscape(login)), nil)
	if err != nil {
		return out, err
	}
	if status == http.StatusNotFound {
		out.NotFound = true
		out.Known = true
		return out, nil
	}

	// The endpoint returns an array; an empty one means no such account.
	var users []glUser
	if err := json.Unmarshal(body, &users); err != nil {
		return out, fmt.Errorf("cannot parse account response for %s: %w", login, err)
	}
	if len(users) == 0 {
		// Could be a group rather than a user, so this is not proof of absence.
		return out, nil
	}

	out.CreatedAt = users[0].CreatedAt
	out.Known = !users[0].CreatedAt.IsZero()
	return out, nil
}
