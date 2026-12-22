package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const version = "0.2.0"

// Exit codes. The whole shell and CI integration rests on these: 2 is kept
// separate from 1 because "found a problem" and "the tool itself broke" are
// different situations that callers must react to differently.
const (
	exitOK      = 0
	exitError   = 1
	exitFinding = 2
)

func main() {
	os.Exit(run())
}

func run() int {
	var (
		diffOld   = flag.String("diff", "", "only check inputs that changed relative to this lock file")
		asJSON    = flag.Bool("json", false, "emit JSON")
		strict    = flag.Bool("strict", false, "treat warn as a failure, not just critical")
		verbose   = flag.Bool("v", false, "print a report even when everything is clean")
		staleDays = flag.Int("stale-days", 365, "age in days at which a pin counts as stale (0 disables)")
		allowCSV  = flag.String("allow", "", "comma-separated inputs to skip")
		fullEvery = flag.Int("full-every", 7, "in --diff mode, escalate to a full scan every N days (0 disables)")
		noCache   = flag.Bool("no-cache", false, "ignore the cache")
		showVer   = flag.Bool("version", false, "print version")
	)

	flag.Usage = usage
	flag.Parse()

	if *showVer {
		fmt.Println("flakeguard " + version)
		return exitOK
	}

	lockPath := flag.Arg(0)
	if lockPath == "" {
		lockPath = "flake.lock"
	}
	if st, err := os.Stat(lockPath); err == nil && st.IsDir() {
		lockPath = filepath.Join(lockPath, "flake.lock")
	}

	inputs, err := ParseLock(lockPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "flakeguard:", err)
		return exitError
	}

	cacheDir := filepath.Join(userCacheDir(), "flakeguard")

	// Diff mode: check only what actually moved. Unchanged inputs are still
	// covered by their previous narHash, so there is nothing to verify.
	//
	// The exception is the periodic escalation below. An input that stops
	// moving would otherwise never be looked at again, which is backwards:
	// a pin nobody touches is precisely the one whose owner has had time to
	// rename the account out from under it.
	fullScan := true
	if *diffOld != "" {
		if fullRunDue(cacheDir, *fullEvery, time.Now()) {
			if *verbose {
				fmt.Fprintf(os.Stderr,
					"flakeguard: last full scan was over %d days ago, checking every input\n",
					*fullEvery)
			}
		} else {
			fullScan = false
			old, err := ParseLock(*diffOld)
			if err != nil {
				fmt.Fprintln(os.Stderr, "flakeguard:", err)
				return exitError
			}
			inputs = DiffLocks(old, inputs)
			if len(inputs) == 0 {
				// Said out loud even without -v: if the caller expected an
				// update, identical lock files usually mean it failed.
				fmt.Fprintln(os.Stderr,
					"flakeguard: no inputs changed, nothing checked (if you expected an update, check that `nix flake update` succeeded)")
				return exitOK
			}
		}
	}

	provs := DefaultProviders(cacheDir, 24*time.Hour, *noCache)

	res, err := Check(inputs, provs, Options{
		StaleDays: *staleDays,
		Allow:     parseAllow(*allowCSV),
	})
	if err != nil {
		if errors.Is(err, ErrRateLimited) {
			fmt.Fprintln(os.Stderr, "flakeguard: check failed, inputs NOT verified:", err)
			if gh, ok := provs.For("github"); ok {
				if c, isGH := gh.(*Client); isGH && !c.HasToken() {
					fmt.Fprintln(os.Stderr, "  Without a token GitHub allows 60 requests per hour. Set one:")
					fmt.Fprintln(os.Stderr, "    export GITHUB_TOKEN=$(gh auth token)")
				}
			}
			return exitError
		}
		fmt.Fprintln(os.Stderr, "flakeguard: check failed, inputs NOT verified:", err)
		return exitError
	}

	// The scan completed, so every input has been seen. Stamp the marker even
	// when findings exist: a repo with a permanent warning would otherwise
	// escalate on every single run.
	if fullScan {
		recordFullRun(cacheDir)
	}

	p := newPrinter(os.Stderr)
	if *asJSON {
		p = newPrinter(os.Stdout)
		if err := p.JSON(res); err != nil {
			fmt.Fprintln(os.Stderr, "flakeguard:", err)
			return exitError
		}
	} else {
		p.Text(res, *verbose)
	}

	threshold := SevCritical
	if *strict {
		threshold = SevWarn
	}
	if res.Worst() >= threshold {
		return exitFinding
	}
	return exitOK
}

func parseAllow(csv string) map[string]bool {
	allow := map[string]bool{}
	for _, s := range strings.Split(csv, ",") {
		if s = strings.TrimSpace(s); s != "" {
			allow[s] = true
		}
	}
	return allow
}

func userCacheDir() string {
	if d, err := os.UserCacheDir(); err == nil {
		return d
	}
	return os.TempDir()
}

func usage() {
	fmt.Fprint(os.Stderr, `flakeguard checks whether the GitHub accounts whose code your flake
executes at build time have changed hands.

Usage:
  flakeguard [flags] [path to flake.lock or to its directory]

Exit codes:
  0  clean
  1  the tool itself failed (no network, bad file, rate limit)
  2  a problem was found

Examples:
  flakeguard                                   check ./flake.lock
  flakeguard --diff flake.lock.bak flake.lock  only inputs that changed
  flakeguard --json --strict                   for CI

Flags:
`)
	flag.PrintDefaults()
}
