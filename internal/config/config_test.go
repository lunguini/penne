package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDefaultsAndRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Penne", "settings.json")
	s, err := Load(path)
	if err != nil || !reflect.DeepEqual(s, Settings{}) {
		t.Fatalf("missing file: %+v %v", s, err)
	}
	if s.Terminal.ScrollbackLines() != DefaultScrollback || s.Agents.AgentCommand() != "claude" {
		t.Fatal("defaults")
	}
	s.Agents.Worktree, s.Agents.Command, s.Terminal.Scrollback, s.Editor.SpacesForTab = true, "codex", 500, true
	s.LanguageExtensions = map[string]string{".foo": "python", ".txt": "plain"}
	if err := Save(path, s); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil || !reflect.DeepEqual(got, s) {
		t.Fatalf("round trip %+v %v", got, err)
	}
	// Only what differs from the defaults is written.
	if err := Save(path, Settings{Agents: Agents{Worktree: true}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if string(b) != "{\n  \"agents\": {\n    \"worktree\": true\n  }\n}\n" {
		t.Fatalf("file %q", b)
	}
}

func TestLanguageExtensionsCanBeRemoved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s := Settings{LanguageExtensions: map[string]string{".foo": "python"}}
	if err := Save(path, s); err != nil {
		t.Fatal(err)
	}
	s.LanguageExtensions = nil
	if err := Save(path, s); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil || len(got.LanguageExtensions) != 0 {
		t.Fatalf("removed extension override = %v, %v", got.LanguageExtensions, err)
	}
}

func TestBadFileIsAnErrorWithDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(path, []byte(`{"agents": {"worktree": "yes"}}`), 0o644)
	s, err := Load(path)
	if err == nil || !reflect.DeepEqual(s, Settings{}) {
		t.Fatalf("bad file: %+v %v", s, err)
	}
}
