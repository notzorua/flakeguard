package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

type ghRepo struct {
	FullName string `json:"full_name"`
	Archived bool   `json:"archived"`
}

type ghUser struct {
	Login     string    `json:"login"`
	CreatedAt time.Time `json:"created_at"`
}

// Client talks to the GitHub API. It is the only provider with full coverage:
// GitHub publishes account creation dates without authentication, which is
// what makes the owner_reborn rule possible at all.
type Client struct {
	*fetcher
	baseURL string
}

func NewClient(cacheDir string, ttl time.Duration) *Client {
	c := &Client{
		fetcher: newFetcher(cacheDir, ttl),
		baseURL: apiBaseURL("GITHUB_API_URL", "https://api.github.com"),
	}
	if tok := discoverToken("GITHUB_TOKEN", "GH_TOKEN", "gh", "auth", "token"); tok != "" {
		c.setAuth("Authorization", "Bearer "+tok)
	}
	return c
}

func (c *Client) Kind() string   { return "github" }
func (c *Client) Limits() string { return "" }

// SetBaseURL overrides the API address. Needed for tests and for
// GitHub Enterprise, where the API lives on its own domain.
func (c *Client) SetBaseURL(u string) { c.baseURL = strings.TrimSuffix(u, "/") }

// HasToken reports whether we are authenticated.
// Without a token the limit is 60 requests per hour per IP; with one, 5000.
func (c *Client) HasToken() bool { return c.hasAuth() }

func (c *Client) Repo(loc Locked) (RepoStatus, error) {
	var out RepoStatus
	owner, repo := loc.Owner, loc.Repo
	status, body, err := c.get(fmt.Sprintf("%s/repos/%s/%s", c.baseURL, owner, repo),
		map[string]string{"Accept": "application/vnd.github+json"})
	if err != nil {
		return out, err
	}
	if status == http.StatusNotFound {
		out.NotFound = true
		return out, nil
	}

	var r ghRepo
	if err := json.Unmarshal(body, &r); err != nil {
		return out, fmt.Errorf("cannot parse repository response for %s/%s: %w", owner, repo, err)
	}
	out.FullName = r.FullName
	out.Archived = r.Archived
	out.KnowsArchived = true
	return out, nil
}

func (c *Client) Owner(login string) (OwnerStatus, error) {
	var out OwnerStatus
	status, body, err := c.get(c.baseURL+"/users/"+login,
		map[string]string{"Accept": "application/vnd.github+json"})
	if err != nil {
		return out, err
	}
	if status == http.StatusNotFound {
		out.NotFound = true
		out.Known = true
		return out, nil
	}

	var u ghUser
	if err := json.Unmarshal(body, &u); err != nil {
		return out, fmt.Errorf("cannot parse account response for %s: %w", login, err)
	}
	out.CreatedAt = u.CreatedAt
	out.Known = !u.CreatedAt.IsZero()
	return out, nil
}

// apiBaseURL honours an override variable. GitHub Actions sets GITHUB_API_URL
// automatically, and on self-hosted instances it already points to the right host.
func apiBaseURL(envVar, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(envVar)); v != "" {
		return strings.TrimSuffix(v, "/")
	}
	return fallback
}

// discoverToken looks in the environment first, then falls back to a CLI tool
// most people already have configured.
func discoverToken(envVars ...string) string {
	var cli []string
	var envs []string
	for _, v := range envVars {
		if strings.ToUpper(v) == v && strings.Contains(v, "_") {
			envs = append(envs, v)
		} else {
			cli = append(cli, v)
		}
	}

	for _, env := range envs {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			return v
		}
	}
	if len(cli) > 0 {
		out, err := exec.Command(cli[0], cli[1:]...).Output()
		if err == nil {
			return strings.TrimSpace(string(out))
		}
	}
	return ""
}
