package extension

import (
	"image/color"
	"strings"
)

// tokenRule is one TextMate theme rule: the scope selectors it applies to
// (a comma list split) and its foreground.
type tokenRule struct {
	scopes []string
	fg     string
}

// scopeRoles are the syntax roles a scheme has and the TextMate scope
// that stands for each: a rule colors the role when one of its selectors
// is a prefix of that scope, the longest such selector winning (and of
// equal ones the later rule), as TextMate ranks them.
var scopeRoles = []struct{ role, scope string }{
	{"Keyword", "keyword.control"},
	{"Type", "entity.name.type"},
	{"Function", "entity.name.function"},
	{"String", "string.quoted.double"},
	{"Number", "constant.numeric"},
	{"Constant", "constant.language"},
	{"Comment", "comment.line"},
	{"Operator", "keyword.operator"},
	{"Tag", "entity.name.tag"},
	{"Attribute", "entity.other.attribute-name"},
}

// fallbackScopes are scopes tried for a role the first left uncolored
// (themes often color storage.type and support.function only).
var fallbackScopes = map[string][]string{
	"Keyword":  {"storage.type", "storage"},
	"Type":     {"support.type", "entity.name.class", "storage.type"},
	"Function": {"support.function", "meta.function-call"},
	"Constant": {"support.constant", "variable.other.constant", "constant"},
}

// tokenColors reads the roles' colors from rules into f.
func tokenColors(f found, rules []tokenRule) {
	for _, r := range scopeRoles {
		for _, scope := range append([]string{r.scope}, fallbackScopes[r.role]...) {
			if c, ok := matchScope(rules, scope); ok {
				f.set(r.role, c, true)
				break
			}
		}
	}
}

// matchScope is the foreground of the rule that best matches scope. Only
// plain selectors count: one of several parts ("source.go keyword")
// colors that context alone, and an exclusion ("a - b") is skipped.
func matchScope(rules []tokenRule, scope string) (color.NRGBA, bool) {
	best, at := -1, -1
	for i, r := range rules {
		if r.fg == "" {
			continue
		}
		for _, sel := range r.scopes {
			sel = strings.TrimSpace(sel)
			if sel == "" || strings.ContainsAny(sel, " \t|&()") { // parts and exclusions are spaced
				continue
			}
			if (scope == sel || strings.HasPrefix(scope, sel+".")) && len(sel) >= best {
				best, at = len(sel), i
			}
		}
	}
	if at < 0 {
		return color.NRGBA{}, false
	}
	return parseColor(rules[at].fg)
}
