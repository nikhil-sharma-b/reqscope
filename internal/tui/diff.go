package tui

import "strings"

// diffLine is one line of a line diff: ' ' kept, '-' removed, '+' added.
type diffLine struct {
	op   byte
	text string
}

// diffLines is the shortest line diff from a to b, removals before
// additions where lines changed.
func diffLines(a, b string) []diffLine {
	x, y := strings.Split(strings.TrimRight(a, "\n"), "\n"), strings.Split(strings.TrimRight(b, "\n"), "\n")
	if a == "" {
		x = nil
	}
	if b == "" {
		y = nil
	}
	lcs := make([][]int, len(x)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(y)+1)
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if x[i] == y[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out []diffLine
	i, j := 0, 0
	for i < len(x) || j < len(y) {
		switch {
		case i < len(x) && j < len(y) && x[i] == y[j]:
			out = append(out, diffLine{' ', x[i]})
			i, j = i+1, j+1
		case i < len(x) && (j == len(y) || lcs[i+1][j] >= lcs[i][j+1]):
			out = append(out, diffLine{'-', x[i]})
			i++
		default:
			out = append(out, diffLine{'+', y[j]})
			j++
		}
	}
	return out
}

// diffCounts reads a diff as lines changed, added and removed: within each
// run of edits, a removal paired with an addition is one changed line.
func diffCounts(d []diffLine) (changed, added, removed int) {
	del, ins := 0, 0
	flush := func() {
		c := min(del, ins)
		changed, added, removed = changed+c, added+ins-c, removed+del-c
		del, ins = 0, 0
	}
	for _, l := range d {
		switch l.op {
		case '-':
			del++
		case '+':
			ins++
		default:
			flush()
		}
	}
	flush()
	return
}
