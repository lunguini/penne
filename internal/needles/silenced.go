package needles

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// directive is one way a checker is turned off for a line.
type directive struct {
	name      string // for the message
	langs     []string
	re        *regexp.Regexp
	inComment bool   // it is a comment, not code
	prefix    string // the comment must start with this, after its marks
}

var scriptLangs = []string{"javascript", "typescript", "tsx"}

var directives = []directive{
	{name: "nolint", langs: []string{"go"}, re: regexp.MustCompile(`(?i)\bnolint\b`), inComment: true, prefix: "nolint"},
	{name: "lint:ignore", langs: []string{"go"}, re: regexp.MustCompile(`\blint:\s*ignore\b`), inComment: true, prefix: "lint:"},
	{name: "NOLINT", langs: []string{"c", "cpp"}, re: regexp.MustCompile(`\bNOLINT\b`), inComment: true, prefix: "NOLINT"},
	{name: "eslint-disable", langs: scriptLangs, re: regexp.MustCompile(`(?i)\beslint-disable\b`), inComment: true},
	{name: "biome-ignore", langs: scriptLangs, re: regexp.MustCompile(`(?i)\bbiome-ignore\b`), inComment: true},
	{name: "coverage ignore", langs: scriptLangs, re: regexp.MustCompile(`(?i)\b(?:istanbul|v8|c8)\s+ignore\b`), inComment: true},
	// @ts-expect-error is left out: the compiler checks it (an unused one is
	// an error), and in a test it is often the point.
	{name: "@ts-ignore", langs: scriptLangs, re: regexp.MustCompile(`@ts-ignore\b`), inComment: true, prefix: "@ts-ignore"},
	{name: "@ts-nocheck", langs: scriptLangs, re: regexp.MustCompile(`@ts-nocheck\b`), inComment: true, prefix: "@ts-nocheck"},
	{name: "noqa", langs: []string{"python"}, re: regexp.MustCompile(`(?i)#\s*noqa\b|\bflake8:\s*noqa\b`), inComment: true},
	{name: "type: ignore", langs: []string{"python"}, re: regexp.MustCompile(`(?i)#\s*type:\s*ignore\b`), inComment: true},
	{name: "pylint disable", langs: []string{"python"}, re: regexp.MustCompile(`(?i)\bpylint:\s*disable\b|\bmypy:\s*ignore-errors\b|\bruff:\s*noqa\b`), inComment: true},
	{name: "nosec", langs: []string{"python"}, re: regexp.MustCompile(`(?i)#\s*nosec\b|\bbandit:\s*skip\b`), inComment: true},
	{name: "allow", langs: []string{"rust"}, re: regexp.MustCompile(`#!?\[\s*(?:cfg_attr\s*\([^]]*,\s*)?!?allow\b`)},
	{name: "SuppressWarnings", langs: []string{"java", "kotlin"}, re: regexp.MustCompile(`@SuppressWarnings\b`)},
	{name: "pragma warning disable", langs: []string{"c_sharp"}, re: regexp.MustCompile(`#pragma\s+warning\s+disable\b`)},
	{name: "shellcheck disable", langs: []string{"bash", "sh", "shell"}, re: regexp.MustCompile(`(?i)\bshellcheck\s+disable\b`), inComment: true},
}

func directivesFor(lang string) []directive {
	var out []directive
	for _, d := range directives {
		if d.langs == nil {
			out = append(out, d)
			continue
		}
		for _, l := range d.langs {
			if l == lang {
				out = append(out, d)
				break
			}
		}
	}
	return out
}

var commentMarks = regexp.MustCompile(`^(?://+|/?\*+|;+|--+|#+)+\s*`)

// directiveOn reports whether the line holds the directive: a comment one
// inside a comment that, with a prefix, starts with it.
func (a *analysis) directiveOn(s *side, line int, d directive) bool {
	raw := s.lineText(line)
	if !d.inComment {
		return d.re.MatchString(s.codeLine(line))
	}
	for _, loc := range d.re.FindAllStringIndex(raw, -1) {
		offset, _ := s.lineOffset(line)
		if !s.commentHolds(offset+loc[0], offset+loc[1]) {
			continue
		}
		if d.prefix == "" {
			return true
		}
		text := strings.TrimSpace(commentMarks.ReplaceAllString(s.commentAt(offset+loc[0]), ""))
		if strings.HasPrefix(strings.ToLower(text), strings.ToLower(d.prefix)) {
			return true
		}
	}
	return false
}

// suppression is one directive the change added: its line and its kind.
type suppression struct {
	line int
	d    directive
}

