package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// RepoInfo is the subset of repository data we care about.
type RepoInfo struct {
	FullName string `json:"full_name"` // canonical owner/repo after any renames
	Archived bool   `json:"archived"`
	NotFound bool   `json:"-"`
	PushedAt string `json:"pushed_at"`
}

// UserInfo is the subset of account data we care about.
// CreatedAt is the key field: the main rule is built on it.
type UserInfo struct {
	Login     string    `json:"login"`
	CreatedAt time.Time `json:"created_at"`
	NotFound  bool      `json:"-"`
}

type cacheEntry struct {
	FetchedAt time.Time       `json:"fetched_at"`
	Status    int             `json:"status"`
	Body      json.RawMessage `json:"body"`
}

// Client is a thin GitHub API wrapper with an on-disk cache.
type Client struct {
	http     *http.Client
	token    string
	cacheDir string
	ttl      time.Duration
	baseURL  string
	NoCache  bool
}

// SetBaseURL overrides the API address. Needed for tests and for
// GitHub Enterprise, where the API lives on its own domain.
func (c *Client) SetBaseURL(u string) { c.baseURL = strings.TrimSuffix(u, "/") }

// ErrRateLimited is returned when GitHub stops answering due to rate limiting.
var ErrRateLimited = fmt.Errorf("GitHub API rate limit exhausted")

func NewClient(cacheDir string, ttl time.Duration) *Client {
	return &Client{
		http:     &http.Client{Timeout: 15 * time.Second},
		token:    discoverToken(),
		cacheDir: cacheDir,
		ttl:      ttl,
		baseURL:  apiBaseURL(),
	}
}

// apiBaseURL honours GITHUB_API_URL. GitHub Actions sets that variable
// automatically, and on GitHub Enterprise it already points to the right host.
func apiBaseURL() string {
	if v := strings.TrimSpace(os.Getenv("GITHUB_API_URL")); v != "" {
		return strings.TrimSuffix(v, "/")
	}
	return "https://api.github.com"
}

// HasToken reports whether we are authenticated.
// Without a token the limit is 60 requests per hour per IP; with one, 5000.
func (c *Client) HasToken() bool { return c.token != "" }

// discoverToken looks for a token in three places, by descending priority.
// The third is gh, which most people already have set up.
func discoverToken() string {
	for _, env := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			return v
		}
	}
	out, err := exec.Command("gh", "auth", "token").Output()
	if err == nil {
		return strings.TrimSpace(string(out))
	}
	return ""
}

func (c *Client) Repo(owner, repo string) (RepoInfo, error) {
	var info RepoInfo
	status, body, err := c.get(fmt.Sprintf("%s/repos/%s/%s", c.baseURL, owner, repo))
	if err != nil {
		return info, err
	}
	if status == http.StatusNotFound {
		info.NotFound = true
		return info, nil
	}
	if err := json.Unmarshal(body, &info); err != nil {
		return info, fmt.Errorf("cannot parse repository response for %s/%s: %w", owner, repo, err)
	}
	return info, nil
}

func (c *Client) User(login string) (UserInfo, error) {
	var info UserInfo
	status, body, err := c.get(c.baseURL + "/users/" + login)
	if err != nil {
		return info, err
	}
	if status == http.StatusNotFound {
		info.NotFound = true
		return info, nil
	}
	if err := json.Unmarshal(body, &info); err != nil {
		return info, fmt.Errorf("cannot parse account response for %s: %w", login, err)
	}
	return info, nil
}

// get performs a request through the cache. A 404 is cached just like a 200:
// "the repository is gone" is as valid an answer as any other.
func (c *Client) get(url string) (int, []byte, error) {
	if !c.NoCache {
		if e, ok := c.readCache(url); ok {
			return e.Status, e.Body, nil
		}
	}

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "flakeguard")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("network unreachable: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, err
	}

	switch {
	case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNotFound:
		c.writeCache(url, cacheEntry{
			FetchedAt: time.Now(),
			Status:    resp.StatusCode,
			Body:      body,
		})
		return resp.StatusCode, body, nil

	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		if resp.Header.Get("X-RateLimit-Remaining") == "0" {
			return 0, nil, ErrRateLimited
		}
		return 0, nil, fmt.Errorf("GitHub returned %d for %s", resp.StatusCode, url)

	default:
		return 0, nil, fmt.Errorf("GitHub returned %d for %s", resp.StatusCode, url)
	}
}

func (c *Client) cachePath(url string) string {
	sum := sha256.Sum256([]byte(url))
	return filepath.Join(c.cacheDir, hex.EncodeToString(sum[:])[:32]+".json")
}

func (c *Client) readCache(url string) (cacheEntry, bool) {
	var e cacheEntry
	raw, err := os.ReadFile(c.cachePath(url))
	if err != nil {
		return e, false
	}
	if json.Unmarshal(raw, &e) != nil {
		return e, false
	}
	if time.Since(e.FetchedAt) > c.ttl {
		return e, false
	}
	return e, true
}

// writeCache fails silently on purpose: a cache miss is no reason to fail the
// check, we will simply hit the network again next time.
func (c *Client) writeCache(url string, e cacheEntry) {
	if err := os.MkdirAll(c.cacheDir, 0o755); err != nil {
		return
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return
	}
	_ = os.WriteFile(c.cachePath(url), raw, 0o644)
}
