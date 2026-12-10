package lint

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"

	"github.com/lunguini/penne/internal/lsp"
)

// parseGolangci reads golangci-lint's JSON report (v2's
// --output.json.path): positions relative to the root, byte columns from
// 1 (0: none). A typecheck issue names the compiler's own positions in
// its text, one per line; each of those is a finding of its own.
func parseGolangci(out []byte, root string) ([]finding, error) {
	var report struct {
		Issues []struct {
			FromLinter string
			Text       string
			Severity   string
			Pos        struct {
				Filename     string
				Line, Column int
			}
		}
	}
	if err := json.Unmarshal(out, &report); err != nil {
		return nil, err
	}
	var found []finding
	for _, is := range report.Issues {
		if is.FromLinter == "typecheck" {
			if inner := compilerLines(is.Text, root); len(inner) > 0 {
				found = append(found, inner...)
				continue
			}
		}
		found = append(found, finding{
			path: abs(root, is.Pos.Filename), line: is.Pos.Line - 1, col: max(is.Pos.Column-1, 0), endLine: -1, units: unitBytes,
			severity: golangciSeverity(is.Severity), message: is.Text, by: is.FromLinter,
		})
	}
	return found, nil
}

func golangciSeverity(s string) lsp.Severity {
	switch s {
	case "error":
		return lsp.SeverityError
	case "info":
		return lsp.SeverityInformation
	}
	return lsp.SeverityWarning
}

// compilerLine is a Go compiler's "path:line:col: message".
var compilerLine = regexp.MustCompile(`(?m)^\s*(\S+\.go):(\d+):(\d+): (.+)$`)

// compilerLines are the compiler's errors in a typecheck issue's text.
func compilerLines(text, root string) []finding {
	var found []finding
	for _, m := range compilerLine.FindAllStringSubmatch(text, -1) {
		line, _ := strconv.Atoi(m[2])
		col, _ := strconv.Atoi(m[3])
		found = append(found, finding{path: abs(root, m[1]), line: line - 1, col: max(col-1, 0), endLine: -1, units: unitBytes,
			severity: lsp.SeverityError, message: m[4], by: "typecheck"})
	}
	return found
}

// parseESLint reads ESLint's JSON formatter: a file's messages with lines
// from 1 and UTF-16 columns from 1, severity 2 an error and 1 a warning.
func parseESLint(out []byte, _ string) ([]finding, error) {
	var files []struct {
		FilePath string `json:"filePath"`
		Messages []struct {
			RuleID    *string `json:"ruleId"`
			Severity  int     `json:"severity"`
			Message   string  `json:"message"`
			Line      int     `json:"line"`
			Column    int     `json:"column"`
			EndLine   int     `json:"endLine"`
			EndColumn int     `json:"endColumn"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(out, &files); err != nil {
		return nil, err
	}
	var found []finding
	for _, f := range files {
		for _, m := range f.Messages {
			sev := lsp.SeverityWarning
			if m.Severity >= 2 {
				sev = lsp.SeverityError
			}
			rule := ""
			if m.RuleID != nil {
				rule = *m.RuleID
			}
			found = append(found, finding{path: f.FilePath, line: m.Line - 1, col: max(m.Column-1, 0), endLine: m.EndLine - 1, endCol: max(m.EndColumn-1, 0),
				units: unitUTF16, severity: sev, message: m.Message, rule: rule})
		}
	}
	return found, nil
}

// parseRuff reads Ruff's JSON output: rows from 1 and columns from 1 in
// characters; a finding with no code is a syntax error.
func parseRuff(out []byte, root string) ([]finding, error) {
	type location struct{ Row, Column int }
	var items []struct {
		Code     *string  `json:"code"`
		Message  string   `json:"message"`
		Filename string   `json:"filename"`
		Location location `json:"location"`
		End      location `json:"end_location"`
	}
	if err := json.Unmarshal(out, &items); err != nil {
		return nil, err
	}
	var found []finding
	for _, it := range items {
		sev, code := lsp.SeverityError, ""
		if it.Code != nil {
			sev, code = lsp.SeverityWarning, *it.Code
		}
		found = append(found, finding{path: abs(root, it.Filename), line: it.Location.Row - 1, col: max(it.Location.Column-1, 0),
			endLine: it.End.Row - 1, endCol: max(it.End.Column-1, 0), units: unitRunes, severity: sev, message: it.Message, rule: code})
	}
	return found, nil
}

// parseShellCheck reads ShellCheck's JSON report: line/column positions are
// one-based and columns count Unicode code points.
func parseShellCheck(out []byte, root string) ([]finding, error) {
	var items []struct {
		File      string `json:"file"`
		Line      int    `json:"line"`
		Column    int    `json:"column"`
		EndLine   int    `json:"endLine"`
		EndColumn int    `json:"endColumn"`
		Level     string `json:"level"`
		Code      int    `json:"code"`
		Message   string `json:"message"`
	}
	if err := json.Unmarshal(out, &items); err != nil {
		return nil, err
	}
	var found []finding
	for _, item := range items {
		endLine, endCol := -1, 0
		if item.EndLine > 0 {
			endLine, endCol = item.EndLine-1, max(item.EndColumn-1, 0)
		}
		found = append(found, finding{
			path: abs(root, item.File), line: item.Line - 1, col: max(item.Column-1, 0), endLine: endLine, endCol: endCol,
			units: unitRunes, severity: shellCheckSeverity(item.Level), message: item.Message, rule: fmt.Sprintf("SC%04d", item.Code),
		})
	}
	return found, nil
}

func shellCheckSeverity(level string) lsp.Severity {
	switch level {
	case "error":
		return lsp.SeverityError
	case "warning":
		return lsp.SeverityWarning
	case "info":
		return lsp.SeverityInformation
	default:
		return lsp.SeverityHint
	}
}
