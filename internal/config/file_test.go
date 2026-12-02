package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// A settings file may have comments and trailing commas (as VS Code's
// do); they are read past, and Parse says the file has comments.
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
	s, comments, err := Parse([]byte(src))
	if err != nil || !comments {
		t.Fatalf("comments %v err %v", comments, err)
	}
	want := Settings{
		Editor: Editor{TabWidth: 8, SoftWrap: true},
		Agents: Agents{Command: `say // not a comment /* nor this */ "quoted"`},
		Files:  Files{Hide: []string{"*.log"}},
	}
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("read %+v", s)
	}
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(path); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Load %+v %v", got, err)
	}
	// Trailing commas alone are no comments: nothing is lost writing it.
	if _, comments, err := Parse([]byte(`{"editor": {"tabWidth": 2,},}`)); err != nil || comments {
		t.Fatalf("commas: comments %v err %v", comments, err)
	}
	if _, _, err := Parse([]byte(`{"editor": /* open`)); err == nil {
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
