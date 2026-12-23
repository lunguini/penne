package agent

import (
	"path/filepath"
	"strings"
)

// A reader of shell command lines: just enough of the grammar sh, bash and
// zsh share to tell the commands of a line from what is quoted, commented,
// redirected or fed to them, and how they are joined.

// shellLine is a line's simple commands, in order.
type shellLine struct {
	cmds []shellCmd
	// compound: it has more than lists and pipes of simple commands (a
	// subshell, a condition, a loop, !), so the commands may not all run,
	// nor run once.
	compound bool
}

// shellCmd is a simple command: its words, redirections taken out.
type shellCmd struct {
	words      []shellWord
	next       string   // what joins it to the one after: ";" (a line break too), "&", "&&", "||", "|", or "" at the end
	subs       []string // the command lines substituted in it: $(…), `…`, <(…)
	redirected bool
}

// shellWord is a word: with its quotes taken off, and as written.
type shellWord struct{ text, raw string }

// assigns reports a word that sets a variable (as written: NAME=…).
func assigns(raw string) bool {
	name, _, ok := strings.Cut(raw, "=")
	name = strings.TrimSuffix(name, "+")
	if !ok || name == "" || name[0] >= '0' && name[0] <= '9' {
		return false
	}
	return strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_") == ""
}

// args is the command's words after the variables set for it.
func (c shellCmd) args() []string {
	env := 0
	for env < len(c.words) && assigns(c.words[env].raw) {
		env++
	}
	var args []string
	for _, w := range c.words[env:] {
		args = append(args, w.text)
	}
	return args
}

// name is the command's own word ("" for assignments alone).
func (c shellCmd) name() string {
	if args := c.args(); len(args) > 0 {
		return args[0]
	}
	return ""
}

// text is the command as written, on one line.
func (c shellCmd) text() string {
	raw := make([]string, len(c.words))
	for i, w := range c.words {
		raw[i] = w.raw
	}
	return strings.Join(strings.Fields(strings.Join(raw, " ")), " ")
}

// cd is the folder this cd leads to from dir ("" where the line began, or
// not known: cd -).
func (c shellCmd) cd(dir string) string {
	for _, a := range c.args()[1:] {
		switch {
		case a == "-":
			return ""
		case strings.HasPrefix(a, "-"):
		case filepath.IsAbs(a), strings.HasPrefix(a, "~"), strings.HasPrefix(a, "$"):
			return a
		default:
			return filepath.Join(dir, a)
		}
	}
	return "~"
}

// compounds are the words that begin or go on a compound command where a
// command's name would be. After those that are true another command
// follows; the rest have words of their own.
var compounds = map[string]bool{
	"if": true, "then": true, "elif": true, "else": true, "fi": true, "while": true, "until": true, "do": true, "done": true,
	"{": true, "}": true, "!": true, "for": false, "case": false, "esac": false, "select": false, "function": false, "[[": false,
}

// parseShell reads a command line; false when it ends inside a quote or a
// substitution.
func parseShell(line string) (shellLine, bool) {
	p := shellParser{src: line}
	for p.pos < len(p.src) {
		if !p.step() {
			return shellLine{}, false
		}
	}
	p.end("")
	return p.out, true
}

type shellParser struct {
	src string
	pos int
	out shellLine
	cmd shellCmd
	// target: the next word is a redirection's.
	target bool
	// heredocs are the delimiters of the texts that follow this line.
	heredocs []heredoc
	heredoc  int // the next word is one's delimiter: 1 for <<, 2 for <<-
}

type heredoc struct {
	end  string
	tabs bool // <<-: leading tabs do not count
}

// end finishes the command at the operator next.
func (p *shellParser) end(next string) {
	p.target, p.heredoc = false, 0
	if len(p.cmd.words) == 0 && len(p.cmd.subs) == 0 {
		// Nothing before it: a blank line, or a break after an operator
		// (“a &&” and the next line) that joins already.
		p.cmd = shellCmd{}
		return
	}
	p.cmd.next = next
	p.out.cmds = append(p.out.cmds, p.cmd)
	p.cmd = shellCmd{}
}

// step reads one token.
func (p *shellParser) step() bool {
	rest := p.src[p.pos:]
	switch c := rest[0]; {
	case c == ' ' || c == '\t' || c == '\r':
		p.pos++
		return true
	case strings.HasPrefix(rest, "\\\n"):
		p.pos += 2
		return true
	case c == '#':
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			p.pos += i
		} else {
			p.pos = len(p.src)
		}
		return true
	case c == '\n':
		p.pos++
		p.end(";")
		p.skipHeredocs()
		return true
	}
	for _, op := range []string{"&>>", "&>", "<<<", "<<-", "<<", ">>", ">&", "<&", ">|", "<>"} {
		if strings.HasPrefix(rest, op) {
			p.pos += len(op)
			p.redirect(op)
			return true
		}
	}
	if strings.HasPrefix(rest, "<(") || strings.HasPrefix(rest, ">(") {
		return p.word()
	}
	for _, op := range []string{"&&", "||", ";;", "|&", ";", "|", "&"} {
		if strings.HasPrefix(rest, op) {
			p.pos += len(op)
			switch op {
			case ";;":
				p.out.compound = true
				op = ";"
			case "|&":
				op = "|"
			}
			p.end(op)
			return true
		}
	}
	switch rest[0] {
	case '>', '<':
		p.pos++
		p.redirect(rest[:1])
		return true
	case '(', ')':
		p.pos++
		p.out.compound = true
		p.end(";")
		return true
	}
	return p.word()
}

