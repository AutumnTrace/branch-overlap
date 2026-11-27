package report

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/AutumnTrace/branch-overlap/internal/overlap"
)

func sample(pairs ...overlap.Pair) *overlap.Report {
	return &overlap.Report{
		GitVersion: "2.55.0",
		Base:       overlap.Commit{Ref: "main", Commit: strings.Repeat("a", 40), Short: "aaaaaaa"},
		Branches: []overlap.Branch{
			{Commit: overlap.Commit{Ref: "x", Commit: strings.Repeat("b", 40), Short: "bbbbbbb"}, ChangedPaths: []string{"one"}},
			{Commit: overlap.Commit{Ref: "y", Commit: strings.Repeat("c", 40), Short: "ccccccc"}, ChangedPaths: []string{}},
		},
		Pairs: pairs,
	}
}

func table(t *testing.T, r *overlap.Report) string {
	t.Helper()
	var b bytes.Buffer
	if err := WriteTable(&b, r); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestTableNotes(t *testing.T) {
	t.Parallel()
	out := table(t, sample(overlap.Pair{
		Left: "x", Right: "y", Merge: overlap.Conflict,
		OverlapPaths:  []string{"settings conf.txt", "shared.txt"},
		ConflictPaths: []string{"config/settings conf.txt"},
		Conflicts:     []overlap.ConflictDetail{{Type: "CONFLICT (contents)", Paths: []string{"config/settings conf.txt"}}},
	}))
	for _, want := range []string{
		"branch  x     bbbbbbb  1 changed path\n",
		"branch  y     ccccccc  0 changed paths\n",
		"x + y  conflict  config/settings conf.txt  conflict (contents), path changed by one branch\n",
		"                 settings conf.txt         changed by both, no conflict in this file\n",
		"                 shared.txt                changed by both, no conflict in this file\n",
		"1 of 1 pair would conflict. Review x + y first.\n",
		"Compared committed tips only",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("table lacks %q:\n%s", want, out)
		}
	}
}

func TestTableVerdicts(t *testing.T) {
	t.Parallel()
	shared := table(t, sample(overlap.Pair{Left: "x", Right: "y", Merge: overlap.Clean, OverlapPaths: []string{"one"}}))
	if !strings.Contains(shared, "No pair would conflict. Pairs that change the same paths: 1 of 1. Review x + y first.") {
		t.Errorf("shared verdict:\n%s", shared)
	}
	disjoint := table(t, sample(overlap.Pair{Left: "x", Right: "y", Merge: overlap.Clean}))
	if !strings.Contains(disjoint, "x + y  clean  -     no shared paths") ||
		!strings.Contains(disjoint, "No pair would conflict, and no two branches change the same path.") {
		t.Errorf("disjoint verdict:\n%s", disjoint)
	}
	pathless := table(t, sample(overlap.Pair{Left: "x", Right: "y", Merge: overlap.Conflict}))
	if !strings.Contains(pathless, "conflict without a path, see --json") {
		t.Errorf("pathless conflict:\n%s", pathless)
	}
}

func TestJSONIsVersionedAndComplete(t *testing.T) {
	t.Parallel()
	r := sample(overlap.Pair{Left: "x", Right: "y", Merge: overlap.Clean, OverlapPaths: []string{}, ConflictPaths: []string{}, Conflicts: []overlap.ConflictDetail{}})
	var b bytes.Buffer
	if err := WriteJSON(&b, r, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"schema_version", "tool", "git_version", "scope", "base", "branches", "pairs", "summary"} {
		if _, ok := m[key]; !ok {
			t.Errorf("JSON lacks %q", key)
		}
	}
	if m["schema_version"] != float64(1) {
		t.Errorf("schema_version = %v", m["schema_version"])
	}
	pair := m["pairs"].([]any)[0].(map[string]any)
	for _, key := range []string{"overlap_paths", "conflict_paths", "conflicts"} {
		if v, ok := pair[key].([]any); !ok || v == nil {
			t.Errorf("pair %q should be an empty array, got %#v", key, pair[key])
		}
	}
	if !strings.HasSuffix(b.String(), "}\n") {
		t.Errorf("JSON should end with a newline")
	}
}
