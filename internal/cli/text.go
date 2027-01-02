package cli

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const maxDiffCells = 1_000_000

func visible(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == '\n' || r == '\t' || (unicode.IsPrint(r) && r != unicode.ReplacementChar) {
			b.WriteRune(r)
			continue
		}
		b.WriteString(strings.Trim(strconv.QuoteRuneToASCII(r), "'"))
	}
	return b.String()
}

func oneLine(s string) string {
	return visible(strings.Join(strings.Fields(s), " "))
}

func prefixLines(prefix, text string) string {
	var b strings.Builder
	for line := range strings.SplitSeq(text, "\n") {
		b.WriteString(prefix + visible(line) + "\n")
	}
	return b.String()
}

func diffLines(before, after string) string {
	a, b := strings.Split(before, "\n"), strings.Split(after, "\n")
	var out strings.Builder
	emit := func(prefix string, lines []string) {
		if len(lines) > 0 {
			out.WriteString(prefixLines(prefix, strings.Join(lines, "\n")))
		}
	}
	if len(a)*len(b) > maxDiffCells {
		emit("  - ", a)
		emit("  + ", b)
		return out.String()
	}

	common := make([][]int, len(a)+1)
	for i := range common {
		common[i] = make([]int, len(b)+1)
	}
	for i := range slices.Backward(a) {
		for j := range slices.Backward(b) {
			if a[i] == b[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			emit("    ", a[i:i+1])
			i, j = i+1, j+1
		case common[i+1][j] >= common[i][j+1]:
			emit("  - ", a[i:i+1])
			i++
		default:
			emit("  + ", b[j:j+1])
			j++
		}
	}
	emit("  - ", a[i:])
	emit("  + ", b[j:])
	return out.String()
}
