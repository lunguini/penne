package term

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Hist is a terminal's own shell history: the environment that points the
// shell at it, its file, and the user's global history it starts from.
type Hist struct {
	Env    []string
	File   string
	Global string
}

// History is the history named name for shell (a path or argv[0]): zsh and
// bash keep it in dir (HISTFILE); fish keeps it in its own data folder
// (fish_history names it, so name must be letters, digits and _). ok is
// false for a shell whose history Penne does not know.
func History(shell, name, dir string) (h Hist, ok bool) {
	home, _ := os.UserHomeDir()
	switch strings.TrimPrefix(filepath.Base(shell), "-") {
	case "zsh":
		global := os.Getenv("HISTFILE")
		if global == "" {
			global = filepath.Join(home, ".zsh_history")
		}
		f := filepath.Join(dir, name+".zsh")
		return Hist{Env: []string{"HISTFILE=" + f}, File: f, Global: global}, true
	case "bash":
		f := filepath.Join(dir, name+".bash")
		return Hist{Env: []string{"HISTFILE=" + f}, File: f, Global: filepath.Join(home, ".bash_history")}, true
	case "fish":
		data := os.Getenv("XDG_DATA_HOME")
		if data == "" {
			data = filepath.Join(home, ".local", "share")
		}
		fish := filepath.Join(data, "fish")
		return Hist{Env: []string{"fish_history=" + name}, File: filepath.Join(fish, name+"_history"), Global: filepath.Join(fish, "fish_history")}, true
	}
	return Hist{}, false
}

// Seed starts a new history as a copy of the global one, so ↑ in a new
// terminal still finds the user's commands; an existing history is left
// alone.
func (h Hist) Seed() error {
	if _, err := os.Stat(h.File); err == nil {
		return nil
	}
	data, err := os.ReadFile(h.Global)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(h.File), 0o700); err != nil {
		return err
	}
	return os.WriteFile(h.File, data, 0o600)
}

// Remove deletes the history (its terminal was closed).
func (h Hist) Remove() error {
	err := os.Remove(h.File)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
