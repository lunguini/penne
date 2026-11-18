package term

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestHistoryGivesEachShellItsOwnFile(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HISTFILE", "")
	for _, c := range []struct {
		shell, env, file, global string
	}{
		{"/bin/zsh", "HISTFILE=" + filepath.Join(dir, "penne_1.zsh"), filepath.Join(dir, "penne_1.zsh"), filepath.Join(home, ".zsh_history")},
		{"-zsh", "HISTFILE=" + filepath.Join(dir, "penne_1.zsh"), filepath.Join(dir, "penne_1.zsh"), filepath.Join(home, ".zsh_history")},
		{"/usr/local/bin/bash", "HISTFILE=" + filepath.Join(dir, "penne_1.bash"), filepath.Join(dir, "penne_1.bash"), filepath.Join(home, ".bash_history")},
		{"/opt/homebrew/bin/fish", "fish_history=penne_1", filepath.Join(home, ".local/share/fish/penne_1_history"), filepath.Join(home, ".local/share/fish/fish_history")},
	} {
		h, ok := History(c.shell, "penne_1", dir)
		if !ok || !slices.Equal(h.Env, []string{c.env}) || h.File != c.file || h.Global != c.global {
			t.Errorf("%s: %+v %v, want env %q file %q global %q", c.shell, h, ok, c.env, c.file, c.global)
		}
	}
	if _, ok := History("/bin/sh", "penne_1", dir); ok {
		t.Error("sh has no history to keep")
	}
}

func TestSeedCopiesTheGlobalHistoryOnce(t *testing.T) {
	dir := t.TempDir()
	h := Hist{File: filepath.Join(dir, "sub", "mine"), Global: filepath.Join(dir, "global")}
	os.WriteFile(h.Global, []byte("ls\ncd x\n"), 0o600)
	if err := h.Seed(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(h.File); string(b) != "ls\ncd x\n" {
		t.Fatalf("seeded %q", b)
	}
	os.WriteFile(h.File, []byte("mine\n"), 0o600)
	if err := h.Seed(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(h.File); string(b) != "mine\n" {
		t.Fatalf("a second seed overwrote the terminal's own history: %q", b)
	}
	// No global history: nothing to seed, not an error.
	h2 := Hist{File: filepath.Join(dir, "other"), Global: filepath.Join(dir, "none")}
	if err := h2.Seed(); err != nil {
		t.Fatal(err)
	}
}
