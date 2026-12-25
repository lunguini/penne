package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
)

// loggers is a package as smithy-go's logging: an interface whose types meet
// it in a function's result, in another package's tests, and nowhere.
var loggers = map[string]string{
	"go.mod": "module example.com/loggers\n\ngo 1.26.0\n",
	"logging/logger.go": `package logging

import "io"

// Logger is what logs.
type Logger interface {
	// Logf logs a line.
	Logf(format string, v ...any)
}

// Func is a function that logs.
type Func func(format string, v ...any)

// Logf calls f.
func (f Func) Logf(format string, v ...any) { f(format, v...) }

// Nop logs nothing.
type Nop struct{}

// Logf does nothing.
func (Nop) Logf(string, ...any) {}

// Or is l, or Nop.
func Or(l Logger) Logger {
	if l == nil {
		return Nop{}
	}
	return l
}

// Standard logs to a writer.
type Standard struct{ w io.Writer }

// Logf writes the line: Logf is what Logger asks for.
func (s Standard) Logf(format string, v ...any) { _, _ = io.WriteString(s.w, format) }

// Close ends it.
func (s Standard) Close() error { return nil }

// New is a Standard for w.
func New(w io.Writer) *Standard { return &Standard{w} }
`,
	"logging/logger_test.go": `package logging_test

import (
	"io"
	"testing"

	"example.com/loggers/logging"
)

type mock struct{}

func (mock) Logf(string, ...any) {}

func TestLogger(t *testing.T) {
	var l logging.Logger = logging.New(io.Discard)
	l.Logf("a")
	l = mock{}
	l.Logf("b")
	logging.Nop{}.Logf("c")
	t.Logf("not one of them")
}
`,
	"use/use.go": `package use

import (
	"io"

	"example.com/loggers/logging"
)

type shutter interface{ Close() error }

func Run(l logging.Logger, s *logging.Standard, c io.Closer) {
	logging.Or(l).Logf("run")
	s.Logf("run")
	_ = c.Close()
	var x shutter = s
	_ = x.Close()
}
`,
}

// openLoggers opens logging/logger.go with gopls.
func openLoggers(t *testing.T, files map[string]string) (*flatest.Driver[State], string) {
	t.Helper()
	server := withGopls(t)
	root := restoreRoot(t, files)
	d := launch(t, root, server)
	d.State().settings.cfg.Keymap.Preset = "intellij"
	d.State().resolveKeys()
	openAll(t, d, "logging/logger.go")
	waitFor(t, d, "gopls", func(s *State) bool { return s.currentFile().lspVersion > 0 })
	return d, root
}

// askRenameAt asks to rename the name at after's end in the shown file.
func askRenameAt(t *testing.T, d *flatest.Driver[State], after, name string) {
	t.Helper()
	s := d.State()
	text := s.currentFile().doc.Text().String()
	before, _, ok := strings.Cut(text, after)
	if !ok {
		t.Fatalf("no %q", after)
	}
	before += after
	s.currentFile().doc.SetCursor(buffer.Pos{Line: strings.Count(before, "\n"), Col: len(before) - strings.LastIndexByte(before, '\n') - 1}, false)
	s.notice = ""
	d.Send(shift(flatte.KeyF6))
	d.Settle()
	typeText(d, name)
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the rename's answer", func(s *State) bool { return s.renamePreview != nil || s.notice != "" })
}

// A method's rename takes the interface and all that implements it along,
// whatever gopls answers this time, and the project compiles: from the
// interface, from a type's method that gopls refuses alone, and from one
// that nothing assigns; on files just changed by the rename before.
func TestRenameOfAMethodCompiles(t *testing.T) {
	t.Parallel()
	d, root := openLoggers(t, loggers)
	s := d.State()
	was := "Logf"
	for i, after := range []string{"line.\n\t", "(Nop) ", "(f Func) ", "(s Standard) ", "line.\n\t"} {
		name := "Writef" + string(rune('A'+i))
		askRenameAt(t, d, after, name)
		p := s.renamePreview
		if p == nil {
			t.Fatalf("%q: %s", after, s.notice)
		}
		if n := 0; i > 0 && i < 4 { // from a type gopls has the interface left out
			p.eachAlso(func(*renamePreviewOccurrence) { n++ })
			if !slices.Contains(p.also, "Logger."+was) || n == 0 || !strings.Contains(frameText(d.Frame()), "Also ") {
				t.Errorf("%q: along go %v (%d changes)\n%s", after, p.also, n, frameText(d.Frame()))
			}
		}
		if outside := slices.Contains(p.outside, "testing.TB.Logf"); outside != (i == 0) {
			t.Errorf("%q: outside: %v", after, p.outside)
		}
		d.Send(key(flatte.KeyEnter))
		waitFor(t, d, "the rename", func(s *State) bool { return strings.HasPrefix(s.notice, "Rename "+was) })
		goVet(t, root)
		for path, text := range loggers {
			want := strings.ReplaceAll(text, "Logf", name)
			want = strings.ReplaceAll(want, "t."+name, "t.Logf") // testing's
			if got := readFile(t, root, path); got != want {
				t.Fatalf("%q: %s is\n%s", after, path, got)
			}
		}
		was = name
	}
}

