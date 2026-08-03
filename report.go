package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

const (
	colReset  = "\033[0m"
	colRed    = "\033[31m"
	colYellow = "\033[33m"
	colDim    = "\033[2m"
	colBold   = "\033[1m"
)

type printer struct {
	w     io.Writer
	color bool
}

func newPrinter(w io.Writer) *printer {
	// Colour only for a live terminal. When redirected to a file or read by
	// CI, escape sequences are just noise.
	color := os.Getenv("NO_COLOR") == "" && isTerminal(os.Stderr)
	return &printer{w: w, color: color}
}

func (p *printer) c(code, s string) string {
	if !p.color {
		return s
	}
	return code + s + colReset
}

// Text prints the human-readable report.
//
// Guiding principle: when everything is clean, print nothing at all. A tool
// that reports success on every run gets skimmed past within a week and
// switched off in two.
func (p *printer) Text(res *Result, verbose bool) {
	if len(res.Findings) == 0 {
		if verbose {
			fmt.Fprintf(p.w, "%s %d inputs checked, no issues\n",
				p.c(colDim, "flakeguard:"), res.Checked)
		}
		p.skipped(res, verbose)
		return
	}

	var crit, warn, info []Finding
	for _, f := range res.Findings {
		switch f.Severity {
		case SevCritical:
			crit = append(crit, f)
		case SevWarn:
			warn = append(warn, f)
		default:
			info = append(info, f)
		}
	}

	if len(crit) > 0 {
		fmt.Fprintf(p.w, "\n%s\n\n", p.c(colBold+colRed, "BLOCKED"))
		for _, f := range crit {
			p.one("x", colRed, f)
		}
	}
	for _, f := range warn {
		p.one("!", colYellow, f)
	}

	// Without -v, informational findings collapse into a single line. Five
	// identical "pin not updated for N days" lines add nothing but drown out
	// whatever important was printed above.
	switch {
	case len(info) == 0:
	case verbose:
		for _, f := range info {
			p.one("-", colDim, f)
		}
	default:
		names := make([]string, 0, len(info))
		for _, f := range info {
			names = append(names, f.Input)
		}
		fmt.Fprintf(p.w, "%s\n", p.c(colDim,
			fmt.Sprintf("- %d more, informational: %s (use -v for detail)",
				len(info), strings.Join(names, ", "))))
	}

	p.skipped(res, verbose)
}

func (p *printer) one(mark, color string, f Finding) {
	fmt.Fprintf(p.w, "%s %s  %s\n",
		p.c(color, mark),
		p.c(colBold, f.Input),
		p.c(colDim, f.Slug))
	fmt.Fprintf(p.w, "   %s\n", f.Message)
	if f.Advice != "" {
		for _, line := range wrap(f.Advice, 68) {
			fmt.Fprintf(p.w, "   %s\n", p.c(colDim, line))
		}
	}
	fmt.Fprintln(p.w)
}

// skipped reports what was not covered.
//
// This is printed even on a clean run, because a silent pass over an input we
// could not check reads exactly like a pass over one we checked and cleared.
// Those are different claims and the output should not conflate them.
func (p *printer) skipped(res *Result, verbose bool) {
	if len(res.Skipped) == 0 && len(res.Partial) == 0 {
		return
	}

	if !verbose {
		var parts []string
		if n := len(res.Skipped); n > 0 {
			parts = append(parts, fmt.Sprintf("%d inputs not checked", n))
		}
		if n := len(res.Partial); n > 0 {
			parts = append(parts, fmt.Sprintf("%d forges partly checked", n))
		}
		fmt.Fprintf(p.w, "%s\n",
			p.c(colDim, strings.Join(parts, ", ")+" (use -v)"))
		return
	}

	if len(res.Skipped) > 0 {
		fmt.Fprintf(p.w, "%s\n", p.c(colDim, "not checked:"))
		for _, s := range res.Skipped {
			fmt.Fprintf(p.w, "%s\n", p.c(colDim, "  "+s))
		}
	}
	if len(res.Partial) > 0 {
		fmt.Fprintf(p.w, "%s\n", p.c(colDim, "reduced coverage:"))
		for _, s := range res.Partial {
			fmt.Fprintf(p.w, "%s\n", p.c(colDim, "  "+s))
		}
	}
}

func (p *printer) JSON(res *Result) error {
	enc := json.NewEncoder(p.w)
	enc.SetIndent("", "  ")
	return enc.Encode(res)
}

// wrap breaks text on word boundaries.
//
// Width is counted in runes, not bytes: len() lies by a factor of two for
// any non-ASCII text, since those characters take multiple bytes in UTF-8.
func wrap(s string, width int) []string {
	words := strings.Fields(s)
	if len(words) == 0 {
		return nil
	}
	var lines []string
	line := words[0]
	lineLen := utf8.RuneCountInString(line)

	for _, w := range words[1:] {
		wl := utf8.RuneCountInString(w)
		if lineLen+1+wl > width {
			lines = append(lines, line)
			line, lineLen = w, wl
			continue
		}
		line += " " + w
		lineLen += 1 + wl
	}
	return append(lines, line)
}
