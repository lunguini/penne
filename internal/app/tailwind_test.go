package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/perf"
)

const serverTailwind = "tailwindcss-language-server"

// tailwindClasses are n classes as Tailwind 4's server lists them: the
// variants first, then the utilities by name.
func tailwindClasses(n int) []protocol.CompletionItem {
	var out []protocol.CompletionItem
	for _, v := range []string{"hover:", "md:", "group-hover:"} {
		out = append(out, protocol.CompletionItem{Label: v, Kind: protocol.CompletionItemKindModule, SortText: protocol.NewOptional("-00000000"),
			Command: protocol.Command{Command: "editor.action.triggerSuggest"}})
	}
	add := func(label, color string) {
		item := protocol.CompletionItem{Label: label, Kind: protocol.CompletionItemKindConstant, SortText: protocol.NewOptional(fmt.Sprintf("%05d", len(out)))}
		if color != "" {
			item.Kind, item.Documentation = protocol.CompletionItemKindColor, protocol.String(color)
		}
		out = append(out, item)
	}
	for _, l := range []string{"-mt-1", "-mt-4"} {
		add(l, "")
	}
	for _, family := range []string{"accent", "bg", "border"} {
		add(family+"-transparent", "")
		add(family+"-emerald-50", "#ecfdf5")
		add(family+"-emerald-500", "#00bc7d")
	}
	for _, l := range []string{"flex", "mt-4", "w-1", "w-1/2", "w-1/3"} {
		add(l, "")
	}
	for i := 0; len(out) < n; i++ {
		add(fmt.Sprintf("%s-%s-%d", []string{"from", "outline", "ring", "text", "via"}[i%5], []string{"amber", "emerald", "rose"}[i%3], i), "#fffbeb")
	}
	return out
}

// tailwind is a project with Tailwind, and the servers of its files.
type tailwind struct {
	d         *flatest.Driver[State]
	ts, vue   *lsptest.Server
	tw        *lsptest.Server
	completed atomic.Int32 // how often Tailwind's was asked for classes
}

// sentText is the text fake has of the file at u, the first line changed since
// it was opened included.
func sentText(fake *lsptest.Server, u string) string {
	text := ""
	for _, m := range fake.Messages("textDocument/didOpen") {
		var p protocol.DidOpenTextDocumentParams
		if json.Unmarshal(m.Params, &p) == nil && string(p.TextDocument.URI) == u {
			text = p.TextDocument.Text
		}
	}
	for _, m := range fake.Messages("textDocument/didChange") {
		var p struct {
			TextDocument   struct{ URI string }
			ContentChanges []struct{ Text string }
		}
		if json.Unmarshal(m.Params, &p) == nil && p.TextDocument.URI == u && len(p.ContentChanges) > 0 {
			text = p.ContentChanges[len(p.ContentChanges)-1].Text
		}
	}
	return text
}

