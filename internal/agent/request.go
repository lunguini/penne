package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/lunguini/penne/internal/diff"
)

// Request is a tool call an agent waits to be allowed: all of what it
// asks, as it asks it. It lives in memory only (what is kept of a session
// has its secrets masked; this has not).
type Request struct {
	Tool     string
	Subagent string // the subagent that asks ("": the session itself)
	Cwd      string // where it runs
	Says     string // the agent's own words about it, which may be wrong
	Subject  string // what it acts on: a file's path ("": Lines says it all)
	Lines    []RequestLine
	Fields   []RequestField // everything else in the call
	Note     string         // what is not known about it
	At       time.Time

	hold *Hold
	call string // the tool call's ID, where its PreToolUse was seen
	key  string // the call's tool and input, to know its result by
}

// RequestLine is a line of a request's command or change, safe to show.
type RequestLine struct {
	Mark rune // '+' added, '-' removed, ' ' unchanged, 0 not a change
	Text string
}

// RequestField is an argument of the call, safe to show; Value keeps its
// line breaks.
type RequestField struct{ Name, Value string }

// Answerable reports a request Penne can answer now: its hook still waits.
func (r *Request) Answerable() bool { return r != nil && r.hold.Waiting() }

// HandBack leaves the request to the agent's own dialog: Penne answers it
// no more.
func (r *Request) HandBack() { r.hold.yield() }

// saysField is the argument in which the agent describes a call.
const saysField = "description"

