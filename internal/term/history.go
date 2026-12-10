package term

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/lunguini/penne/internal/workspace"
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
	if h.Seeded() {
		return nil
	}
	if _, err := os.Stat(h.Global); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return workspace.ReplaceAtomic(h.File, 0o600, 0o700, func(tmp string) error {
		// A copy-on-write clone where the file system has one (APFS): a
		// global history can be tens of MB, and a terminal starts on the loop.
		if cloneFile(h.Global, tmp) == nil {
			return nil
		}
		return copyFile(h.Global, tmp)
	})
}

// copyFile copies src to a new file dst, streamed.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// Seeded reports the history started: Seed has nothing to do.
func (h Hist) Seeded() bool {
	_, err := os.Stat(h.File)
	return err == nil
}

// Remove deletes the history (its terminal was closed).
func (h Hist) Remove() error {
	err := os.Remove(h.File)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
