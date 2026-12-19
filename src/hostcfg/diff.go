package hostcfg

import (
	"bytes"
	"fmt"
	"strings"
)

type diffOp struct {
	kind byte // ' ', '-' or '+'
	text string
}

type hunk struct {
	oldStart, oldCount int
	newStart, newCount int
	ops                []diffOp
}

func (h hunk) header() string {
	return fmt.Sprintf("@@ -%d,%d +%d,%d @@\n", h.oldStart, h.oldCount, h.newStart, h.newCount)
}

// UnifiedDiff renders a unified diff between two files. It returns an empty
// string when the contents are equal.
func UnifiedDiff(oldLabel, newLabel string, oldData, newData []byte) string {
	if bytes.Equal(oldData, newData) {
		return ""
	}
	ops := diffLines(splitDiffLines(oldData), splitDiffLines(newData))
	hunks := groupHunks(ops, 3)
	if len(hunks) == 0 {
		return ""
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "--- %s\n+++ %s\n", oldLabel, newLabel)
	for _, h := range hunks {
		sb.WriteString(h.header())
		for _, op := range h.ops {
			sb.WriteByte(op.kind)
			sb.WriteString(op.text)
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

func splitDiffLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func diffLines(a, b []string) []diffOp {
	n, m := len(a), len(b)
	if n*m > 4_000_000 {
		// Too large for the quadratic table; show a wholesale replacement.
		ops := make([]diffOp, 0, n+m)
		for _, s := range a {
			ops = append(ops, diffOp{kind: '-', text: s})
		}
		for _, s := range b {
			ops = append(ops, diffOp{kind: '+', text: s})
		}
		return ops
	}
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case a[i] == b[j]:
				dp[i][j] = dp[i+1][j+1] + 1
			case dp[i+1][j] >= dp[i][j+1]:
				dp[i][j] = dp[i+1][j]
			default:
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	ops := make([]diffOp, 0, n+m)
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && a[i] == b[j]:
			ops = append(ops, diffOp{kind: ' ', text: a[i]})
			i++
			j++
		case j < m && (i == n || dp[i][j+1] > dp[i+1][j]):
			ops = append(ops, diffOp{kind: '+', text: b[j]})
			j++
		default:
			ops = append(ops, diffOp{kind: '-', text: a[i]})
			i++
		}
	}
	return ops
}

func groupHunks(ops []diffOp, context int) []hunk {
	var changes []int
	for i, op := range ops {
		if op.kind != ' ' {
			changes = append(changes, i)
		}
	}
	if len(changes) == 0 {
		return nil
	}
	type span struct{ start, end int }
	var spans []span
	start := changes[0] - context
	if start < 0 {
		start = 0
	}
	last := changes[0]
	closeSpan := func() {
		end := last + context + 1
		if end > len(ops) {
			end = len(ops)
		}
		spans = append(spans, span{start: start, end: end})
	}
	for _, c := range changes[1:] {
		if c-last <= 2*context {
			last = c
			continue
		}
		closeSpan()
		start = c - context
		if start < 0 {
			start = 0
		}
		last = c
	}
	closeSpan()

	hunks := make([]hunk, 0, len(spans))
	for _, sp := range spans {
		oldLine, newLine := 1, 1
		for _, op := range ops[:sp.start] {
			if op.kind != '+' {
				oldLine++
			}
			if op.kind != '-' {
				newLine++
			}
		}
		h := hunk{oldStart: oldLine, newStart: newLine, ops: ops[sp.start:sp.end]}
		for _, op := range h.ops {
			if op.kind != '+' {
				h.oldCount++
			}
			if op.kind != '-' {
				h.newCount++
			}
		}
		if h.oldCount == 0 {
			h.oldStart--
		}
		if h.newCount == 0 {
			h.newStart--
		}
		hunks = append(hunks, h)
	}
	return hunks
}
