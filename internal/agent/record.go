package agent

import (
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// What a session keeps of its conversation: the user's requests and the
// agent's last final message, in full up to these sizes (in characters).
const (
	maxAsk    = 2000
	maxAnswer = 6000
	// maxLaterAsks is how many requests are kept besides the first that
	// says what the session is for: the latest ones.
	maxLaterAsks = 4
)

// Ask is one request the user made.
type Ask struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// Answer is the agent's final message of a turn, in its own words.
type Answer struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
	// Earlier: the user has asked for something since, so it does not
	// answer the latest request.
	Earlier bool `json:"earlier,omitempty"`
}

// PlainText is text from outside made safe to show: escape sequences,
// control characters and invisible formatting (which can reorder or hide
// text) are taken out, and it is cut to limit characters, ending in "…"
// then (0: no limit). Line breaks stay.
func PlainText(s string, limit int) string {
	s = strings.TrimSpace(plain(s, ' '))
	if r := []rune(s); limit > 0 && len(r) > limit {
		s = strings.TrimSpace(string(r[:limit-1])) + "…"
	}
	return s
}

// PlainCode is PlainText for text with code in it: tabs stay, and so does
// the space around it.
func PlainCode(s string) string { return plain(s, '\t') }

// plain takes out of s what does not show; tab is what a tab becomes.
func plain(s string, tab rune) string {
	s = strings.ReplaceAll(ansi.Strip(strings.ToValidUTF8(s, "")), "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == '\u200c', r == '\u200d', r == '\u200e', r == '\u200f': // joiners and marks scripts and emoji need
			return r
		case r == '\r', r == '\u2028', r == '\u2029':
			return '\n'
		case r == '\t':
			return tab
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
}

// commanded reports a prompt that is not the user's words: a command, or
// an injected <notification>.
func commanded(p string) bool { return strings.HasPrefix(p, "/") || strings.HasPrefix(p, "<") }

// keepAsk keeps a request, and turns the answer before it into an earlier
// one.
func (s *Session) keepAsk(text string, at time.Time) {
	if s.Answer.Text != "" {
		s.Answer.Earlier = true
	}
	if text = PlainText(text, maxAsk); text == "" || commanded(text) {
		return
	}
	s.setAsks(append(slices.Clone(s.Asks), Ask{text, at}))
}

// setAsks keeps of asks (in time order) the one that says what the
// session is for and the latest others.
func (s *Session) setAsks(asks []Ask) {
	const most = maxLaterAsks + 1
	if over := len(asks) - most; over > 0 {
		s.AsksCut = true
		if first := MainAsk(asks); first < over {
			asks = append([]Ask{asks[first]}, asks[over+1:]...)
		} else {
			asks = slices.Clone(asks[over:])
		}
	}
	s.Asks = asks
}

// MainAsk is the index of the request that says what a session is for:
// the first that says enough (see slight), else the first.
func MainAsk(asks []Ask) int {
	return max(slices.IndexFunc(asks, func(a Ask) bool { return !slight(a.Text) }), 0)
}

// answered keeps the turn's final message, when its report (a Stop)
// carries one: Claude Code's and Codex's last_assistant_message, Gemini
// CLI's prompt_response.
func (s *Session) answered(e Event) {
	key := "last_assistant_message"
	if e.Agent == Gemini {
		key = "prompt_response"
	}
	if text := PlainText(e.str(key), maxAnswer); text != "" {
		s.Answer = Answer{Text: text, At: e.At}
	}
}

// begins notes a session whose start is this report: Penne follows it from
// here on, so what it did not see did not happen.
func (s *Session) begins(e Event) {
	src := e.str("source")
	s.Whole = (src == "startup" || src == "clear") && !s.Reported && len(s.Asks) == 0 && s.FirstTool.IsZero()
}

// restoreRecord merges what was kept of the session before with what it
// reported this run.
func (s *Session) restoreRecord(k Session) {
	asks := slices.Clone(k.Asks)
	for _, a := range s.Asks {
		if !slices.ContainsFunc(k.Asks, func(b Ask) bool { return a.At.Equal(b.At) && a.Text == b.Text }) {
			asks = append(asks, a)
		}
	}
	slices.SortStableFunc(asks, func(a, b Ask) int { return a.At.Compare(b.At) })
	s.AsksCut = s.AsksCut || k.AsksCut
	if s.Answer.Text == "" && k.Answer.Text != "" {
		s.Answer = k.Answer
		if n := len(s.Asks); n > 0 && s.Asks[n-1].At.After(k.Answer.At) {
			s.Answer.Earlier = true
		}
	}
	s.setAsks(asks)
	for _, c := range k.Checks {
		if i := s.checkIndex(c); i < 0 {
			c.Outdated = c.Outdated || s.edited.After(c.Began)
			s.Checks = append(slices.Clone(s.Checks), c)
		}
	}
	slices.SortStableFunc(s.Checks, func(a, b Check) int { return a.At.Compare(b.At) })
	s.trimChecks()
}
