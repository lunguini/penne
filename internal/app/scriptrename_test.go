package app

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// chips is a composable, its users, and names that are others'.
var chips = map[string]string{
	"package.json":                                   "{}",
	"node_modules/vue/package.json":                  `{"version":"3.5.0"}`,
	"node_modules/@vue/language-server/package.json": `{"version":"3.4.4"}`,
	"src/chip.ts":                                    "export function useChips() {\n  function addChip() {}\n  return { addChip }\n}\n",
	"src/index.ts":                                   "export { useChips } from './chip'\n",
	"src/Page.vue":                                   "<script setup lang=\"ts\">\nimport { useChips } from './index'\nconst { addChip } = useChips()\naddChip()\n</script>\n",
	"src/use.ts":                                     "import { useChips } from './chip'\nuseChips().addChip()\nconst left = 1\nscrollTo({ left })\n",
	"node_modules/dom/index.d.ts":                    "left\n",
	"src/Row.vue":                                    "<script setup lang=\"ts\">\ndefineProps<{ userName: string }>()\n</script>\n",
	"src/Rows.vue":                                   "<template>\n  <Row user-name=\"a\" />\n  <Row :userName />\n  <Row :user-name=\"b\" />\n</template>\n",
}

// chipAnswers is what TypeScript answers about them: for a question at a
// line and column (from 1), the places, with the text a rename adds.
var chipAnswers = map[string][]string{
	"rename src/chip.ts 2:12":     {"src/chip.ts 2:12", "src/chip.ts 3:12 addChip: |"},
	"rename src/chip.ts 3:12":     {"src/chip.ts 2:12", "src/chip.ts 3:12 addChip: |"},
	"rename src/Page.vue 3:9":     {"src/Page.vue 3:9 addChip: |", "src/Page.vue 4:1"},
	"rename src/use.ts 2:12":      {"src/use.ts 2:12", "src/chip.ts 3:12 |: addChip", "src/Page.vue 3:9 |: addChip"},
	"references src/chip.ts 3:12": {"src/chip.ts 2:12", "src/chip.ts 3:12", "src/Page.vue 3:9", "src/use.ts 2:12"},
	"references src/Page.vue 3:9": {"src/chip.ts 3:12", "src/Page.vue 3:9", "src/Page.vue 4:1", "src/use.ts 2:12"},

	"rename src/chip.ts 1:17":      {"src/chip.ts 1:17", "src/use.ts 1:10", "src/use.ts 2:1", "src/index.ts 1:10 | as useChips"},
	"rename src/index.ts 1:10":     {"src/index.ts 1:10 useChips as |", "src/Page.vue 2:10", "src/Page.vue 3:21"},
	"rename src/Page.vue 2:10":     {"src/Page.vue 2:10 useChips as |", "src/Page.vue 3:21"},
	"definition src/Page.vue 2:10": {"src/chip.ts 1:17"},
	"definition src/index.ts 1:10": {"src/chip.ts 1:17"},
	"rename src/Row.vue 2:15":      {"src/Rows.vue 4:9", "src/Rows.vue 3:9 |=\"userName\"", "src/Rows.vue 2:8", "src/Row.vue 2:15"},
	"rename src/use.ts 3:7":        {"src/use.ts 3:7", "src/use.ts 4:12 left: |"},
	"references src/use.ts 4:12":   {"src/use.ts 3:7", "src/use.ts 4:12", "node_modules/dom/index.d.ts 1:1"},
}

