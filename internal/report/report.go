// Package report renders an overlap.Report as a terminal table or as
// versioned JSON.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/AutumnTrace/branch-overlap/internal/overlap"
)

// SchemaVersion is bumped whenever a JSON field is renamed, removed or
// changes meaning. Adding a field does not bump it.
const SchemaVersion = 1

// Document is the JSON form of a report.
type Document struct {
	SchemaVersion int              `json:"schema_version"`
	Tool          Tool             `json:"tool"`
	GitVersion    string           `json:"git_version"`
	Scope         string           `json:"scope"`
	Base          overlap.Commit   `json:"base"`
	Branches      []overlap.Branch `json:"branches"`
	Pairs         []overlap.Pair   `json:"pairs"`
	Summary       Summary          `json:"summary"`
}

// Tool identifies the program that wrote the document.
type Tool struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Summary counts pairs by outcome. The three counts add up to Pairs.
type Summary struct {
	Pairs       int `json:"pairs"`
	Conflicting int `json:"conflicting"`
	SharedClean int `json:"shared_clean"`
	Disjoint    int `json:"disjoint"`
}

// Summarize counts the pairs of r by outcome.
func Summarize(r *overlap.Report) Summary {
	s := Summary{Pairs: len(r.Pairs)}
	for _, p := range r.Pairs {
		switch {
		case p.Merge == overlap.Conflict:
			s.Conflicting++
		case len(p.OverlapPaths) > 0:
			s.SharedClean++
		default:
			s.Disjoint++
		}
	}
	return s
}

// WriteJSON writes r as an indented JSON document.
func WriteJSON(w io.Writer, r *overlap.Report, toolVersion string) error {
	doc := Document{
		SchemaVersion: SchemaVersion,
		Tool:          Tool{Name: "branch-overlap", Version: toolVersion},
		GitVersion:    r.GitVersion,
		Scope:         overlap.Scope,
		Base:          r.Base,
		Branches:      r.Branches,
		Pairs:         r.Pairs,
		Summary:       Summarize(r),
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}

// WriteTable writes r for a terminal: the resolved tips, then one block per
// pair in review order, then a one-line verdict.
func WriteTable(w io.Writer, r *overlap.Report) error {
	var b strings.Builder

	tips := [][]string{{"base", r.Base.Ref, r.Base.Short, ""}}
	for _, br := range r.Branches {
		tips = append(tips, []string{"branch", br.Ref, br.Short, plural(len(br.ChangedPaths), "changed path")})
	}
	columns(&b, tips)
	b.WriteString("\n")

	rows := [][]string{{"PAIR", "MERGE", "PATH", "NOTE"}}
	for _, p := range r.Pairs {
		name := p.Left + " + " + p.Right
		lines := pathLines(p)
		if len(lines) == 0 {
			note := "no shared paths"
			if p.Merge == overlap.Conflict {
				note = "conflict without a path, see --json"
			}
			rows = append(rows, []string{name, p.Merge, "-", note})
			continue
		}
		for i, l := range lines {
			if i == 0 {
				rows = append(rows, []string{name, p.Merge, l[0], l[1]})
			} else {
				rows = append(rows, []string{"", "", l[0], l[1]})
			}
		}
	}
	columns(&b, rows)
	b.WriteString("\n")

	s := Summarize(r)
	switch {
	case len(r.Pairs) > 0 && s.Conflicting > 0:
		fmt.Fprintf(&b, "%d of %s would conflict. Review %s + %s first.\n",
			s.Conflicting, plural(s.Pairs, "pair"), r.Pairs[0].Left, r.Pairs[0].Right)
	case len(r.Pairs) > 0 && s.SharedClean > 0:
		fmt.Fprintf(&b, "No pair would conflict. Pairs that change the same paths: %d of %d. Review %s + %s first.\n",
			s.SharedClean, s.Pairs, r.Pairs[0].Left, r.Pairs[0].Right)
	default:
		b.WriteString("No pair would conflict, and no two branches change the same path.\n")
	}
	b.WriteString("Compared committed tips only; uncommitted changes in worktrees are not included.\n")

	_, err := io.WriteString(w, b.String())
	return err
}

// pathLines lists a pair's conflicted paths, then the other paths both
// branches changed, each with a note.
func pathLines(p overlap.Pair) [][2]string {
	var out [][2]string
	for _, path := range p.ConflictPaths {
		var kinds []string
		for _, c := range p.Conflicts {
			if slices.Contains(c.Paths, path) {
				kind := strings.TrimSuffix(strings.TrimPrefix(c.Type, "CONFLICT ("), ")")
				if !slices.Contains(kinds, kind) {
					kinds = append(kinds, kind)
				}
			}
		}
		note := "conflict"
		if len(kinds) > 0 {
			note += " (" + strings.Join(kinds, ", ") + ")"
		}
		if !slices.Contains(p.OverlapPaths, path) {
			note += ", path changed by one branch"
		}
		out = append(out, [2]string{path, note})
	}
	for _, path := range p.OverlapPaths {
		if slices.Contains(p.ConflictPaths, path) {
			continue
		}
		note := "changed by both, merges cleanly"
		if p.Merge == overlap.Conflict {
			note = "changed by both, no conflict in this file"
		}
		out = append(out, [2]string{path, note})
	}
	return out
}

// columns writes rows padded to aligned columns, trimming trailing spaces.
func columns(b *strings.Builder, rows [][]string) {
	var widths []int
	for _, row := range rows {
		for i, cell := range row {
			if i >= len(widths) {
				widths = append(widths, 0)
			}
			widths[i] = max(widths[i], utf8.RuneCountInString(cell))
		}
	}
	for _, row := range rows {
		var line strings.Builder
		for i, cell := range row {
			line.WriteString(cell)
			if i < len(row)-1 {
				line.WriteString(strings.Repeat(" ", widths[i]-utf8.RuneCountInString(cell)+2))
			}
		}
		b.WriteString(strings.TrimRight(line.String(), " "))
		b.WriteString("\n")
	}
}

func plural(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
