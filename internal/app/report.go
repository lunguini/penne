package app

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
)

const (
	issueURLBase  = "https://github.com/lunguini/penne/issues/new"
	issueURLLimit = 7000
)

type reportKind uint8

const (
	reportBug reportKind = iota + 1
	reportCrash
)

// reportPanic is the information from a caught panic or fatal crash that may
// be included in a report. Home is used only for local privacy scrubbing.
type reportPanic struct {
	Where string
	Value string
	Stack string
	Home  string
}

type reportFrame struct {
	priority int
	function string
	file     string
	line     string
}

var absolutePathInText = regexp.MustCompile(`(^|[\s("'=])(/[^ \t\r\n"'(),;]+)`)
var absoluteWindowsPathInText = regexp.MustCompile(`(?i)(^|[\s("'=])([a-z]:[\\/][^ \t\r\n"'(),;]+)`)

// buildReportURL makes a review-first issue-form URL. It has no side effects
// and keeps the escaped URL under issueURLLimit, even for an unusually large
// panic value or stack.
func buildReportURL(kind reportKind, version, osInfo string, p reportPanic) string {
	params := url.Values{}
	var template, title string
	switch kind {
	case reportBug:
		template, title = "bug.yml", "Bug report"
	case reportCrash:
		template = "crash.yml"
		where := safeReportWhere(p.Where, p.Home)
		value := scrubReportText(p.Value, p.Home)
		title = "Penne crash"
		if value != "" {
			title += ": " + shortTitle(value)
		} else if where != "" {
			title += ": " + shortTitle(where)
		}
		params.Set("where", where)
		params.Set("panic", value)
		params.Set("stack", formatReportStack(p.Stack))
	default:
		return ""
	}
	params.Set("template", template)
	params.Set("title", title)
	params.Set("version", scrubReportText(version, p.Home))
	params.Set("os", scrubReportText(osInfo, p.Home))
	return cappedIssueURL(params)
}

// scrubReportText replaces the user's home path and removes other absolute
// paths that may appear in an error string. Stack paths are handled more
// strictly by formatReportStack, which emits only approved Go frames.
func scrubReportText(text, home string) string {
	text = replaceHome(text, home)
	text = absoluteWindowsPathInText.ReplaceAllString(text, `${1}[path]`)
	return absolutePathInText.ReplaceAllString(text, `${1}[path]`)
}

