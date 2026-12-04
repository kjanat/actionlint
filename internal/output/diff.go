package output

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

const unifiedDiffContext = 3

type diffOperation struct {
	kind byte
	line string
}

func WriteUnifiedDiff(w io.Writer, oldName, newName, before, after string) error {
	operations := diffLines(strings.SplitAfter(before, "\n"), strings.SplitAfter(after, "\n"))
	if !slices.ContainsFunc(operations, func(op diffOperation) bool { return op.kind != ' ' }) {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "--- %s\n+++ %s\n", oldName, newName)
	oldLine, newLine := 1, 1
	for start := 0; start < len(operations); {
		first := slices.IndexFunc(operations[start:], func(op diffOperation) bool { return op.kind != ' ' })
		if first < 0 {
			break
		}
		first += start
		hunkStart := max(first-unifiedDiffContext, start)
		end := first
		for unchanged := 0; end < len(operations) && unchanged <= 2*unifiedDiffContext; end++ {
			if operations[end].kind == ' ' {
				unchanged++
			} else {
				unchanged = 0
			}
		}
		for end > first && operations[end-1].kind == ' ' {
			end--
		}
		hunkEnd := min(end+unifiedDiffContext, len(operations))
		oldLine, newLine = oldLine+hunkStart-start, newLine+hunkStart-start
		oldCount, newCount := 0, 0
		for _, op := range operations[hunkStart:hunkEnd] {
			if op.kind != '+' {
				oldCount++
			}
			if op.kind != '-' {
				newCount++
			}
		}
		fmt.Fprintf(&b, "@@ -%s +%s @@\n", hunkRange(oldLine, oldCount), hunkRange(newLine, newCount))
		for _, op := range operations[hunkStart:hunkEnd] {
			b.WriteByte(op.kind)
			b.WriteString(op.line)
			if !strings.HasSuffix(op.line, "\n") {
				b.WriteString("\n\\ No newline at end of file\n")
			}
		}
		oldLine, newLine = oldLine+oldCount, newLine+newCount
		start = hunkEnd
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func hunkRange(line, count int) string {
	if count == 0 {
		return fmt.Sprintf("%d,0", line-1)
	}
	if count == 1 {
		return strconv.Itoa(line)
	}
	return fmt.Sprintf("%d,%d", line, count)
}

// diffLines follows Myers, "An O(ND) Difference Algorithm and Its
// Variations", Algorithmica 1 (1986).
func diffLines(a, b []string) []diffOperation {
	if a[len(a)-1] == "" {
		a = a[:len(a)-1]
	}
	if b[len(b)-1] == "" {
		b = b[:len(b)-1]
	}
	n, m := len(a), len(b)
	offset := n + m + 1
	v := make([]int, 2*offset+1)
	var trace [][]int
	for d := 0; d <= n+m; d++ {
		trace = append(trace, slices.Clone(v[offset-d:offset+d+1]))
		found := false
		for k := -d; k <= d; k += 2 {
			x := v[offset+k-1] + 1
			if k == -d || k != d && v[offset+k-1] < v[offset+k+1] {
				x = v[offset+k+1]
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x, y = x+1, y+1
			}
			v[offset+k] = x
			if x >= n && y >= m {
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	var reversed []diffOperation
	x, y := n, m
	for d := len(trace) - 1; d > 0; d-- {
		previous := trace[d]
		at := func(k int) int { return previous[k+d] }
		k := x - y
		previousK := k - 1
		if k == -d || k != d && at(k-1) < at(k+1) {
			previousK = k + 1
		}
		previousX := at(previousK)
		previousY := previousX - previousK
		for x > previousX && y > previousY {
			x, y = x-1, y-1
			reversed = append(reversed, diffOperation{' ', a[x]})
		}
		if x == previousX {
			y--
			reversed = append(reversed, diffOperation{'+', b[y]})
		} else {
			x--
			reversed = append(reversed, diffOperation{'-', a[x]})
		}
	}
	for x > 0 && y > 0 {
		x, y = x-1, y-1
		reversed = append(reversed, diffOperation{' ', a[x]})
	}
	slices.Reverse(reversed)
	return reversed
}