// typescriptOf plays tsserver from answers, for the LSP rename too.
func typescriptOf(root string, files map[string]string, answers map[string][]string) *lsptest.Server {
	type at struct {
		Line   int `json:"line"`
		Offset int `json:"offset"`
	}
	type span struct {
		File       string `json:"file"`
		Start      at     `json:"start"`
		End        at     `json:"end"`
		PrefixText string `json:"prefixText,omitempty"`
		SuffixText string `json:"suffixText,omitempty"`
	}
	spans := func(question string) []span {
		var out []span
		for _, a := range answers[question] {
			var s span
			parts := append(strings.SplitN(a, " ", 3), "") // file, line:column, before|after
			place := parts[0]
			_, _ = fmt.Sscanf(parts[1], "%d:%d", &s.Start.Line, &s.Start.Offset)
			s.PrefixText, s.SuffixText, _ = strings.Cut(parts[2], "|")
			line := strings.Split(files[place], "\n")[s.Start.Line-1]
			s.File = filepath.Join(root, place)
			s.End = at{s.Start.Line, s.Start.Offset + len(eventWord.FindString(line[s.Start.Offset-1:]))}
			out = append(out, s)
		}
		return out
	}
	named := func(file string) string { rel, _ := within(root, file); return rel }
	ts := lsptest.New()
	ts.Renames = true
	ts.Rename = func(_ context.Context, p *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
		edit := &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{}}
		for _, s := range spans(fmt.Sprintf("rename %s %d:%d", named(p.TextDocument.URI.FsPath()), p.Position.Line+1, p.Position.Character+1)) {
			u := uri.File(s.File)
			edit.Changes[u] = append(edit.Changes[u], protoEdit(uint32(s.Start.Line-1), uint32(s.Start.Offset-1), uint32(s.End.Line-1), uint32(s.End.Offset-1), s.PrefixText+p.NewName+s.SuffixText))
		}
		return edit, nil
	}
	ts.ExecuteCommand = func(_ context.Context, p *protocol.ExecuteCommandParams, _ protocol.Client) (protocol.LSPAny, error) {
		var command string
		var place struct {
			File         string
			Line, Offset int
		}
		if len(p.Arguments) != 2 || json.Unmarshal(p.Arguments[0], &command) != nil || json.Unmarshal(p.Arguments[1], &place) != nil {
			return nil, fmt.Errorf("not a question: %s", p.Arguments)
		}
		found := spans(fmt.Sprintf("%s %s %d:%d", command, named(place.File), place.Line, place.Offset))
		if found == nil {
			return protocol.LSPAny(`{"success":false}`), nil
		}
		var body any = found
		switch command {
		case "rename":
			var locs []any
			for _, s := range found {
				locs = append(locs, map[string]any{"file": s.File, "locs": []span{s}})
			}
			body = map[string]any{"info": map[string]any{"canRename": true}, "locs": locs}
		case "references":
			body = map[string]any{"refs": found}
		}
		out, err := json.Marshal(map[string]any{"body": body})
		return protocol.LSPAny(out), err
	}
	return ts
}

// A rename takes along what is written with the name: what a composable
// gives back with its users, from either end, and an import with what it
// imports. An option of someone else's keeps its name, and that is said.
func TestRenameTakesTheNamesThatGoAlong(t *testing.T) {
	t.Parallel()
	chip := map[string]string{
		"src/chip.ts":  strings.ReplaceAll(chips["src/chip.ts"], "addChip", "pick"),
		"src/Page.vue": strings.ReplaceAll(chips["src/Page.vue"], "addChip", "pick"),
		"src/use.ts":   strings.ReplaceAll(chips["src/use.ts"], "addChip", "pick"),
	}
	tags := map[string]string{}
	for path, text := range chips {
		tags[path] = strings.ReplaceAll(text, "useChips", "pick")
	}
	for _, c := range []struct {
		name, path, mark string
		want             map[string]string // the files that change
		notice           string
	}{
		{"what is given back", "src/chip.ts", "function add|Chip", chip, ""},
		{"its user", "src/Page.vue", "{ add|Chip", chip, ""},
		{"its property", "src/use.ts", ").add|Chip", chip, ""},
		{"an import", "src/Page.vue", "{ use|Chips", tags, ""},
		{"a prop", "src/Row.vue", "{ user|Name", map[string]string{
			"src/Row.vue":  strings.ReplaceAll(chips["src/Row.vue"], "userName", "fullName"),
			"src/Rows.vue": "<template>\n  <Row full-name=\"a\" />\n  <Row :fullName=\"userName\" />\n  <Row :full-name=\"b\" />\n</template>\n",
		}, ""},
		{"an option", "src/use.ts", "const le|ft", map[string]string{"src/use.ts": strings.NewReplacer("const left", "const pick", "{ left }", "{ left: pick }").Replace(chips["src/use.ts"])},
			"1 place keeps left beside the new name"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			root := restoreRoot(t, chips)
			d := launch(t, root, withVueServers(lsptest.New(), typescriptOf(root, chips, chipAnswers), "node", serverTS))
			s := d.State()
			openAll(t, d, c.path)
			waitServed(t, d)
			markCaret(t, d, c.mark)
			d.Send(shift(flatte.KeyF6))
			name := "pick"
			if strings.Contains(c.mark, "user") {
				name = "fullName"
			}
			typeText(d, name)
			d.Send(key(flatte.KeyEnter))
			f := s.currentFile()
			waitFor(t, d, "the answer", func(s *State) bool { return s.renamePreview != nil || f.doc.Dirty() || s.notice != "" })
			if s.renamePreview != nil {
				d.Send(key(flatte.KeyEnter))
				waitFor(t, d, "the rename", func(s *State) bool { return s.renamePreview == nil && s.shared().changing() == "" })
			}
			if c.notice != "" && s.notice != c.notice {
				t.Errorf("says %q", s.notice)
			}
			want := maps.Clone(chips)
			maps.Copy(want, c.want)
			for path, text := range want {
				got := readFile(t, root, path)
				if path == c.path {
					got = f.doc.Text().String() + "\n" // its last line end is the file's
				}
				if got != text {
					t.Errorf("%s:\n%s\nwant:\n%s", path, got, text)
				}
			}
		})
	}
}