// The methods that go along are one row with one checkbox, by mouse and
// keyboard; without them only the asked one's own places change.
func TestRenameWithoutTheMethodsThatGoAlong(t *testing.T) {
	t.Parallel()
	d, _ := openLoggers(t, loggers)
	s := d.State()
	askRenameAt(t, d, "(f Func) ", "Writef")
	p := s.renamePreview
	if p == nil {
		t.Fatal(s.notice)
	}
	ticked := func() (n int) {
		for _, f := range p.files {
			for _, o := range f.occurrences {
				if o.included {
					n++
				}
			}
		}
		return n
	}
	all := ticked()
	d.Send(char(' '))
	if own := ticked(); p.cursor != 0 || own != 2 || own >= all {
		t.Errorf("Space on the row left %d of %d changes, the cursor on %d", own, all, p.cursor)
	}
	clickTarget(t, d, idRenamePreviewAlso)
	if ticked() != all {
		t.Errorf("a press on the row ticks %d of %d changes", ticked(), all)
	}
	clickTarget(t, d, idRenamePreviewCancel)
}

// A method that is a package's too keeps its name there, which is said; one
// that is used as the package's is not renamed at all.
func TestRenameOfAPackagesMethod(t *testing.T) {
	t.Parallel()
	d, root := openLoggers(t, loggers)
	s := d.State()
	askRenameAt(t, d, "(s Standard) Logf(format string, v ...any) { _, _ = io.WriteString(s.w, format) }\n\n// Close ends it.\nfunc (s Standard) ", "Shut")
	if s.renamePreview == nil {
		t.Fatal(s.notice)
	}
	if frame := frameText(d.Frame()); !slices.Contains(s.renamePreview.outside, "io.Closer.Close") || !strings.Contains(frame, "Outside the project, ") {
		t.Errorf("outside: %v\n%s", s.renamePreview.outside, frame)
	}
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the rename", func(s *State) bool { return strings.HasPrefix(s.notice, "Rename ") })
	goVet(t, root)
	if use := readFile(t, root, "use/use.go"); !strings.Contains(use, "_ = c.Close()") || !strings.Contains(use, "_ = x.Shut()") {
		t.Errorf("use.go is\n%s", use)
	}

	files := map[string]string{}
	for path, text := range loggers {
		files[path] = text
	}
	files["use/use.go"] = "package use\n\nimport (\n\t\"io\"\n\n\t\"example.com/loggers/logging\"\n)\n\ntype shutter interface{ Close() error }\n\nvar _ shutter = logging.Standard{}\n\nfunc end(c io.Closer) { _ = c.Close() }\n\nfunc Run(s *logging.Standard) { end(s) }\n"
	d, root = openLoggers(t, files)
	s = d.State()
	askRenameAt(t, d, "// Close ends it.\nfunc (s Standard) ", "Shut")
	if s.renamePreview != nil || !strings.HasPrefix(s.notice, "Nothing renamed: ") || !strings.Contains(s.notice, "Close") {
		t.Errorf("renamed a Close that io.Closer needs: %q, %+v", s.notice, s.renamePreview)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "use/use.go")); string(b) != files["use/use.go"] {
		t.Error("changed anyway")
	}
}

// One of the methods has the new name's place taken: none is renamed, and
// the notice says which.
func TestRenameOfAMethodThatCannotBeWhole(t *testing.T) {
	t.Parallel()
	files := map[string]string{}
	for path, text := range loggers {
		files[path] = text
	}
	files["logging/logger.go"] += "\nfunc (Func) Writef() {}\n"
	d, root := openLoggers(t, files)
	s := d.State()
	askRenameAt(t, d, "line.\n\t", "Writef")
	if s.renamePreview != nil || !strings.HasPrefix(s.notice, "Nothing renamed: Func.Logf cannot be renamed: would conflict with this method") {
		t.Errorf("%q, preview %v", s.notice, s.renamePreview != nil)
	}
	if got := readFile(t, root, "logging/logger.go"); got != files["logging/logger.go"] {
		t.Error("changed anyway")
	}
}
