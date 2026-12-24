package agent

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// masked stands for a value that is not shown.
const masked = "…"

// harmlessEnv are variables whose values are kept, besides Go's (GOOS,
// GOFLAGS, …), unless their name says secret.
var harmlessEnv = []string{
	"CI", "TZ", "LANG", "LC_ALL", "TERM", "NO_COLOR", "FORCE_COLOR", "DEBUG", "VERBOSE", "TMPDIR",
	"CGO_ENABLED", "CGO_CFLAGS", "CGO_LDFLAGS", "CC", "CXX", "CFLAGS", "CXXFLAGS", "LDFLAGS",
	"NODE_ENV", "NODE_OPTIONS", "NODE_PATH", "APP_ENV", "RAILS_ENV", "RACK_ENV", "DJANGO_SETTINGS_MODULE",
	"PYTHONPATH", "PYTHONUNBUFFERED", "PYTHONDONTWRITEBYTECODE", "PYTHONWARNINGS", "PYTHONHASHSEED",
	"RUSTFLAGS", "RUSTDOCFLAGS", "RUST_LOG", "RUST_BACKTRACE", "RUST_TEST_THREADS", "RUST_MIN_STACK", "RUSTUP_TOOLCHAIN",
	"CARGO_TARGET_DIR", "CARGO_TERM_COLOR", "CARGO_INCREMENTAL", "JAVA_HOME", "DEVELOPER_DIR",
}

func harmlessVar(name string) bool {
	return !secretName(name) && (slices.Contains(harmlessEnv, name) || strings.HasPrefix(name, "GO") && !strings.Contains(name, "_"))
}

// secretName reports a variable's, flag's or parameter's name that says
// its value is a secret: API_KEY, --auth-token, dbPassword.
func secretName(name string) bool {
	lower := strings.ToLower(name)
	if strings.Contains(lower, "passwithnotests") { // jest's, vitest's
		return false
	}
	for _, s := range []string{"token", "secret", "password", "passwd", "passphrase", "credential", "authoriz"} {
		if strings.Contains(lower, s) {
			return true
		}
	}
	// The short ones only as a word, or at the end of one: --author and
	// --keyboard are not secrets.
	var words []string
	word := func(from, to int) {
		if from < to {
			words = append(words, strings.ToLower(name[from:to]))
		}
	}
	from, prev := 0, rune(0)
	for i, r := range name {
		if !unicode.IsLetter(r) {
			word(from, i)
			from = i + len(string(r))
		} else if unicode.IsUpper(r) && unicode.IsLower(prev) {
			word(from, i)
			from = i
		}
		prev = r
	}
	word(from, len(name))
	return slices.ContainsFunc(words, func(w string) bool {
		return slices.Contains([]string{"keys", "cred", "creds", "bearer", "jwt", "pat"}, w) ||
			slices.ContainsFunc([]string{"key", "pass", "pwd", "auth"}, func(end string) bool { return strings.HasSuffix(w, end) })
	})
}

var (
	// userinfo is a URL's name and password; a "/" in the password, which
	// should be escaped, may not be.
	userinfo = regexp.MustCompile(`://(?:[^\s'"/?#]*:[^\s'"]*|[^\s'"/?#]*)@`)
	// fallback is ${NAME:-value}.
	fallback = regexp.MustCompile(`\$\{(\w+):?[-=+][^}]*`)
)

// maskValue is a word that names a secret and gives it (--token=x,
// -Dpassword=x, …?key=x, "Authorization: x"), its value masked.
func maskValue(w shellWord) (string, bool) {
	for i := range len(w.text) {
		end := i + 1
		switch {
		case w.text[i] == '=':
		case strings.HasPrefix(w.text[i:], ": "):
			end++
		default:
			continue
		}
		name := w.text[:i]
		name = name[strings.LastIndexFunc(name, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '-' && r != '.'
		})+1:]
		if secretName(name) {
			return w.text[:end] + masked, true
		}
	}
	return w.raw, false
}

