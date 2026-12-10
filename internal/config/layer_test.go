package config

import (
	"encoding/json"
	"testing"
)

// Precedence: the user's settings, then a project's file, then the
// workspace's, each key by key.
func TestOverlayPrecedence(t *testing.T) {
	t.Parallel()
	user := Settings{Editor: Editor{TabWidth: 8, SoftWrap: true, Cursor: "block"}}
	project := json.RawMessage(`{"editor": {"tabWidth": 2, "cursor": "underline"}}`)
	space := json.RawMessage(`{"editor": {"tabWidth": 4}}`)
	got, err := Overlay(user, project, space)
	if err != nil {
		t.Fatal(err)
	}
	if got.Editor.TabWidth != 4 || got.Editor.Cursor != "underline" || !got.Editor.SoftWrap {
		t.Fatalf("overlay %+v", got.Editor)
	}
	if user.Editor.TabWidth != 8 {
		t.Fatal("Overlay changed its base")
	}
	if got, _ := Overlay(user); !Equal(got, user) {
		t.Fatal("no layers changed the settings")
	}
}

// Underlay takes the layers' keys back to the user's own values, keeps a
// key changed since, and drops one the user never set.
func TestUnderlayKeepsOnlyTheUsersOwn(t *testing.T) {
	t.Parallel()
	user := Settings{Editor: Editor{TabWidth: 8}}
	layer := json.RawMessage(`{"editor": {"tabWidth": 2, "cursor": "underline", "softWrap": true}}`)
	cfg, err := Overlay(user, layer)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Editor.SoftWrap = false // changed in the settings page: the user's
	cfg.Editor.HideLineNumbers = true
	got, err := Underlay(cfg, user, layer)
	if err != nil {
		t.Fatal(err)
	}
	want := Settings{Editor: Editor{TabWidth: 8, HideLineNumbers: true}}
	if !Equal(got, want) {
		t.Fatalf("underlay %+v, want %+v", got.Editor, want.Editor)
	}
}

func TestParseLayer(t *testing.T) {
	t.Parallel()
	got, err := ParseLayer([]byte("{\n // two\n \"editor\": {\"tabWidth\": 2,},\n}"))
	if err != nil || string(got) != `{"editor":{"tabWidth":2}}` {
		t.Fatalf("%s %v", got, err)
	}
	for _, bad := range []string{"[1]", "3", "{", "null"} {
		if _, err := ParseLayer([]byte(bad)); err == nil {
			t.Errorf("%s parsed", bad)
		}
	}
}
