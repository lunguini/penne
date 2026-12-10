package config

import (
	"encoding/json"
	"reflect"
	"testing"
)

// A settings file may have comments and trailing commas (as VS Code's
// do); they are read past.
func TestCommentsAndTrailingCommasAreRead(t *testing.T) {
	t.Parallel()
	src := `{
  // the editor
  "editor": {
    "tabWidth": 8, /* wide */
    "softWrap": true,
  },
  "agents": {"command": "say // not a comment /* nor this */ \"quoted\""},
  "files": {"hide": ["*.log",],},
}
`
	s, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := Settings{
		Editor: Editor{TabWidth: 8, SoftWrap: true},
		Agents: Agents{Command: `say // not a comment /* nor this */ "quoted"`},
		Files:  Files{Hide: []string{"*.log"}},
	}
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("read %+v", s)
	}
	if _, err := Parse([]byte(`{"editor": /* open`)); err == nil {
		t.Fatal("an unclosed comment read")
	}
}

// Merge takes the keys mine changed from base and everything else from
// theirs, a key's removal included.
func TestMergeTakesMineForItsKeysAndTheirsForTheRest(t *testing.T) {
	t.Parallel()
	base := Settings{Editor: Editor{TabWidth: 4}, Keymap: Keymap{Bindings: map[string][]string{"a": {"cmd+a"}, "b": {"cmd+b"}}}}
	mine := base
	mine.Appearance.Translucent = true
	mine.Keymap.Bindings = map[string][]string{"a": {"cmd+a"}} // b's reset
	theirs := Settings{Editor: Editor{TabWidth: 8, SoftWrap: true}, Agents: Agents{Command: "codex"},
		Keymap: Keymap{Bindings: map[string][]string{"a": {"cmd+x"}, "b": {"cmd+b"}, "c": {}}}}
	got, err := Merge(base, mine, theirs)
	if err != nil {
		t.Fatal(err)
	}
	want := Settings{Appearance: Appearance{Translucent: true}, Editor: Editor{TabWidth: 8, SoftWrap: true}, Agents: Agents{Command: "codex"},
		Keymap: Keymap{Bindings: map[string][]string{"a": {"cmd+x"}, "c": {}}}}
	if !Equal(got, want) {
		t.Fatalf("merged %+v", got)
	}
	// Nothing changed: theirs as it is.
	if got, _ := Merge(base, base, theirs); !Equal(got, theirs) {
		t.Fatalf("unchanged: %+v", got)
	}
	// The same key changed on both sides: mine.
	mine = base
	mine.Editor.TabWidth = 2
	if got, _ := Merge(base, mine, theirs); got.Editor.TabWidth != 2 || !got.Editor.SoftWrap {
		t.Fatalf("both: %+v", got.Editor)
	}
}

// Edit changes only the keys the settings changed, in place: comments,
// trailing commas, the keys' order, keys Penne does not know and the
// file's own layout stay.
func TestEditKeepsTheFileAsWritten(t *testing.T) {
	t.Parallel()
	src := `{
	// mine
	"zzz": {"unknown": [1, 2]}, // keep me
	"editor": {
		"softWrap": true, /* wrap */
		"tabWidth": 8,
	},
	"keymap": {"bindings": {"a": ["cmd+a"], "b": ["cmd+b"]}},
}
`
	raw := []byte(src)
	base, err := Parse(raw)
	if err != nil || string(raw) != src {
		t.Fatalf("%v; Parse changed its input:\n%s", err, raw)
	}
	mine, _ := Clone(base)
	mine.Editor.TabWidth = 2                                // a value changed
	mine.Editor.SoftWrap = false                            // reset to its default: the key goes
	mine.Appearance.Translucent = true                      // a new object
	mine.Editor.Cursor = CursorBlock                        // a new key in an object there
	mine.Keymap.Bindings["b"] = []string{"cmd+b", "ctrl+b"} // a list
	out, err := Edit([]byte(src), base, mine)
	if err != nil {
		t.Fatal(err)
	}
	// The removed key's comment is kept (hujson keeps a comment it cannot
	// place).
	want := `{
	// mine
	"zzz": {"unknown": [1, 2]}, // keep me
	"editor": { /* wrap */
		"tabWidth": 2,
		"cursor": "block",
	},
	"keymap": {"bindings": {"a": ["cmd+a"], "b": ["cmd+b", "ctrl+b"]}},
	"appearance": {
		"translucent": true
	},
}
`
	if string(out) != want {
		t.Fatalf("edited:\n%s\nwant:\n%s", out, want)
	}
	got, err := Parse(out)
	if err != nil || !Equal(got, mine) {
		t.Fatalf("reads back %+v %v", got, err)
	}
	// Nothing changed: the same bytes.
	if out, _ := Edit([]byte(src), base, base); string(out) != src {
		t.Fatalf("unchanged:\n%s", out)
	}
	// No file yet, or an empty one: written whole.
	for _, empty := range []string{"", "{}", " \n"} {
		out, err := Edit([]byte(empty), Settings{}, Settings{Editor: Editor{TabWidth: 3}})
		if err != nil || string(out) != "{\n  \"editor\": {\n    \"tabWidth\": 3\n  }\n}\n" {
			t.Fatalf("from %q: %q %v", empty, out, err)
		}
	}
}