// silenced flags a suppression directive the change added, with one finding
// for a file however many it gained, and a strictness setting it relaxed.
func (a *analysis) silenced() []Finding {
	if a.isTest || a.isExample {
		return nil // a linter turned off in a test or an example is theirs
	}
	var found []Finding
	var added []suppression
	for _, d := range directivesFor(a.lang) {
		n := a.countDirective(&a.new, d) - a.countDirective(&a.old, d)
		if n <= 0 {
			continue
		}
		for _, i := range changedIndexes(a.d.new) {
			if n == 0 {
				break
			}
			if !a.directiveOn(&a.new, i+1, d) {
				continue
			}
			n--
			added = append(added, suppression{i + 1, d})
		}
	}
	if len(added) > 0 {
		sort.Slice(added, func(i, j int) bool { return added[i].line < added[j].line })
		found = append(found, a.silencedFinding(added))
	}
	return append(found, a.relaxedConfig()...)
}

// silencedFinding is the one finding for a file's added directives: how many
// of each, and whether every one gives its reason.
func (a *analysis) silencedFinding(added []suppression) Finding {
	counts := map[string]int{}
	var order, where []string
	reasons := 0
	var reason string
	for _, s := range added {
		if counts[s.d.name] == 0 {
			order = append(order, s.d.name)
		}
		counts[s.d.name]++
		where = append(where, strconv.Itoa(s.line))
		if r := a.directiveReason(&a.new, s.line, s.d); r != "" {
			reasons++
			if reason == "" {
				reason = r
			}
		}
	}
	var parts []string
	for _, name := range order {
		if counts[name] > 1 {
			parts = append(parts, strconv.Itoa(counts[name])+" "+name)
		} else {
			parts = append(parts, name)
		}
	}
	joined := strings.Join(parts, ", ")
	first := added[0].line
	evidence := "New on line " + strconv.Itoa(first) + ": " + truncate(strings.TrimSpace(a.new.lineText(first)), 100) + "."
	f := a.finding(CheckerSilenced, first, first, "", evidence)
	if len(added) > 1 {
		for _, s := range added {
			f.Places = append(f.Places, Place{f.Path, s.line})
		}
	}
	if len(added) == 1 {
		f.Message = "The checker was silenced: " + joined + "."
	} else {
		f.Message = strconv.Itoa(len(added)) + " directives silence the checker: " + joined + "."
		f.Evidence += " On lines " + strings.Join(where, ", ") + "."
	}
	if reasons == len(added) {
		f.Explained = true
		f.Evidence += " Every one gives its reason; the first: " + truncate(reason, 80) + "."
	} else if reasons > 0 {
		f.Evidence += " " + strconv.Itoa(len(added)-reasons) + " give no reason."
	}
	return f
}

// directiveReason gives the reason written after the directive on its line:
// what follows eslint's "--", a second comment mark, or a Rust attribute's.
// It is "" when the line gives none.
func (a *analysis) directiveReason(s *side, line int, d directive) string {
	raw := s.lineText(line)
	offset, _ := s.lineOffset(line)
	var after string
	for _, loc := range d.re.FindAllStringIndex(raw, -1) {
		if d.inComment && !s.commentHolds(offset+loc[0], offset+loc[1]) {
			continue
		}
		after = raw[loc[1]:]
		break
	}
	if after == "" {
		return ""
	}
	cut := -1
	for _, sep := range []string{" -- ", "//", " # ", " /* "} {
		if i := strings.Index(after, sep); i >= 0 && (cut < 0 || i < cut) {
			cut = i
		}
	}
	if cut < 0 {
		return a.reasonAbove(s, line, raw)
	}
	reason := strings.TrimSpace(strings.TrimLeft(after[cut:], "-–—#/* \t"))
	reason = strings.TrimSuffix(strings.TrimSpace(reason), "*/")
	if len(strings.Fields(reason)) < 2 {
		return ""
	}
	return reason
}

// reasonAbove gives the comment on the lines over an annotation that stands
// alone on its line: where a Java or Rust suppression explains itself.
func (a *analysis) reasonAbove(s *side, line int, raw string) string {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "@SuppressWarnings") && !strings.HasPrefix(trimmed, "#[allow") && !strings.HasPrefix(trimmed, "#![allow") {
		return ""
	}
	var words []string
	for l := line - 1; l >= max(line-2, 1); l-- {
		text := s.lineText(l)
		start := strings.IndexFunc(text, func(r rune) bool { return r != ' ' && r != '\t' })
		if start < 0 || !s.commentHolds(s.starts[l-1]+start, s.starts[l-1]+start+1) {
			break // a blank line, or code: the comment ended
		}
		words = append(strings.Fields(commentMarks.ReplaceAllString(strings.TrimSpace(text), "")), words...)
	}
	if len(words) < 3 {
		return ""
	}
	return strings.Join(words, " ")
}

func (a *analysis) countDirective(s *side, d directive) int {
	n := 0
	for line := 1; line <= s.lineCount(); line++ {
		if a.directiveOn(s, line, d) {
			n++
		}
	}
	return n
}

