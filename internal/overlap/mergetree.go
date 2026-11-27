package overlap

import (
	"fmt"
	"strconv"
	"strings"
)

// mergeTreeOutput is the parsed output of
// `git merge-tree --write-tree -z --name-only <a> <b>`.
//
// The -z format is documented in git-merge-tree(1):
//
//	<tree OID> NUL
//	<conflicted path> NUL ...           (only when there are conflicts)
//	NUL                                 (separator, only when messages follow)
//	<count> NUL <path> NUL ... <type> NUL <message> NUL ...
//
// Paths are raw bytes, never quoted, so spaces and non-ASCII names survive.
type mergeTreeOutput struct {
	Tree       string
	Conflicted []string
	Messages   []mergeMessage
}

type mergeMessage struct {
	// Type is git's stable conflict-type string, for example
	// "CONFLICT (contents)" or "Auto-merging".
	Type  string
	Paths []string
	Text  string
}

// parseMergeTree parses the output of a merge-tree run that exited with 0
// (clean) or 1 (conflicted).
func parseMergeTree(out []byte, conflicted bool) (mergeTreeOutput, error) {
	s := string(out)
	if !strings.HasSuffix(s, "\x00") {
		return mergeTreeOutput{}, fmt.Errorf("merge-tree output is not NUL-terminated (%d bytes)", len(out))
	}
	fields := strings.Split(strings.TrimSuffix(s, "\x00"), "\x00")
	res := mergeTreeOutput{Tree: fields[0]}
	if !isObjectID(res.Tree) {
		return mergeTreeOutput{}, fmt.Errorf("merge-tree output does not start with a tree ID: %q", truncate(res.Tree, 80))
	}
	if !conflicted {
		if len(fields) != 1 {
			return mergeTreeOutput{}, fmt.Errorf("clean merge-tree output has %d unexpected fields", len(fields)-1)
		}
		return res, nil
	}
	i := 1
	for ; i < len(fields) && fields[i] != ""; i++ {
		res.Conflicted = append(res.Conflicted, fields[i])
	}
	if i == len(fields) {
		return res, nil // no informational messages section
	}
	i++ // the empty field between conflicted paths and messages
	for i < len(fields) {
		n, err := strconv.Atoi(fields[i])
		if err != nil || n < 0 {
			return mergeTreeOutput{}, fmt.Errorf("merge-tree message has a bad path count %q", truncate(fields[i], 20))
		}
		if i+1+n+2 > len(fields) {
			return mergeTreeOutput{}, fmt.Errorf("merge-tree message with %d paths is truncated", n)
		}
		msg := mergeMessage{
			Paths: append([]string(nil), fields[i+1:i+1+n]...),
			Type:  fields[i+1+n],
			Text:  strings.TrimRight(fields[i+2+n], "\n"),
		}
		res.Messages = append(res.Messages, msg)
		i += n + 3
	}
	return res, nil
}

func isObjectID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
