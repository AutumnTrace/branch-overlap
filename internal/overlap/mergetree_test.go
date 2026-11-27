package overlap

import (
	"reflect"
	"strings"
	"testing"
)

const tree = "1f64108e748ab20e7a4a7e186f7802f78917384c"

func nul(fields ...string) []byte {
	return []byte(strings.Join(fields, "\x00") + "\x00")
}

func TestParseMergeTree(t *testing.T) {
	t.Parallel()
	// Captured from git 2.55 for a merge with a content conflict, a renamed
	// file with spaces in its name and a directory-rename conflict.
	captured := nul(tree,
		"README.md", "cfg/settings conf.txt", "pkg/c.txt", "",
		"1", "README.md", "Auto-merging", "Auto-merging README.md\n",
		"1", "README.md", "CONFLICT (contents)", "CONFLICT (content): Merge conflict in README.md\n",
		"1", "cfg/settings conf.txt", "CONFLICT (contents)", "CONFLICT (content): Merge conflict in cfg/settings conf.txt\n",
		"2", "pkg/c.txt", "lib/c.txt", "CONFLICT (directory rename suggested)", "CONFLICT (file location): lib/c.txt added in B ...\n",
	)
	cases := []struct {
		name       string
		out        []byte
		conflicted bool
		want       mergeTreeOutput
	}{
		{"clean", nul(tree), false, mergeTreeOutput{Tree: tree}},
		{"sha256 clean", nul(strings.Repeat("ab", 32)), false, mergeTreeOutput{Tree: strings.Repeat("ab", 32)}},
		{"conflicts without messages", nul(tree, "a b.txt", "ü.txt"), true,
			mergeTreeOutput{Tree: tree, Conflicted: []string{"a b.txt", "ü.txt"}}},
		{"captured", captured, true, mergeTreeOutput{
			Tree:       tree,
			Conflicted: []string{"README.md", "cfg/settings conf.txt", "pkg/c.txt"},
			Messages: []mergeMessage{
				{Type: "Auto-merging", Paths: []string{"README.md"}, Text: "Auto-merging README.md"},
				{Type: "CONFLICT (contents)", Paths: []string{"README.md"}, Text: "CONFLICT (content): Merge conflict in README.md"},
				{Type: "CONFLICT (contents)", Paths: []string{"cfg/settings conf.txt"}, Text: "CONFLICT (content): Merge conflict in cfg/settings conf.txt"},
				{Type: "CONFLICT (directory rename suggested)", Paths: []string{"pkg/c.txt", "lib/c.txt"}, Text: "CONFLICT (file location): lib/c.txt added in B ..."},
			},
		}},
	}
	for _, tc := range cases {
		got, err := parseMergeTree(tc.out, tc.conflicted)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n got %#v\nwant %#v", tc.name, got, tc.want)
		}
	}
}

func TestParseMergeTreeRejectsMalformedOutput(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		out        []byte
		conflicted bool
	}{
		{"empty", nil, false},
		{"newline instead of NUL", []byte(tree + "\n"), false},
		{"not an object ID", nul("fatal: bad revision"), false},
		{"short object ID", nul(tree[:12]), false},
		{"clean with extra fields", nul(tree, "README.md"), false},
		{"bad path count", nul(tree, "a", "", "x", "a", "CONFLICT (contents)", "msg"), true},
		{"negative path count", nul(tree, "a", "", "-1", "CONFLICT (contents)", "msg"), true},
		{"truncated message", nul(tree, "a", "", "2", "a", "CONFLICT (contents)"), true},
	}
	for _, tc := range cases {
		if got, err := parseMergeTree(tc.out, tc.conflicted); err == nil {
			t.Errorf("%s: want an error, got %#v", tc.name, got)
		}
	}
}

func TestIntersect(t *testing.T) {
	t.Parallel()
	got := intersect([]string{"a", "b b", "c", "e"}, []string{"b b", "d", "e", "f"})
	if !reflect.DeepEqual(got, []string{"b b", "e"}) {
		t.Errorf("intersect = %q", got)
	}
	if got := intersect(nil, []string{"a"}); got == nil || len(got) != 0 {
		t.Errorf("intersect with nil = %#v, want empty non-nil", got)
	}
}

func TestSortPairsPutsWhatToReviewFirst(t *testing.T) {
	t.Parallel()
	pairs := []Pair{
		{Left: "a", Right: "b", Merge: Clean},
		{Left: "a", Right: "c", Merge: Clean, OverlapPaths: []string{"x"}},
		{Left: "b", Right: "c", Merge: Conflict, ConflictPaths: []string{"x"}},
		{Left: "b", Right: "d", Merge: Conflict, ConflictPaths: []string{"x", "y"}},
		{Left: "c", Right: "d", Merge: Clean, OverlapPaths: []string{"x", "y"}},
		{Left: "a", Right: "d", Merge: Conflict, ConflictPaths: []string{"z"}},
	}
	sortPairs(pairs)
	var got []string
	for _, p := range pairs {
		got = append(got, p.Left+p.Right)
	}
	want := []string{"bd", "ad", "bc", "cd", "ac", "ab"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("order = %q, want %q", got, want)
	}
}
