package main

import (
	"fmt"
	"strings"
	"time"
)

type Severity int

const (
	SevOK Severity = iota
	SevInfo
	SevWarn
	SevCritical
)

func (s Severity) String() string {
	switch s {
	case SevCritical:
		return "critical"
	case SevWarn:
		return "warn"
	case SevInfo:
		return "info"
	default:
		return "ok"
	}
}

// Finding is one issue detected on one input.
type Finding struct {
	Input    string   `json:"input"`
	Slug     string   `json:"slug"`
	Rule     string   `json:"rule"`
	Severity Severity `json:"-"`
	Level    string   `json:"severity"`
	Message  string   `json:"message"`
	Advice   string   `json:"advice,omitempty"`
}

// Result is the outcome across all inputs.
type Result struct {
	Findings   []Finding `json:"findings"`
	Checked    int       `json:"checked"`
	Skipped    []string  `json:"skipped,omitempty"`
	Incomplete bool      `json:"incomplete"`
}

func (r *Result) Worst() Severity {
	worst := SevOK
	for _, f := range r.Findings {
		if f.Severity > worst {
			worst = f.Severity
		}
	}
	return worst
}

// Options tunes the check.
type Options struct {
	StaleDays int
	Allow     map[string]bool
}

// Check runs the rules over a list of inputs.
//
// There are deliberately few rules. A tool that emits two dozen warnings on a
// healthy config gets switched off within a week, and then it protects nobody.
func Check(inputs []Input, gh *Client, opt Options) (*Result, error) {
	res := &Result{}

	for _, in := range inputs {
		if opt.Allow[in.Name] {
			continue
		}
		if !in.IsGitHub() {
			res.Skipped = append(res.Skipped,
				fmt.Sprintf("%s (type %q, only github is supported)", in.Name, in.Locked.Type))
			res.Incomplete = true
			continue
		}

		fs, err := checkOne(in, gh, opt)
		if err != nil {
			return res, err
		}
		res.Findings = append(res.Findings, fs...)
		res.Checked++
	}

	return res, nil
}

func checkOne(in Input, gh *Client, opt Options) ([]Finding, error) {
	var out []Finding
	add := func(rule string, sev Severity, msg, advice string) {
		out = append(out, Finding{
			Input:    in.Name,
			Slug:     in.Slug(),
			Rule:     rule,
			Severity: sev,
			Level:    sev.String(),
			Message:  msg,
			Advice:   advice,
		})
	}

	repo, err := gh.Repo(in.Locked.Owner, in.Locked.Repo)
	if err != nil {
		return nil, err
	}

	// Rule 1: the repository is gone.
	// The namespace is free for anyone to claim, and the next update of this
	// input will fail outright.
	if repo.NotFound {
		add("repo_gone", SevCritical,
			"repository not found: deleted or made private",
			"the namespace is free for anyone to claim; drop this input or point it at a fork")
		return out, nil
	}

	// Rule 2: the repository moved.
	// GitHub redirected us to a new name, which means the old address is
	// currently unclaimed and a stranger could take it.
	want := strings.ToLower(in.Locked.Owner + "/" + in.Locked.Repo)
	got := strings.ToLower(repo.FullName)
	if repo.FullName != "" && want != got {
		add("moved", SevWarn,
			fmt.Sprintf("renamed: %s -> %s", want, repo.FullName),
			"the old address is unclaimed right now; repin to the new name before someone else takes it")
	}

	// Rule 3, the important one. The owner's account is younger than the
	// commit we pin. That is physically impossible: nobody could have pushed
	// a commit from an account that did not exist yet. The name changed hands,
	// which is exactly what repojacking looks like.
	if in.Locked.LastModified > 0 {
		user, err := gh.User(in.Locked.Owner)
		if err != nil {
			return nil, err
		}
		pinned := time.Unix(in.Locked.LastModified, 0).UTC()

		switch {
		case user.NotFound:
			add("owner_gone", SevCritical,
				fmt.Sprintf("account %s does not exist, yet the repository responds", in.Locked.Owner),
				"check by hand who controls this address now")

		case !user.CreatedAt.IsZero() && user.CreatedAt.After(pinned):
			add("owner_reborn", SevCritical,
				fmt.Sprintf("account %s was created %s, but the pin references a commit from %s",
					in.Locked.Owner,
					user.CreatedAt.Format("2006-01-02"),
					pinned.Format("2006-01-02")),
				"this name changed hands: do not update this input until you have verified it manually")
		}
	}

	// Rule 4: archived. Not dangerous, but no more fixes or security updates
	// will ever come from here.
	if repo.Archived {
		add("archived", SevWarn,
			"repository archived by its author",
			"no further updates will land; look for a fork or a replacement")
	}

	// Rule 5: the pin is old. Informational, not a problem in itself.
	if in.Locked.LastModified > 0 && opt.StaleDays > 0 {
		age := int(time.Since(time.Unix(in.Locked.LastModified, 0)).Hours() / 24)
		if age > opt.StaleDays {
			add("stale", SevInfo,
				fmt.Sprintf("pin not updated for %d days", age),
				"")
		}
	}

	return out, nil
}