// newRequest reads what e, a PermissionRequest, asks. It may read the file
// a Write replaces and diff a change, so the receiver runs it off the loop.
func newRequest(e Event) *Request {
	r := &Request{Tool: Reveal(e.str("tool_name")), Subagent: e.str("agent_id"), Cwd: Reveal(e.str("cwd")), At: e.At, key: callKey(e)}
	in, ok := e.Payload["tool_input"].(map[string]any)
	if !ok {
		if v := e.Payload["tool_input"]; v != nil {
			r.Fields = []RequestField{{"input", fieldText(v)}}
		}
		return r
	}
	shown := map[string]bool{} // arguments shown as Says, Subject or Lines
	take := func(key string) (string, bool) {
		v, ok := in[key].(string)
		if ok {
			shown[key] = true
		}
		return v, ok
	}
	tool := e.str("tool_name")
	switch tool {
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		path := "file_path"
		if tool == "NotebookEdit" {
			path = "notebook_path"
		}
		if p, ok := take(path); ok {
			r.Subject = Reveal(p)
		}
	}
	switch tool {
	case "Edit":
		before, ok1 := in["old_string"].(string)
		after, ok2 := in["new_string"].(string)
		if ok1 && ok2 {
			shown["old_string"], shown["new_string"] = true, true
			r.Lines = changeLines(before, after)
		}
	case "MultiEdit":
		r.Lines, shown["edits"] = multiEdit(in["edits"])
	case "Write":
		if after, ok := take("content"); ok {
			before, known := r.replaced(e.toolInput("file_path"))
			if known {
				r.Lines = changeLines(before, after)
			} else {
				r.Lines = marked('+', after)
			}
		}
	case "NotebookEdit":
		if src, ok := take("new_source"); ok {
			r.Lines = marked('+', src)
		}
	default:
		// A shell command (Claude Code's, Codex's), or a Codex patch.
		if c, ok := take("command"); ok {
			r.Lines = marked(0, c)
		}
	}
	if says, ok := take(saysField); ok {
		r.Says = Reveal(says)
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		if !shown[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys { // dangerouslyDisableSandbox is one: none is left out
		r.Fields = append(r.Fields, RequestField{Reveal(k), fieldText(in[k])})
	}
	return r
}

// replaced is the text of the file a Write replaces; not known, Note says
// why.
func (r *Request) replaced(path string) (string, bool) {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		r.Note = "New file"
		return "", false
	}
	if data, ok := readPriorOf([]string{path}, MaxPrior)[path]; ok && !bytes.Contains(data, []byte{0}) {
		return string(data), true
	}
	r.Note = "Replaces the whole file; what it holds now could not be read"
	return "", false
}

// multiEdit is the change a MultiEdit's edits make, one after another
// (false: they are not what Penne knows, and show as they came).
func multiEdit(v any) ([]RequestLine, bool) {
	edits, ok := v.([]any)
	if !ok {
		return nil, false
	}
	var out []RequestLine
	for i, e := range edits {
		m, _ := e.(map[string]any)
		before, ok1 := m["old_string"].(string)
		after, ok2 := m["new_string"].(string)
		if !ok1 || !ok2 {
			return nil, false
		}
		head := "Edit " + strconv.Itoa(i+1)
		if all, _ := m["replace_all"].(bool); all {
			head += ", every occurrence"
		}
		out = append(out, RequestLine{Text: head})
		out = append(out, changeLines(before, after)...)
	}
	return out, true
}

// changeLines is the change from before to after, unchanged lines too.
func changeLines(before, after string) []RequestLine {
	a, b := marked('-', before), marked('+', after)
	texts := func(ls []RequestLine) []string {
		out := make([]string, len(ls))
		for i, l := range ls {
			out[i] = l.Text
		}
		return out
	}
	// Told apart as shown: a change in nothing but the line endings shows
	// too, since revealLines names a carriage return.
	var out []RequestLine
	for _, op := range diff.Lines(texts(a), texts(b)) {
		if op.Kind == diff.Equal {
			out = append(out, unchanged(a[op.A0:op.A1])...)
			continue
		}
		out = append(out, a[op.A0:op.A1]...)
		out = append(out, b[op.B0:op.B1]...)
	}
	return out
}

// unchanged is the lines around a change: its nearest ones, and how many
// are between.
func unchanged(ls []RequestLine) []RequestLine {
	const near = 3
	var out []RequestLine
	for i, l := range ls {
		if len(ls) > 2*near+1 && i >= near && i < len(ls)-near {
			if i == near {
				out = append(out, RequestLine{' ', "⟨" + strconv.Itoa(len(ls)-2*near) + " unchanged lines⟩"})
			}
			continue
		}
		out = append(out, RequestLine{' ', l.Text})
	}
	return out
}

// marked is text's lines, each with mark ("" has none).
func marked(mark rune, text string) []RequestLine {
	if text == "" {
		return nil
	}
	var out []RequestLine
	blank := 0
	flush := func() {
		// A screenful of blank lines would push what follows out of sight.
		if blank > maxBlankLines {
			out = append(out, RequestLine{mark, "⟨" + strconv.Itoa(blank) + " blank lines⟩"})
		} else {
			out = append(out, slices.Repeat([]RequestLine{{Mark: mark}}, blank)...)
		}
		blank = 0
	}
	for _, l := range strings.Split(text, "\n") {
		if strings.TrimSpace(l) == "" {
			blank++
			continue
		}
		flush()
		out = append(out, RequestLine{mark, Reveal(l)})
	}
	flush()
	return out
}

const (
	maxBlankLines = 3
	maxGap        = 16 // spaces in a row within a line shown as they are
)

// Reveal is s on one line for a decision made by reading it: unlike
// PlainText, which takes them out, it names what would otherwise be unseen
// or change how the rest looks (escapes and other control characters, marks
// that reorder text, blanks that are not a space, a long gap that pushes
// the rest out of sight). What it returns draws as it reads.
func Reveal(s string) string {
	var out strings.Builder
	gap := 0
	flush := func() {
		if gap > maxGap && out.Len() > 0 { // indentation is no gap
			out.WriteString(" ⟨" + strconv.Itoa(gap) + " spaces⟩ ")
		} else {
			out.WriteString(strings.Repeat(" ", gap))
		}
		gap = 0
	}
	for _, r := range strings.ToValidUTF8(s, "\ufffd") {
		switch r {
		case ' ':
			gap++
			continue
		case '\t':
			gap += 4
			continue
		}
		flush()
		switch {
		case r < 0x20:
			out.WriteRune(0x2400 + r) // the control pictures: ␛ ␍ ␊
		case unseen(r):
			fmt.Fprintf(&out, "⟨U+%04X⟩", r)
		default:
			out.WriteRune(r)
		}
	}
	flush()
	return out.String()
}

// unseen reports a character that shows as nothing, as a plain blank, or
// not at all where it stands.
func unseen(r rune) bool {
	switch {
	case unicode.IsControl(r), unicode.In(r, unicode.Cf, unicode.Zs, unicode.Zl, unicode.Zp, unicode.Co, unicode.Variation_Selector):
		return true
	case r == '\u115f', r == '\u1160', r == '\u3164', r == '\uffa0', r == '\u2800', r == '\u034f', r == '\u17b4', r == '\u17b5':
		return true // fillers: letters by class, blank to the eye
	}
	return false
}

// fieldText is an argument as shown: a string as it is, else its JSON.
func fieldText(v any) string {
	s, ok := v.(string)
	if !ok {
		return Reveal(jsonText(v))
	}
	ls := marked(0, s)
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.Text
	}
	return strings.Join(out, "\n")
}