func (p *shellParser) redirect(op string) {
	p.cmd.redirected = true
	// A number right before is the descriptor redirected, not a word.
	if n := len(p.cmd.words); n > 0 && p.pos-len(op) > 0 && !strings.ContainsRune(" \t\n", rune(p.src[p.pos-len(op)-1])) {
		if w := p.cmd.words[n-1]; w.raw != "" && strings.Trim(w.raw, "0123456789") == "" {
			p.cmd.words = p.cmd.words[:n-1]
		}
	}
	switch op {
	case "<<":
		p.heredoc = 1
	case "<<-":
		p.heredoc = 2
	default:
		p.target = true
	}
}

// skipHeredocs goes past the texts announced on the line that ended.
func (p *shellParser) skipHeredocs() {
	for _, h := range p.heredocs {
		for p.pos < len(p.src) {
			line, _, more := strings.Cut(p.src[p.pos:], "\n")
			p.pos += len(line)
			if more {
				p.pos++
			}
			if h.tabs {
				line = strings.TrimLeft(line, "\t")
			}
			if line == h.end {
				break
			}
		}
	}
	p.heredocs = nil
}

// word reads a word, quoted parts and substitutions included.
func (p *shellParser) word() bool {
	from := p.pos
	var text strings.Builder
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		rest := p.src[p.pos:]
		if strings.IndexByte(" \t\r\n;|&()<>", c) >= 0 && (p.pos != from || c != '<' && c != '>') {
			break
		}
		switch {
		case c == '\\':
			if len(rest) > 1 && rest[1] != '\n' {
				text.WriteByte(rest[1])
			}
			p.pos += min(2, len(rest))
		case c == '\'':
			i := strings.IndexByte(rest[1:], '\'')
			if i < 0 {
				return false
			}
			text.WriteString(rest[1 : 1+i])
			p.pos += i + 2
		case c == '"':
			if !p.quoted(&text) {
				return false
			}
		case strings.HasPrefix(rest, "$'"):
			i := 2
			for i < len(rest) && rest[i] != '\'' {
				if rest[i] == '\\' {
					i++
				}
				i++
			}
			if i >= len(rest) {
				return false
			}
			text.WriteString(rest[2:i])
			p.pos += i + 1
		case c == '`' || c == '$' || c == '<' || c == '>':
			if !p.expansion(&text) {
				return false
			}
		default:
			text.WriteByte(c)
			p.pos++
		}
	}
	p.add(shellWord{text: text.String(), raw: p.src[from:p.pos]})
	return true
}

// add takes a word where it belongs: to the command, or a redirection.
func (p *shellParser) add(w shellWord) {
	switch {
	case p.heredoc > 0:
		p.heredocs = append(p.heredocs, heredoc{end: w.text, tabs: p.heredoc == 2})
		p.heredoc = 0
	case p.target:
		p.target = false
	default:
		if len(p.cmd.words) == 0 {
			if again, ok := compounds[w.raw]; ok {
				p.out.compound = true
				if again {
					return
				}
			}
		}
		p.cmd.words = append(p.cmd.words, w)
	}
}

// quoted reads a double-quoted part.
func (p *shellParser) quoted(text *strings.Builder) bool {
	p.pos++
	for p.pos < len(p.src) {
		switch c := p.src[p.pos]; c {
		case '"':
			p.pos++
			return true
		case '\\':
			if p.pos+1 < len(p.src) {
				if n := p.src[p.pos+1]; n != '\n' {
					if strings.IndexByte("\"\\$`", n) < 0 {
						text.WriteByte(c)
					}
					text.WriteByte(n)
				}
			}
			p.pos += 2
		case '$', '`':
			if !p.expansion(text) {
				return false
			}
		default:
			text.WriteByte(c)
			p.pos++
		}
	}
	return false
}

// expansion reads a $…, `…`, <(…) or >(…), keeping the command line in it.
func (p *shellParser) expansion(text *strings.Builder) bool {
	from := p.pos
	rest := p.src[from:]
	switch {
	case rest[0] == '`':
		i := 1
		for i < len(rest) && rest[i] != '`' {
			if rest[i] == '\\' {
				i++
			}
			i++
		}
		if i >= len(rest) {
			return false
		}
		p.cmd.subs = append(p.cmd.subs, rest[1:i])
		p.pos += i + 1
	case len(rest) > 1 && rest[1] == '(':
		n := closing(rest[1:], '(', ')')
		if n < 0 {
			return false
		}
		if !strings.HasPrefix(rest, "$((") {
			p.cmd.subs = append(p.cmd.subs, rest[2:1+n])
		}
		p.pos += n + 2
	case strings.HasPrefix(rest, "${"):
		n := closing(rest[1:], '{', '}')
		if n < 0 {
			return false
		}
		p.pos += n + 2
	default:
		p.pos++
	}
	text.WriteString(p.src[from:p.pos])
	return true
}

// closing is the index of the bracket that closes the one s begins with,
// quotes aside (-1: none).
func closing(s string, open, shut byte) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\':
			i++
		case '\'':
			n := strings.IndexByte(s[i+1:], '\'')
			if n < 0 {
				return -1
			}
			i += n + 1
		case '"':
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		case open:
			depth++
		case shut:
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}
