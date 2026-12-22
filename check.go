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
	Partial    []string  `json:"partial,omitempty"`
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

// Check runs the rules over a list of inputs, dispatching each to the provider
// for its forge.
//
// There are deliberately few rules. A tool that emits two dozen warnings on a
// healthy config gets switched off within a week, and then it protects nobody.
func Check(inputs []Input, provs Providers, opt Options) (*Result, error) {
	res := &Result{}
	partialSeen := map[string]bool{}

	for _, in := range inputs {
		if opt.Allow[in.Name] {
			continue
		}

		prov, ok := provs.For(in.Locked.Type)
		if !ok || !in.Addressable() {
			res.Skipped = append(res.Skipped,
				fmt.Sprintf("%s (type %q is not supported)", in.Name, in.Locked.Type))
			res.Incomplete = true
			continue
		}

		fs, err := checkOne(in, prov, opt)
		if err != nil {
			return res, fmt.Errorf("input %s (%s): %w", in.Name, in.Slug(), err)
		}
		res.Findings = append(res.Findings, fs...)
		res.Checked++

		// Record reduced coverage once per forge rather than per input, so the
		// note reads as a capability statement instead of noise.
		if lim := prov.Limits(); lim != "" && !partialSeen[prov.Kind()] {
			partialSeen[prov.Kind()] = true
			res.Partial = append(res.Partial, fmt.Sprintf("%s: %s", prov.Kind(), lim))
			res.Incomplete = true
		}
	}

	return res, nil
}

func checkOne(in Input, prov Provider, opt Options) ([]Finding, error) {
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

	repo, err := prov.Repo(in.Locked)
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
	// The forge redirected us to a new name, which means the old address is
	// currently unclaimed and a stranger could take it. Skipped when the forge
	// does not report a canonical name.
	if repo.FullName != "" {
		want := strings.ToLower(in.Locked.Owner + "/" + in.Locked.Repo)
		if got := strings.ToLower(repo.FullName); want != got {
			add("moved", SevWarn,
				fmt.Sprintf("renamed: %s -> %s", want, repo.FullName),
				"the old address is unclaimed right now; repin to the new name before someone else takes it")
		}
	}

	// Rules 3 and 3b need an account to ask about. Plain git remotes have no
	// such concept, so they are skipped rather than guessed at.
	// Rule 3, the important one. The owner's account is younger than the
	// commit we pin. That is physically impossible: nobody could have pushed
	// a commit from an account that did not exist yet. The name changed hands,
	// which is exactly what repojacking looks like.
	if in.Locked.LastModified > 0 && in.Locked.Owner != "" {
		owner, err := prov.Owner(in.Locked.Owner)
		if err != nil {
			return nil, err
		}
		pinned := time.Unix(in.Locked.LastModified, 0).UTC()

		switch {
		case owner.NotFound:
			add("owner_gone", SevCritical,
				fmt.Sprintf("account %s does not exist, yet the repository responds", in.Locked.Owner),
				"check by hand who controls this address now")

		case owner.Known && owner.CreatedAt.After(pinned):
			add("owner_reborn", SevCritical,
				fmt.Sprintf("account %s was created %s, but the pin references a commit from %s",
					in.Locked.Owner,
					owner.CreatedAt.Format("2006-01-02"),
					pinned.Format("2006-01-02")),
				"this name changed hands: do not update this input until you have verified it manually")
		}
	}

	// Rule 4: archived. Not dangerous, but no more fixes or security updates
	// will ever come from here.
	if repo.KnowsArchived && repo.Archived {
		add("archived", SevWarn,
			"repository archived by its author",
			"no further updates will land; look for a fork or a replacement")
	}

	// Rule 5: the pin is old. Informational, and the only rule that needs no
	// network at all.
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