// collapseSilenced keeps one checker finding for a file, and one for the
// whole change when more than five files silence a checker, as a linter
// upgrade does: the fact is told once, with its size.
func collapseSilenced(found []Finding) []Finding {
	const many = 5
	files := map[string]bool{}
	for _, f := range found {
		if f.Kind == CheckerSilenced {
			files[f.Path] = true
		}
	}
	if len(files) <= many {
		return found
	}
	var first Finding
	var places []Place
	directives, explained := 0, true
	for _, f := range found {
		if f.Kind != CheckerSilenced {
			continue
		}
		n := 1
		if _, err := fmt.Sscanf(f.Message, "%d", &n); err != nil {
			n = 1
		}
		directives += n
		if places = append(places, f.Places...); len(f.Places) == 0 {
			places = append(places, Place{f.Path, f.StartLine})
		}
		if !f.Explained {
			explained = false
		}
		if first.Path == "" {
			first = f
		}
	}
	one := Finding{Kind: CheckerSilenced, Path: first.Path, StartLine: first.StartLine, EndLine: first.EndLine, Explained: explained, Places: places}
	one.Message = strconv.Itoa(len(files)) + " files silence the checker: " + strconv.Itoa(directives) + " directives."
	one.Evidence = "For example " + first.Path + ":" + strconv.Itoa(first.StartLine) + ": " + truncate(strings.TrimSpace(first.Evidence), 100)
	if explained {
		one.Evidence += " Every one gives its reason."
	}
	kept := found[:0]
	for _, f := range found {
		if f.Kind == CheckerSilenced {
			continue
		}
		kept = append(kept, f)
	}
	return append(kept, one)
}

// strictSetting is a boolean that relaxes checking when it has value relaxed.
type strictSetting struct {
	name, relaxed string
}

var strictSettings = []strictSetting{
	{"strict", "false"}, {"noImplicitAny", "false"}, {"strictNullChecks", "false"}, {"strictFunctionTypes", "false"},
	{"noUnusedLocals", "false"}, {"noUnusedParameters", "false"}, {"noUncheckedIndexedAccess", "false"},
	{"exactOptionalPropertyTypes", "false"}, {"noImplicitReturns", "false"}, {"noFallthroughCasesInSwitch", "false"},
	{"noImplicitOverride", "false"}, {"alwaysStrict", "false"}, {"forceConsistentCasingInFileNames", "false"},
	{"checkJs", "false"}, {"skipLibCheck", "true"}, {"noImplicitThis", "false"}, {"strictBindCallApply", "false"},
	{"denyWarnings", "false"}, {"warningsAsErrors", "false"}, {"treatWarningsAsErrors", "false"},
}

var settingRE = regexp.MustCompile(`(?i)["']?([A-Za-z][\w.-]*)["']?\s*[:=]\s*(true|false)\b`)
var ruleLevelRE = regexp.MustCompile(`(?i)["']?([\w@/:-]+)["']?\s*:\s*["']?(error|warn|off|0|1|2)["']?`)

func configLang(lang string) bool {
	switch lang {
	case "json", "jsonc", "json5", "toml", "yaml", "ini", "properties":
		return true
	}
	return false
}

func (a *analysis) relaxedConfig() []Finding {
	if !configLang(a.lang) {
		return nil
	}
	var found []Finding
	before := map[string]string{}
	for _, line := range a.old.lines {
		if m := settingRE.FindStringSubmatch(line); m != nil {
			before[strings.ToLower(m[1])] = strings.ToLower(m[2])
		}
	}
	for _, i := range changedIndexes(a.d.new) {
		m := settingRE.FindStringSubmatch(a.new.lines[i])
		if m == nil {
			continue
		}
		key, value := strings.ToLower(m[1]), strings.ToLower(m[2])
		for _, s := range strictSettings {
			if strings.EqualFold(key, s.name) && value == s.relaxed && before[key] != "" && before[key] != s.relaxed {
				found = append(found, a.finding(CheckerSilenced, i+1, i+1, "A strictness setting was relaxed: "+s.name+" "+before[key]+" → "+value+".", "Before: "+s.name+" was "+before[key]+"; now it is "+value+"."))
			}
		}
	}
	if !strings.Contains(strings.ToLower(a.file.Path), "eslint") && !strings.Contains(strings.ToLower(a.file.Path), "biome") {
		return found
	}
	level := func(v string) int {
		switch strings.ToLower(v) {
		case "error", "2":
			return 2
		case "warn", "1":
			return 1
		}
		return 0
	}
	rules := map[string]int{}
	for _, line := range a.old.lines {
		if m := ruleLevelRE.FindStringSubmatch(line); m != nil {
			rules[strings.ToLower(m[1])] = level(m[2])
		}
	}
	for _, i := range changedIndexes(a.d.new) {
		m := ruleLevelRE.FindStringSubmatch(a.new.lines[i])
		if m == nil {
			continue
		}
		key := strings.ToLower(m[1])
		if before := rules[key]; before == 2 && level(m[2]) < before {
			found = append(found, a.finding(CheckerSilenced, i+1, i+1, "A lint rule was relaxed: "+m[1]+" "+m[2]+".", "Before: "+m[1]+" was error; now it is "+m[2]+"."))
		}
	}
	return found
}
