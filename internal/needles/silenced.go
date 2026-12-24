package needles

import (
	"regexp"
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
	{name: "@ts-ignore", langs: scriptLangs, re: regexp.MustCompile(`@ts-(?:ignore|expect-error|nocheck)\b`), inComment: true, prefix: "@ts-"},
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

// directiveFinding is one finding per line, or one for a file that gained
// several of the same directive, so they do not crowd out other kinds.
func (a *analysis) directiveFinding(d directive, lines []int) []Finding {
	if len(lines) <= 2 {
		var found []Finding
		for _, line := range lines {
			found = append(found, a.finding(CheckerSilenced, NewSide, line, line, "The checker was silenced: "+d.name+".", "New on this line: "+truncate(strings.TrimSpace(a.new.lineText(line)), 100)))
		}
		return found
	}
	var where []string
	for _, line := range lines {
		where = append(where, strconv.Itoa(line))
	}
	return []Finding{a.finding(CheckerSilenced, NewSide, lines[0], lines[0], strconv.Itoa(len(lines))+" "+d.name+" directives silence the checker.", "New on lines "+strings.Join(where, ", ")+"; the first: "+truncate(strings.TrimSpace(a.new.lineText(lines[0])), 80))}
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

// silenced flags a suppression directive the change added, and a strictness
// setting it relaxed in a configuration file.
func (a *analysis) silenced() []Finding {
	var found []Finding
	for _, d := range directivesFor(a.lang) {
		added := a.countDirective(&a.new, d) - a.countDirective(&a.old, d)
		if added <= 0 {
			continue
		}
		var lines []int
		for _, i := range changedIndexes(a.d.new) {
			if added == 0 {
				break
			}
			if !a.directiveOn(&a.new, i+1, d) {
				continue
			}
			added--
			lines = append(lines, i+1)
		}
		found = append(found, a.directiveFinding(d, lines)...)
	}
	return append(found, a.relaxedConfig()...)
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
				found = append(found, a.finding(CheckerSilenced, NewSide, i+1, i+1, "A strictness setting was relaxed: "+s.name+" "+before[key]+" → "+value+".", "Before: "+s.name+" was "+before[key]+"; now it is "+value+"."))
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
			found = append(found, a.finding(CheckerSilenced, NewSide, i+1, i+1, "A lint rule was relaxed: "+m[1]+" "+m[2]+".", "Before: "+m[1]+" was error; now it is "+m[2]+"."))
		}
	}
	return found
}
