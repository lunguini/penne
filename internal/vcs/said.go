package vcs

import (
	"regexp"
	"strings"
)

// secret is a name and password in an address.
var secret = regexp.MustCompile(`://[^/@\s]*@`)

// HideSecrets takes the names and passwords out of the addresses in text.
func HideSecrets(text string) string { return secret.ReplaceAllString(text, "://") }

// Why is the line of what git said that says why it failed: a refused ref's,
// else the first it marks fatal: or error:, else its first. Secrets are out
// of it.
func Why(said string) string {
	var first, marked string
	for line := range strings.Lines(said) {
		line = strings.TrimSpace(line)
		switch {
		case line == "":
			continue
		case strings.Contains(line, "rejected]"):
			return HideSecrets(strings.Join(strings.Fields(line), " "))
		case marked == "" && (strings.HasPrefix(line, "fatal:") || strings.HasPrefix(line, "error:")):
			marked = line
		case first == "":
			first = line
		}
	}
	if marked != "" {
		first = marked
	}
	return HideSecrets(first)
}