func jsonText(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "?"
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// callKey tells a tool call by its agent, tool and input.
func callKey(e Event) string {
	return e.str("agent_id") + "\x00" + e.str("tool_name") + "\x00" + jsonText(e.Payload["tool_input"])
}

// toolCall is a call seen starting: a PermissionRequest does not name its
// call, but the PreToolUse before it does.
type toolCall struct{ id, key string }

const maxCalls = 32

// asked keeps the session's open requests up to date with report e. The
// agent does not say when its dialog is answered, only what happens next.
func (s *Session) asked(e Event) {
	sub := e.str("agent_id")
	switch e.Name {
	case "PreToolUse":
		if id := e.str("tool_use_id"); id != "" {
			s.calls = append(s.calls, toolCall{id, callKey(e)})
			s.calls = s.calls[max(len(s.calls)-maxCalls, 0):]
		}
		// The agent goes on, so one nobody here can answer was answered in
		// its dialog. A hook still waiting may be a call beside this one.
		s.settleRequests(func(r *Request) bool { return r.Subagent == sub && !r.Answerable() })
	case "PermissionRequest":
		r := e.Ask
		if r == nil {
			r = newRequest(e)
		}
		for _, c := range slices.Backward(s.calls) {
			if c.key == r.key && !slices.ContainsFunc(s.Requests, func(o *Request) bool { return o.call == c.id }) {
				r.call = c.id
				break
			}
		}
		s.Requests = append(s.Requests, r)
	case "PostToolUse", "PostToolUseFailure":
		id, key := e.str("tool_use_id"), callKey(e)
		s.settleRequests(func(r *Request) bool {
			if r.call != "" && id != "" {
				return r.call == id
			}
			return r.key == key
		})
	case "SubagentStop":
		s.settleRequests(func(r *Request) bool { return r.Subagent == sub })
	case "Stop", "StopFailure":
		s.settleRequests(func(r *Request) bool { return r.Subagent == "" || e.Name == "StopFailure" })
	case "SessionStart":
		if e.str("source") != "compact" {
			s.settleRequests(nil)
		}
	case "UserPromptSubmit", "Interrupt", "SessionEnd":
		s.settleRequests(nil)
	}
}

// settleRequests forgets the requests over reports (nil: all), letting any
// hook of theirs end with no decision.
func (s *Session) settleRequests(over func(*Request) bool) {
	s.Requests = slices.DeleteFunc(slices.Clone(s.Requests), func(r *Request) bool {
		if over != nil && !over(r) {
			return false
		}
		r.hold.Release()
		return true
	})
}

// waitsHere reports a request of the session's own whose hook still waits:
// its dialog is up, whatever calls beside it report.
func (s *Session) waitsHere() bool {
	return slices.ContainsFunc(s.Requests, func(r *Request) bool { return r.Subagent == "" && r.Answerable() })
}

// Decide gives the agent the user's decision on r, one of the session's
// requests. It reports false, having done nothing, when r is no longer the
// agent's to have answered here: answered in its terminal, timed out,
// withdrawn.
func (s *Session) Decide(r *Request, d Decision, at time.Time) bool {
	if !slices.Contains(s.Requests, r) || !r.hold.answer(d) {
		return false
	}
	s.settleRequests(func(o *Request) bool { return o == r })
	if len(s.Requests) == 0 && s.State == NeedsPermission && !s.asking() {
		s.Tool, s.State, s.Changed = "", Working, at
	}
	return true
}

// gone notes that the hook of a request ended without Penne's answer.
func (s *Session) gone(h *Hold, at time.Time) {
	i := slices.IndexFunc(s.Requests, func(r *Request) bool { return r.hold == h })
	if i < 0 || !h.wasLeft() {
		return // settled already; or its time ran out here, with the dialog still up
	}
	// The agent stopped waiting for its hook: the dialog was refused or
	// left (Claude Code lets the hook be when it is allowed), and the
	// prompt is the user's.
	s.Requests = slices.Delete(slices.Clone(s.Requests), i, i+1)
	if len(s.Requests) == 0 && s.State == NeedsPermission && !s.asking() {
		s.Tool, s.State, s.Changed = "", NeedsInput, at
	}
}