// Edits of a file as Penne writes it read back as the settings changed,
// and a value that is not an object on the way becomes one.
func TestEditReadsBackAsTheChange(t *testing.T) {
	t.Parallel()
	base := Settings{Editor: Editor{TabWidth: 4}, Keymap: Keymap{Bindings: map[string][]string{"x/y~z": {"cmd+x"}}},
		LanguageExtensions: map[string]string{".h": "c"}}
	b, _ := json.MarshalIndent(base, "", "  ")
	for name, change := range map[string]func(*Settings){
		"unbind":         func(s *Settings) { s.Keymap.Bindings["x/y~z"] = []string{} },
		"reset":          func(s *Settings) { s.Keymap.Bindings = nil; s.Editor.TabWidth = 0 },
		"drop extension": func(s *Settings) { s.LanguageExtensions = nil },
		"add":            func(s *Settings) { s.LanguageExtensions[".hpp"] = "cpp"; s.Terminal.Font = "Iosevka <&>" },
		"nested": func(s *Settings) {
			s.LanguageServers = map[string]LanguageServer{"go": {Command: "gopls", Settings: map[string]any{"a": map[string]any{"b": true}}}}
		},
		"all gone": func(s *Settings) { *s = Settings{} },
	} {
		mine, _ := Clone(base)
		change(&mine)
		out, err := Edit(b, base, mine)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, err := Parse(out); err != nil || !Equal(got, mine) {
			t.Errorf("%s: %s reads %+v %v", name, out, got, err)
		}
	}
	out, err := Edit([]byte(`{"editor": null}`), Settings{}, Settings{Editor: Editor{TabWidth: 3}})
	if got, _ := Parse(out); err != nil || got.Editor.TabWidth != 3 {
		t.Fatalf("null: %s %v", out, err)
	}
}

// A value replaced keeps the comments around it.
func TestEditKeepsCommentsAroundAReplacedValue(t *testing.T) {
	t.Parallel()
	src := "{\n  // size\n  \"editor\": {\"tabWidth\": 8 /* eight */, \"softWrap\": true}, // mine\n}\n"
	base, _ := Parse([]byte(src))
	mine, _ := Clone(base)
	mine.Editor.TabWidth = 4
	out, err := Edit([]byte(src), base, mine)
	if want := "{\n  // size\n  \"editor\": {\"tabWidth\": 4 /* eight */, \"softWrap\": true}, // mine\n}\n"; err != nil || string(out) != want {
		t.Fatalf("%s (%v)", out, err)
	}
}

// DecodeJSONC takes comments, trailing commas and a byte order mark, and
// leaves the bytes it read as they were.
func TestDecodeJSONC(t *testing.T) {
	t.Parallel()
	src := "\xef\xbb\xbf{\n  // a comment\n  \"a\": 1, /* more */\n  \"b\": [2, 3,],\n}\n"
	b := []byte(src)
	var v struct {
		A int   `json:"a"`
		B []int `json:"b"`
	}
	if err := DecodeJSONC(b, &v); err != nil {
		t.Fatal(err)
	}
	if v.A != 1 || len(v.B) != 2 || v.B[1] != 3 {
		t.Fatalf("decoded %+v", v)
	}
	if string(b) != src {
		t.Fatalf("the input changed: %q", b)
	}
	if err := DecodeJSONC([]byte("{"), &v); err == nil {
		t.Fatal("a broken file decoded")
	}
}