// Renaming an update: event renames the model: its prop, by the server's
// word, the event where it is sent and listened to, and each v-model of it.
// The prop takes its event along. Where the prop or a v-model is not
// certain, nothing is renamed.
func TestRenameOfAModel(t *testing.T) {
	t.Parallel()
	page := "<script setup lang=\"ts\">\nimport Panel from './Panel.vue'\n</script>\n<template>\n  <Panel v-model:open=\"a\" />\n  <Panel :open=\"a\" @update:open=\"b\" />\n</template>\n"
	panel := "<script setup lang=\"ts\">\ndefineProps<{ open: boolean }>()\nconst emit = defineEmits<{ 'update:open': [value: boolean] }>()\nemit('update:open', true)\n</script>\n"
	places := []string{"src/Panel.vue 2:15", "src/Page.vue 5:18", "src/Page.vue 6:11"}
	for name, c := range map[string]struct {
		panel, path, mark string
		places            []string
		refused           bool
	}{
		"from the first letters": {panel, "src/Panel.vue", "{ 'up|date:open'", places, false},
		"from a listener":        {panel, "src/Page.vue", "@update:op|en", places, false},
		"from the prop":          {panel, "src/Panel.vue", "{ op|en: boolean", places, false},
		"a v-model not seen":     {panel, "src/Panel.vue", "emit('update:|open'", places[:1], true},
		"props from elsewhere":   {strings.Replace(panel, "{ open: boolean }", "PanelProps", 1), "src/Panel.vue", "emit('update:|open'", places, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{"package.json": "{}", "src/Page.vue": page, "src/Panel.vue": c.panel}
			maps.Copy(files, vuePackages)
			root := restoreRoot(t, files)
			d := launch(t, root, withVueServers(lsptest.New(), typescriptOf(root, files, map[string][]string{"rename src/Panel.vue 2:15": c.places}), "node", serverTS))
			s := d.State()
			openAll(t, d, c.path)
			waitServed(t, d)
			markCaret(t, d, c.mark)
			d.Send(shift(flatte.KeyF6))
			d.Settle()
			if got := s.prompt.query.Value; got != "open" {
				t.Fatalf("asks for a new name of %q", got)
			}
			typeText(d, "isShown")
			d.Send(key(flatte.KeyEnter))
			waitFor(t, d, "an answer", func(s *State) bool { return s.renamePreview != nil && s.renamePreview.open || s.notice != "" })
			if c.refused {
				if s.renamePreview != nil || !strings.Contains(s.notice, errModelEvent.Error()) {
					t.Fatalf("not refused: %q", s.notice)
				}
				return
			}
			if s.renamePreview == nil {
				t.Fatalf("no preview: %q", s.notice)
			}
			d.Send(key(flatte.KeyEnter))
			waitFor(t, d, "the rename", func(s *State) bool { return s.renamePreview == nil && s.shared().changing() == "" })
			for path, text := range map[string]string{"src/Page.vue": page, "src/Panel.vue": c.panel} {
				if got, want := readFile(t, root, path), strings.ReplaceAll(text, "open", "isShown"); got != want {
					t.Errorf("%s:\n%s", path, got)
				}
			}
		})
	}
}