func replaceHome(text, home string) string {
	if home == "" {
		return text
	}
	if len(home) > 2 && home[1] == ':' {
		home = strings.TrimRight(home, `\/`)
		text = strings.ReplaceAll(text, home+`\`, `~\`)
		text = strings.ReplaceAll(text, home+"/", "~/")
		if text == home {
			return "~"
		}
		return text
	}
	home = filepath.Clean(home)
	if home == "." || home == string(filepath.Separator) {
		return text
	}
	text = strings.ReplaceAll(text, home+string(filepath.Separator), "~"+string(filepath.Separator))
	if text == home {
		return "~"
	}
	return text
}

func safeReportWhere(where, home string) string {
	where = scrubReportText(strings.TrimSpace(where), home)
	fields := strings.Fields(where)
	for _, field := range fields {
		if strings.Contains(field, "/") && !strings.HasPrefix(field, "github.com/lunguini/penne/") && !strings.HasPrefix(field, "github.com/lunguini/flatte/") {
			return ""
		}
	}
	return strings.Join(fields, " ")
}

func formatReportStack(stack string) string {
	lines := strings.Split(stack, "\n")
	frames := make([]reportFrame, 0, 16)
	for i := 0; i+1 < len(lines); i++ {
		function := stackFunction(lines[i])
		priority, ok := reportModule(function)
		if !ok {
			continue
		}
		file, line, ok := stackLocation(lines[i+1])
		if !ok {
			continue
		}
		frames = append(frames, reportFrame{priority: priority, function: function, file: file, line: line})
	}
	sort.SliceStable(frames, func(i, j int) bool { return frames[i].priority < frames[j].priority })
	formatted := make([]string, 0, len(frames))
	for _, frame := range frames {
		formatted = append(formatted, frame.function+" ("+frame.file+":"+frame.line+")")
	}
	return strings.Join(formatted, "\n")
}

func stackFunction(line string) string {
	line = strings.TrimSpace(line)
	i := strings.LastIndexByte(line, '(')
	if i <= 0 {
		return ""
	}
	return strings.TrimSpace(line[:i])
}

func reportModule(function string) (int, bool) {
	switch {
	case strings.HasPrefix(function, "github.com/lunguini/penne/") || strings.HasPrefix(function, "github.com/lunguini/penne."):
		return 0, true
	case strings.HasPrefix(function, "github.com/lunguini/flatte/") || strings.HasPrefix(function, "github.com/lunguini/flatte."):
		return 1, true
	default:
		return 0, false
	}
}

func stackLocation(line string) (string, string, bool) {
	line = strings.TrimSpace(line)
	if i := strings.LastIndex(line, " +0x"); i >= 0 {
		line = line[:i]
	}
	colon := strings.LastIndexByte(line, ':')
	if colon <= 0 || colon == len(line)-1 {
		return "", "", false
	}
	lineNumber := line[colon+1:]
	if _, err := strconv.Atoi(lineNumber); err != nil {
		return "", "", false
	}
	file := path.Base(strings.ReplaceAll(line[:colon], `\`, "/"))
	if !strings.HasSuffix(file, ".go") {
		return "", "", false
	}
	return file, lineNumber, true
}

func cappedIssueURL(params url.Values) string {
	makeURL := func() string { return issueURLBase + "?" + params.Encode() }
	if len(makeURL()) <= issueURLLimit {
		return makeURL()
	}
	for _, field := range []string{"stack", "panic", "where", "os", "version", "title"} {
		original := []rune(params.Get(field))
		if len(original) == 0 {
			continue
		}
		params.Set(field, "")
		if len(makeURL()) > issueURLLimit {
			continue
		}
		low, high := 0, len(original)
		for low < high {
			mid := low + (high-low+1)/2
			params.Set(field, string(original[:mid])+"…")
			if len(makeURL()) <= issueURLLimit {
				low = mid
			} else {
				high = mid - 1
			}
		}
		if low == 0 {
			params.Set(field, "…")
			if len(makeURL()) > issueURLLimit {
				params.Set(field, "")
			}
		} else {
			params.Set(field, string(original[:low])+"…")
		}
		return makeURL()
	}
	return makeURL()
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func shortTitle(text string) string {
	text = oneLine(text)
	runes := []rune(text)
	if len(runes) > 120 {
		return string(runes[:119]) + "…"
	}
	return text
}

func operatingSystemInfo() string {
	if runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/usr/bin/sw_vers", "-productVersion").Output()
		if err == nil {
			if version := strings.TrimSpace(string(out)); version != "" {
				return fmt.Sprintf("macOS %s (%s)", version, runtime.GOARCH)
			}
		}
		return fmt.Sprintf("macOS (%s)", runtime.GOARCH)
	}
	return fmt.Sprintf("%s (%s)", runtime.GOOS, runtime.GOARCH)
}

func (s *State) reportIssue(fx flatte.Effects[State]) {
	s.openURL(buildReportURL(reportBug, s.version, s.deps.reportOSInfo(), reportPanic{}), fx)
}

func (s *State) openCrashReport(info reportPanic, logPath string, fx flatte.Effects[State]) {
	s.openURL(buildReportURL(reportCrash, s.version, s.deps.reportOSInfo(), info), fx)
	if logPath != "" {
		s.revealOnDisk(logPath, fx)
	}
}

func crashReportInfo(contents []byte, home string) reportPanic {
	info := reportPanic{Home: home, Stack: string(contents)}
	for _, line := range strings.Split(string(contents), "\n") {
		for _, prefix := range []string{"panic: ", "fatal error: "} {
			if strings.HasPrefix(line, prefix) {
				info.Value = strings.TrimSpace(strings.TrimPrefix(line, prefix))
				break
			}
		}
		if info.Value != "" {
			break
		}
	}
	frames := formatReportStack(info.Stack)
	if frames != "" {
		first := strings.SplitN(frames, "\n", 2)[0]
		function, location, ok := strings.Cut(first, " (")
		if ok {
			info.Where = strings.TrimSuffix(location, ")") + " " + function
		}
	}
	return info
}
