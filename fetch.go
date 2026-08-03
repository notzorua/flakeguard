package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// ErrRateLimited is returned when a forge stops answering due to rate limiting.
var ErrRateLimited = fmt.Errorf("API rate limit exhausted")

type cacheEntry struct {
	FetchedAt time.Time       `json:"fetched_at"`
	Status    int             `json:"status"`
	Body      json.RawMessage `json:"body"`
}

// fetcher is the shared HTTP layer: one request path, one on-disk cache,
// one rate-limit story for every forge.
type fetcher struct {
	http     *http.Client
	cacheDir string
	ttl      time.Duration
	NoCache  bool

	// authHeader is applied to every request when name is non-empty.
	// GitHub wants "Authorization: Bearer x", GitLab wants "PRIVATE-TOKEN: x".
	authName  string
	authValue string
}

func newFetcher(cacheDir string, ttl time.Duration) *fetcher {
	return &fetcher{
		http:     &http.Client{Timeout: 15 * time.Second},
		cacheDir: cacheDir,
		ttl:      ttl,
	}
}

func (f *fetcher) setAuth(name, value string) {
	f.authName, f.authValue = name, value
}

func (f *fetcher) hasAuth() bool { return f.authValue != "" }

// get performs a request through the cache. A 404 is cached just like a 200:
// "the repository is gone" is as valid an answer as any other.
//
// A 403 or 429 with no remaining quota becomes ErrRateLimited so the caller
// can explain how to fix it, rather than reporting a generic HTTP failure.
func (f *fetcher) get(url string, headers map[string]string) (int, []byte, error) {
	if !f.NoCache {
		if e, ok := f.readCache(url); ok {
			return e.Status, e.Body, nil
		}
	}

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("User-Agent", "flakeguard")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if f.authName != "" && f.authValue != "" {
		req.Header.Set(f.authName, f.authValue)
	}

	resp, err := f.http.Do(req)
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
		f.writeCache(url, cacheEntry{
			FetchedAt: time.Now(),
			Status:    resp.StatusCode,
			Body:      body,
		})
		return resp.StatusCode, body, nil

	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		if resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("RateLimit-Remaining") == "0" {
			return 0, nil, ErrRateLimited
		}
		return 0, nil, fmt.Errorf("forge returned %d for %s", resp.StatusCode, url)

	default:
		return 0, nil, fmt.Errorf("forge returned %d for %s", resp.StatusCode, url)
	}
}

// head is for forges with no usable metadata API. It only distinguishes
// "exists" from "gone", which is enough for the repo_gone rule.
func (f *fetcher) head(url string) (int, error) {
	req, err := http.NewRequest(http.MethodHead, url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "flakeguard")

	resp, err := f.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("network unreachable: %w", err)
	}
	defer resp.Body.Close()

	return resp.StatusCode, nil
}

func (f *fetcher) cachePath(url string) string {
	sum := sha256.Sum256([]byte(url))
	return filepath.Join(f.cacheDir, hex.EncodeToString(sum[:])[:32]+".json")
}

func (f *fetcher) readCache(url string) (cacheEntry, bool) {
	var e cacheEntry
	raw, err := os.ReadFile(f.cachePath(url))
	if err != nil {
		return e, false
	}
	if json.Unmarshal(raw, &e) != nil {
		return e, false
	}
	if time.Since(e.FetchedAt) > f.ttl {
		return e, false
	}
	return e, true
}

// writeCache fails silently on purpose: a cache miss is no reason to fail the
// check, we will simply hit the network again next time.
func (f *fetcher) writeCache(url string, e cacheEntry) {
	if err := os.MkdirAll(f.cacheDir, 0o755); err != nil {
		return
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return
	}
	_ = os.WriteFile(f.cachePath(url), raw, 0o644)
}