// tailwindProject opens path, holding text, in a project with Tailwind whose
// server has the classes given. It answers as the real one: every class,
// replacing what is typed of the last one, only in a class attribute.
func tailwindProject(t *testing.T, path, text string, classes []protocol.CompletionItem) *tailwind {
	t.Helper()
	w := &tailwind{ts: lsptest.New(), vue: lsptest.New(), tw: lsptest.New()}
	nothing := func(context.Context, *protocol.CompletionParams) (protocol.CompletionResult, error) {
		return &protocol.CompletionList{}, nil
	}
	none := func(string, int32) []protocol.Diagnostic { return nil }
	for _, fake := range []*lsptest.Server{w.ts, w.vue, w.tw} {
		fake.Completion, fake.Diagnostics = nothing, none
	}
	w.tw.Incremental = false
	w.tw.CompletionTriggers = []string{`"`, "'", "`", " ", ".", "(", "[", "]", "!", "/", "-", ":"}
	w.tw.Completion = func(_ context.Context, p *protocol.CompletionParams) (protocol.CompletionResult, error) {
		lines := strings.Split(sentText(w.tw, string(p.TextDocument.URI)), "\n")
		if int(p.Position.Line) >= len(lines) {
			return &protocol.CompletionList{}, nil
		}
		before := lines[p.Position.Line][:p.Position.Character]
		attr := max(strings.LastIndex(before, `class="`)+len(`class="`), strings.LastIndex(before, `className="`)+len(`className="`))
		if !strings.Contains(before, `class`) || strings.Contains(before[attr:], `"`) {
			return &protocol.CompletionList{}, nil
		}
		w.completed.Add(1)
		class := before[strings.LastIndexAny(before, "\" ")+1:]
		items := classes
		if name, ok := strings.CutSuffix(class, "/"); ok && strings.HasPrefix(name, "bg-") {
			items = []protocol.CompletionItem{{Label: name + "/50", Kind: protocol.CompletionItemKindColor, Documentation: protocol.String("#00bc7d80")}}
		}
		class = class[strings.LastIndex(class, ":")+1:]
		at := p.Position
		at.Character -= uint32(len(class))
		return &protocol.CompletionList{Items: items, ItemDefaults: &protocol.CompletionItemDefaults{EditRange: &protocol.Range{Start: at, End: p.Position}}}, nil
	}
	w.tw.Colors = func(_ context.Context, p *protocol.DocumentColorParams) ([]protocol.ColorInformation, error) {
		var out []protocol.ColorInformation
		for i, line := range strings.Split(sentText(w.tw, string(p.TextDocument.URI)), "\n") {
			if at := strings.Index(line, "bg-emerald-500"); at >= 0 {
				out = append(out, protocol.ColorInformation{Range: appRange(uint32(i), uint32(at), uint32(i), uint32(at+14)), Color: protocol.Color{Green: 0.7, Blue: 0.5, Alpha: 1}})
			}
		}
		return out, nil
	}
	root := vueFixture(t, map[string]string{"vue": "3.5.0", "@vue/language-server": "3.4.4", "tailwindcss": "4.1.0"})
	if err := os.WriteFile(filepath.Join(root, path), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	w.d = launch(t, root, withVueServers(w.vue, w.ts, "node", serverTS, serverTailwind), func(d *deps) {
		others := d.lspFactory
		d.trueColor = func() bool { return true }
		d.lspFactory = func(command string, args []string, root string) (lsp.Process, error) {
			if filepath.Base(command) == serverTailwind {
				return w.tw.Start(command, args, root)
			}
			return others(command, args, root)
		}
	})
	openAll(t, w.d, path)
	waitFor(t, w.d, "Tailwind", func(s *State) bool {
		svc := s.servingService(s.currentFile().openFile)
		return svc.offers().Colors && svc.ready && len(svc.also) == 1 && (svc.beside == nil || svc.beside.ready)
	})
	return w
}

// at puts the caret after text in the file shown.
func (w *tailwind) at(t *testing.T, text string) {
	t.Helper()
	doc := w.d.State().currentFile().doc
	for i := range doc.Lines() {
		if at := strings.Index(doc.Line(i), text); at >= 0 {
			doc.SetCursor(buffer.Pos{Line: i, Col: at + len(text)}, false)
			return
		}
	}
	t.Fatalf("no %q", text)
}

// answered waits until nothing is asked for what is typed.
func (w *tailwind) answered(t *testing.T) []string {
	t.Helper()
	waitFor(t, w.d, "the suggestions", func(s *State) bool {
		c := &s.completion
		word, _ := s.completionWord()
		return !c.open || c.answered && !c.pending && c.ranked == word
	})
	if !w.d.State().completion.open {
		return nil
	}
	return suggested(w.d.State())
}

var classFiles = []struct{ path, text, attr string }{
	{"src/list.tsx", "export const a = <p className=\"\">hi</p>\nconst b = \"\"\n", `className="`},
	{"src/App.vue", "<template>\n  <p class=\"\">hi</p>\n</template>\n<script setup lang=\"ts\">\nconst b = \"\"\n</script>\n", `class="`},
}

// Typing in a class attribute suggests Tailwind's classes by all of the class
// typed, not its last word: the first in the server's order, with its color,
// asked for once a class. Other strings suggest nothing.
func TestTailwindSuggestsWhileTyping(t *testing.T) {
	t.Parallel()
	for _, file := range classFiles {
		t.Run(filepath.Ext(file.path), func(t *testing.T) {
			t.Parallel()
			w := tailwindProject(t, file.path, file.text, tailwindClasses(200))
			s := w.d.State()
			w.at(t, file.attr)
			typeText(w.d, "b")
			w.answered(t)
			asked := w.completed.Load()
			typeText(w.d, "g-emer")
			if got := w.answered(t); !slices.Equal(got, []string{"bg-emerald-50", "bg-emerald-500"}) {
				t.Fatalf("bg-emer: %q", got)
			}
			if n := w.completed.Load(); n != asked {
				t.Errorf("asked %d times more for the rest of the class", n-asked)
			}
			if frame := frameText(w.d.Frame()); !strings.Contains(frame, "■ bg-emerald-50 ") {
				t.Errorf("no color beside the class:\n%s", frame)
			}
			w.d.Send(key(flatte.KeyDown))
			w.d.Send(key(flatte.KeyTab))
			w.d.Settle()
			for _, tc := range []struct {
				typed string
				first string // "": no popup
			}{
				{" md:hover:bg-", "bg-emerald-500"}, // chosen before
				{" -mt-", "-mt-1"},
				{" w-1/2", "w-1/2"},
				{" bg-[#fff]", ""},
				{" bg-emerald-500/", "bg-emerald-500/50"},
			} {
				for _, r := range tc.typed {
					w.d.Send(char(r))
					w.answered(t)
				}
				if got := w.answered(t); tc.first == "" && got != nil || tc.first != "" && (len(got) == 0 || got[0] != tc.first) {
					t.Errorf("%q: %.6q, want %q", tc.typed, got, tc.first)
				}
			}
			w.d.Send(key(flatte.KeyTab)) // takes the class whole
			w.d.Settle()
			want := file.attr + `bg-emerald-500 md:hover:bg- -mt- w-1/2 bg-[#fff] bg-emerald-500/50"`
			if text := s.currentFile().doc.Text().String(); !strings.Contains(text, want) {
				t.Fatalf("written:\n%s\nwant %s", text, want)
			}
			w.at(t, `const b = "`)
			for _, r := range "a-b c:d/e -f" {
				w.d.Send(char(r))
				if got := w.answered(t); got != nil {
					t.Fatalf("in a string, at %q: %q", r, got)
				}
			}
		})
	}
}

// A variant chosen asks for what it is of; Esc closes the suggestions until
// the next class, and Enter after a class typed whole starts a line.
func TestTailwindVariantEscapeEnter(t *testing.T) {
	t.Parallel()
	file := classFiles[0]
	w := tailwindProject(t, file.path, file.text, tailwindClasses(200))
	doc := w.d.State().currentFile().doc
	w.at(t, file.attr)
	typeText(w.d, "ho")
	if got := w.answered(t); len(got) == 0 || got[0] != "hover:" {
		t.Fatalf("ho: %.6q", got)
	}
	w.d.Send(key(flatte.KeyTab))
	if got := w.answered(t); len(got) != 200 {
		t.Fatalf("after hover: %d classes", len(got))
	}
	typeText(w.d, "bg")
	w.answered(t)
	w.d.Send(key(flatte.KeyEscape))
	for _, r := range "-emer" {
		w.d.Send(char(r))
		if got := w.answered(t); got != nil {
			t.Fatalf("closed by Esc, open again at %q", r)
		}
	}
	for range "bg-emer" {
		w.d.Send(key(flatte.KeyBackspace))
	}
	typeText(w.d, "bg-em")
	if got := w.answered(t); len(got) == 0 {
		t.Fatal("typed anew, the class suggests nothing")
	}
	w.d.Send(key(flatte.KeyEscape))
	typeText(w.d, "er flex")
	if got := w.answered(t); len(got) == 0 || got[0] != "flex" {
		t.Fatalf("the next class: %.6q", got)
	}
	w.d.Send(key(flatte.KeyEnter))
	w.d.Settle()
	if got := doc.Line(0); !strings.HasSuffix(got, `"hover:bg-emer flex`) {
		t.Fatalf("Enter: %q", got)
	}
}

// The colors Tailwind's server finds have swatches in the code of a file whose
// own server finds none, as it is opened.
func TestTailwindColorsInTheCode(t *testing.T) {
	t.Parallel()
	for _, file := range classFiles {
		t.Run(filepath.Ext(file.path), func(t *testing.T) {
			t.Parallel()
			w := tailwindProject(t, file.path, strings.Replace(file.text, file.attr, file.attr+"bg-emerald-500", 1), nil)
			w.d.Advance(extrasDelay + 1)
			waitFor(t, w.d, "the swatch", func(*State) bool { return strings.Contains(frameText(w.d.Frame()), "■ bg-emerald-500") })
		})
	}
}

// A project's own server for Svelte and Astro runs before one installed for
// every project, as Vue's does.
func TestProjectsOwnServerFirst(t *testing.T) {
	t.Parallel()
	for path, program := range map[string]string{"src/App.svelte": "svelteserver", "src/index.astro": "astro-ls"} {
		for _, own := range []bool{true, false} {
			files := map[string]string{"package.json": "{}", path: "<p>hi</p>\n"}
			if own {
				files["node_modules/.bin/"+program] = "#!/bin/sh\n"
				files["node_modules/.bin/"+program+".cmd"] = ""
			}
			root := restoreRoot(t, files)
			if own {
				if err := os.Chmod(filepath.Join(root, "node_modules/.bin", program), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			fake := lsptest.New()
			var ran atomic.Pointer[string]
			d := launch(t, root, func(d *deps) {
				d.lspServer = builtinLanguageServer
				d.lspFind = func(name string) (string, bool) { return "/elsewhere/" + name, true }
				d.lspFactory = func(command string, args []string, root string) (lsp.Process, error) {
					ran.Store(&command)
					return fake.Start(command, args, root)
				}
			})
			openAll(t, d, path)
			waitFor(t, d, program, func(s *State) bool { svc := s.servingService(s.currentFile().openFile); return svc != nil && svc.ready })
			if got := *ran.Load(); strings.Contains(filepath.ToSlash(got), "node_modules/.bin/"+program) != own {
				t.Errorf("%s, in the project %v: ran %s", program, own, got)
			}
		}
	}
}

// TestPerfTailwind types classes with as many suggested as Tailwind 4 has:
// what each key costs on the loop, and what is held once they are closed.
func TestPerfTailwind(t *testing.T) {
	perf.Require(t)
	file := classFiles[0]
	w := tailwindProject(t, file.path, file.text, tailwindClasses(23_683))
	w.at(t, file.attr)
	before := heapInUse()
	var keys latencies
	send := func(k flatte.KeyEvent) {
		start := time.Now()
		w.d.Send(k)
		keys = append(keys, time.Since(start))
	}
	for range 5 {
		for _, r := range "bg-emerald-500 md:hover:text-rose-1 w-1/2 " {
			send(char(r))
			w.answered(t)
			w.d.Advance(time.Second) // the clock lets go of the waits that ended
		}
	}
	perf.Within(t, "a key, answers in", perf.Median(keys), 10*time.Millisecond, []time.Duration{keys.pct(0.99), keys.pct(1)})
	keys = nil
	for range 5 { // faster than the ranking: the key that takes one ranks on the loop
		for _, r := range " bg" {
			w.d.Send(char(r))
		}
		w.answered(t)
		for _, r := range "-emer" {
			send(char(r))
		}
		send(key(flatte.KeyTab))
		w.d.Settle()
	}
	perf.Within(t, "a key, ahead of the ranking", perf.Median(keys), 10*time.Millisecond, []time.Duration{keys.pct(0.99), keys.pct(1)})
	typeText(w.d, " b")
	w.answered(t)
	w.d.Advance(time.Second)
	w.d.Settle()
	open := heapInUse()
	w.d.Send(key(flatte.KeyEscape))
	w.d.Advance(time.Second)
	w.d.Settle()
	after := heapInUse()
	t.Logf("held: open %.1f MiB, closed %.1f MiB", float64(open-min(open, before))/(1<<20), float64(after-min(after, before))/(1<<20))
	perf.WithinBytes(t, "held once closed", after-min(after, before), 10<<20, nil) // the servers' own, here in the process, too
}
