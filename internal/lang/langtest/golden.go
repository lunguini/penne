// Package langtest helps tests that hold what is said of every language to
// a golden file.
package langtest

import (
	"slices"
	"strings"
)

// AskedOnly is golden without what this build does not ask about: a release
// leaves some grammars out (scripts/grammars.sh), and with them languages
// and the file names they bring. A golden is questions ("# …"), each with
// its answers (a line or more) and under an answer, after a tab, whom it is
// said of; asked are the words this build says things of.
func AskedOnly(golden string, asked map[string]bool) string {
	var b, answer strings.Builder
	lines := strings.SplitAfter(golden, "\n")
	for i, line := range lines {
		about, isAbout := strings.CutPrefix(line, "\t")
		switch {
		case isAbout:
			kept := slices.DeleteFunc(strings.Fields(about), func(word string) bool { return word != "=" && !asked[word] })
			if len(kept) > 0 && !slices.Equal(kept, []string{"="}) {
				b.WriteString(answer.String() + "\t" + strings.Join(kept, " ") + "\n")
			}
			answer.Reset()
		case strings.HasPrefix(line, "# ") && i+1 < len(lines) && !strings.HasPrefix(lines[i+1], "\t"): // a question
			b.WriteString(answer.String() + line)
			answer.Reset()
		default:
			answer.WriteString(line)
		}
	}
	return b.String() + answer.String()
}