// maskText masks the secrets a text holds wherever they stand in it.
func maskText(s string) string {
	s = userinfo.ReplaceAllString(s, "://"+masked+"@")
	return fallback.ReplaceAllStringFunc(s, func(m string) string {
		if name := fallback.FindStringSubmatch(m)[1]; secretName(name) {
			return m[:strings.IndexAny(m, "-=+")+1] + masked
		}
		return m
	})
}

// text is the command as written, on one line, with what may be a secret
// masked: the values of variables set for it, of flags and parameters
// named for one, and the name and password in a URL.
func (c shellCmd) text() string {
	out := make([]string, 0, len(c.words))
	leading, env, value := true, false, false
	var hide []string // the command lines substituted in it, and what stands for them
	for _, sub := range c.subs {
		if sub != "" && holdsSecret(sub) {
			hide = append(hide, sub, masked)
		}
	}
	subs := strings.NewReplacer(hide...)
	for _, w := range c.words {
		w = shellWord{text: subs.Replace(w.text), raw: subs.Replace(w.raw)}
		text, hidden := maskValue(w)
		set := leading && assigns(w.raw) || env && assigns(w.text)
		name, _, _ := strings.Cut(w.text, "=")
		name = strings.TrimSuffix(name, "+")
		flag := strings.HasPrefix(w.text, "-")
		switch {
		case set && !harmlessVar(name):
			text = name + "=" + masked
		case value && !flag:
			text = masked
		}
		leading = leading && set
		env = env || programOf(w.text) == "env"
		value = flag && !hidden && !strings.Contains(w.text, "=") && !strings.HasPrefix(w.text, "--no-") && secretName(w.text)
		out = append(out, text)
	}
	return strings.Join(strings.Fields(maskText(strings.Join(out, " "))), " ")
}

// holdsSecret reports a command line with something to mask, or one that
// cannot be read for it.
func holdsSecret(line string) bool {
	sh, ok := parseShell(line)
	if !ok || strings.Contains(line, "<<") {
		return true
	}
	return maskText(line) != line || slices.ContainsFunc(sh.cmds, func(c shellCmd) bool {
		raw := make([]string, len(c.words))
		for i, w := range c.words {
			raw[i] = w.raw
		}
		return c.text() != strings.Join(strings.Fields(strings.Join(raw, " ")), " ")
	})
}

// maskLine is a command line fit to show: as written when it holds no
// secret, else its commands with theirs masked, or "a command" when it
// cannot be read.
func maskLine(line string) string {
	if !holdsSecret(line) {
		return line
	}
	sh, ok := parseShell(line)
	if !ok || len(sh.cmds) == 0 {
		return "a command"
	}
	var out strings.Builder
	for i, c := range sh.cmds {
		out.WriteString(c.text())
		if i == len(sh.cmds)-1 {
			break
		}
		if c.next != ";" {
			out.WriteByte(' ')
		}
		out.WriteString(c.next + " ")
	}
	return out.String()
}

var (
	// tokenShape is a value that looks like a token, wherever it stands.
	tokenShape = regexp.MustCompile(`\b(?:(?:sk|pk|glpat|xox[a-z])-|(?:gh[pousr]|github_pat|npm|hf|sk|pk)_|AKIA|AIza|eyJ)[-_.A-Za-z0-9]{8,}`)
	bearer     = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[-_.~+/=A-Za-z0-9]{8,}`)
	named      = regexp.MustCompile(`([\w-]+)("?\s*[=:]\s*"?)([^\s"',;]+)`)
)

// maskSaid masks what may be a secret in a tool's message: maskText's, a value
// given under a name that says so, and what looks like a token.
func maskSaid(s string) string {
	s = bearer.ReplaceAllString(tokenShape.ReplaceAllString(maskText(s), masked), "$1 "+masked)
	return named.ReplaceAllStringFunc(s, func(m string) string {
		if p := named.FindStringSubmatch(m); secretName(p[1]) && !strings.EqualFold(p[3], "bearer") {
			return p[1] + p[2] + masked
		}
		return m
	})
}
