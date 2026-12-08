// Package udiff produces unified diffs in the format git and patch accept.
package udiff

import (
	"bytes"
	"fmt"
	"strings"
)

// File describes one side of a diff. A side that does not exist (file added
// or deleted) has Exists false.
type File struct {
	Path   string
	Data   []byte
	Exists bool
}

// Unified returns a git-style diff of a file (header plus hunks with
// `context` lines of context), or "" if the sides are identical. Paths are
// printed with "a/" and "b/" prefixes, so the output can be fed to
// `git apply`.
func Unified(a, b File, context int) string {
	if a.Exists == b.Exists && bytes.Equal(a.Data, b.Data) {
		return ""
	}
	var w strings.Builder
	fmt.Fprintf(&w, "diff --git a/%s b/%s\n", a.Path, b.Path)
	oldName, newName := "a/"+a.Path, "b/"+b.Path
	switch {
	case !a.Exists:
		w.WriteString("new file mode 100644\n")
		oldName = "/dev/null"
	case !b.Exists:
		w.WriteString("deleted file mode 100644\n")
		newName = "/dev/null"
	}
	if isBinary(a.Data) || isBinary(b.Data) {
		fmt.Fprintf(&w, "Binary files %s and %s differ\n", oldName, newName)
		return w.String()
	}
	if len(a.Data) == 0 && len(b.Data) == 0 {
		return w.String() // empty file added or deleted
	}
	fmt.Fprintf(&w, "--- %s\n+++ %s\n", oldName, newName)
	writeHunks(&w, splitLines(a.Data), splitLines(b.Data), context)
	return w.String()
}

func isBinary(b []byte) bool {
	n := len(b)
	if n > 8000 {
		n = 8000
	}
	return bytes.IndexByte(b[:n], 0) >= 0
}

// splitLines splits data into lines that keep their "\n", so a final line
// without a newline differs from the same text with one.
func splitLines(data []byte) []string {
	var lines []string
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			lines = append(lines, string(data))
			break
		}
		lines = append(lines, string(data[:i+1]))
		data = data[i+1:]
	}
	return lines
}

type op struct {
	kind byte // ' ', '-', '+'
	a, b int  // position in a and b before this op
	line string
}

// diffOps returns an edit script turning a into b, deletions before
// insertions within each changed block.
func diffOps(a, b []string) []op {
	// Common prefix and suffix need no search.
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	ma, mb := a[pre:len(a)-suf], b[pre:len(b)-suf]

	var ops []op
	for i := 0; i < pre; i++ {
		ops = append(ops, op{' ', i, i, a[i]})
	}
	ops = append(ops, middle(ma, mb, pre, pre)...)
	for k := 0; k < suf; k++ {
		i, j := len(a)-suf+k, len(b)-suf+k
		ops = append(ops, op{' ', i, j, a[i]})
	}
	return ops
}

// maxCells bounds the LCS table; beyond it the block is shown as a full
// replacement, which is still a correct diff.
const maxCells = 16 << 20

func middle(a, b []string, offA, offB int) []op {
	n, m := len(a), len(b)
	var ops []op
	if n == 0 || m == 0 || (n+1)*(m+1) > maxCells {
		for i := range a {
			ops = append(ops, op{'-', offA + i, offB, a[i]})
		}
		for j := range b {
			ops = append(ops, op{'+', offA + n, offB + j, b[j]})
		}
		return ops
	}
	// lcs[i][j] = length of the LCS of a[i:] and b[j:].
	w := m + 1
	lcs := make([]int32, (n+1)*w)
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i*w+j] = lcs[(i+1)*w+j+1] + 1
			} else if x, y := lcs[(i+1)*w+j], lcs[i*w+j+1]; x >= y {
				lcs[i*w+j] = x
			} else {
				lcs[i*w+j] = y
			}
		}
	}
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && a[i] == b[j]:
			ops = append(ops, op{' ', offA + i, offB + j, a[i]})
			i++
			j++
		case j == m || (i < n && lcs[(i+1)*w+j] >= lcs[i*w+j+1]):
			ops = append(ops, op{'-', offA + i, offB + j, a[i]})
			i++
		default:
			ops = append(ops, op{'+', offA + i, offB + j, b[j]})
			j++
		}
	}
	return ops
}

func writeHunks(w *strings.Builder, a, b []string, context int) {
	ops := diffOps(a, b)
	var changes []int
	for k, o := range ops {
		if o.kind != ' ' {
			changes = append(changes, k)
		}
	}
	for c := 0; c < len(changes); {
		start := max(changes[c]-context, 0)
		last := changes[c]
		for c+1 < len(changes) && changes[c+1]-last <= 2*context+1 {
			c++
			last = changes[c]
		}
		end := min(last+context, len(ops)-1)
		writeHunk(w, ops[start:end+1])
		c++
	}
}

func writeHunk(w *strings.Builder, ops []op) {
	aCount, bCount := 0, 0
	for _, o := range ops {
		if o.kind != '+' {
			aCount++
		}
		if o.kind != '-' {
			bCount++
		}
	}
	fmt.Fprintf(w, "@@ -%s +%s @@\n", rangeOf(ops[0].a, aCount), rangeOf(ops[0].b, bCount))
	for _, o := range ops {
		w.WriteByte(o.kind)
		if strings.HasSuffix(o.line, "\n") {
			w.WriteString(o.line)
		} else {
			w.WriteString(o.line)
			w.WriteString("\n\\ No newline at end of file\n")
		}
	}
}

// rangeOf formats a hunk range: start is the 0-based index of the first line.
func rangeOf(start, count int) string {
	switch count {
	case 0:
		return fmt.Sprintf("%d,0", start) // the line *before* the hunk
	case 1:
		return fmt.Sprintf("%d", start+1)
	}
	return fmt.Sprintf("%d,%d", start+1, count)
}
