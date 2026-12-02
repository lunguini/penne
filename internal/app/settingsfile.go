package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/workspace"
)

// The settings file is the user's as much as Penne's: they edit it by
// hand, or in Penne. So a change made on the Settings page is merged onto
// the file as it is when it is written (config.Merge: the change wins for
// its own keys, the file for every other), and the file is watched: an
// edit to it applies at once. A file Penne could not write back without
// a loss (it does not parse, or has comments) is never written; the
// change holds until Penne quits, and the page says so.

// settingsRead is the settings file as read: its settings (the defaults
// when it is missing or bad), its stamp, and whether it does not parse
// (bad) or has comments. same: its stamp had not changed, and it was not
// read.
type settingsRead struct {
	cfg      config.Settings
	stamp    workspace.FileStamp
	bad      error
	comments bool
	same     bool
}

// readSettingsFile reads the settings file at p, off the loop.
func readSettingsFile(p string) (settingsRead, error) {
	stamp := workspace.StatFile(p) // before the read: a write after it is seen next time
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return settingsRead{stamp: stamp}, nil
	}
	if err != nil {
		return settingsRead{}, err
	}
	c, comments, perr := config.Parse(b)
	return settingsRead{cfg: c, stamp: stamp, bad: perr, comments: comments}, nil
}

// Why the file is not written, as the page's foot says it.
const (
	settingsBadFile      = "Not saved: the file has an error"
	settingsCommentsFile = "Not saved: the file has comments"
)

// unwritable is why the file read cannot be written ("": it can).
func (r settingsRead) unwritable() string {
	switch {
	case r.bad != nil:
		return settingsBadFile
	case r.comments:
		return settingsCommentsFile
	}
	return ""
}

// errSettingsUnwritable is a save that did not write the file, and why.
type errSettingsUnwritable struct{ r settingsRead }

func (e errSettingsUnwritable) Error() string { return e.r.unwritable() }

// unsavedNotice says a change was not written, and what to do.
func (r settingsRead) unsavedNotice() string {
	if r.bad != nil {
		return "settings.json has an error, so it is not written over: this change lasts until Penne quits (fix it with Open settings.json in Settings): " + r.bad.Error()
	}
	return "settings.json has comments, which Penne would not keep, so it is not rewritten: this change lasts until Penne quits (add it with Open settings.json in Settings)"
}

// settingsSaved is a save's outcome: the settings the file now has, and
// its stamp.
type settingsSaved struct {
	cfg   config.Settings
	stamp workspace.FileStamp
}

// saveSettings writes the settings off the loop, merged onto the file as
// it is then.
func (s *State) saveSettings(fx flatte.Effects[State]) {
	st := &s.settings
	mine, err := config.Clone(st.cfg) // a copy the loop does not touch
	if err != nil {
		s.notice = "Settings not saved: " + err.Error()
		return
	}
	base := st.disk
	path := s.deps.configPath
	ticket := writes.ticket()
	st.saves++
	flatte.Go(fx, "settings.save",
		func(context.Context) (settingsSaved, error) {
			p, err := path()
			if err != nil {
				return settingsSaved{}, err
			}
			var out settingsSaved
			return out, writes.write(p, ticket, func() error {
				r, err := readSettingsFile(p)
				if err != nil {
					return err
				}
				if r.unwritable() != "" {
					return errSettingsUnwritable{r}
				}
				merged, err := config.Merge(base, mine, r.cfg)
				if err != nil {
					return err
				}
				out = settingsSaved{cfg: merged, stamp: r.stamp}
				if r.stamp.Exists && config.Equal(merged, r.cfg) {
					return nil // the file has it already
				}
				if err := config.Save(p, merged); err != nil {
					return err
				}
				out.stamp = workspace.StatFile(p)
				return nil
			})
		},
		func(s *State, out settingsSaved, err error) {
			st := &s.settings
			st.saves--
			var unwritable errSettingsUnwritable
			switch {
			case errors.As(err, &unwritable):
				st.fileErr = unwritable.r.unwritable()
				s.notice = unwritable.r.unsavedNotice()
				return
			case err != nil:
				s.notice = "Settings not saved: " + err.Error()
				return
			}
			st.fileErr = ""
			st.disk, st.stamp = out.cfg, out.stamp
			if config.Equal(st.cfg, mine) && !config.Equal(mine, out.cfg) { // not changed again meanwhile: take the file's
				s.useSettings(out.cfg, fx)
			}
		})
}

// watchSettings applies the settings file's changes, made by hand or in
// Penne's editor, as they are made.
func (s *State) watchSettings(fx flatte.Effects[State]) {
	_ = flatte.Every(fx, "settings.watch", checkEvery, func(s *State, _ time.Time) { s.checkSettingsFile(fx) })
}

// checkSettingsFile reads the settings file again if it changed since it
// was last read or written, off the loop.
func (s *State) checkSettingsFile(fx flatte.Effects[State]) {
	st := &s.settings
	p, prev := st.path, st.stamp
	if p == "" || !st.loaded || st.checking || st.saves > 0 {
		return
	}
	st.checking = true
	flatte.Go(fx, "settings.check",
		func(context.Context) (settingsRead, error) {
			if workspace.StatFile(p) == prev {
				return settingsRead{same: true}, nil
			}
			return readSettingsFile(p)
		},
		func(s *State, r settingsRead, err error) {
			st := &s.settings
			st.checking = false
			if err != nil || r.same || st.saves > 0 || st.stamp != prev {
				return // a save's own write, or one on its way, is not a change
			}
			s.settingsFileChanged(r, fx)
		})
}

// settingsFileChanged applies the file read again: the settings changed
// in Penne and not written stay on top of it.
func (s *State) settingsFileChanged(r settingsRead, fx flatte.Effects[State]) {
	st := &s.settings
	st.stamp = r.stamp
	if r.bad != nil {
		st.fileErr = settingsBadFile
		s.notice = "settings.json has an error, so it is not applied: " + r.bad.Error()
		return
	}
	merged, err := config.Merge(st.disk, st.cfg, r.cfg)
	if err != nil {
		s.notice = "settings.json not applied: " + err.Error()
		return
	}
	st.disk, st.fileErr = r.cfg, r.unwritable()
	if !config.Equal(merged, st.cfg) {
		s.useSettings(merged, fx)
	}
}

// settingsFileSaved applies the settings file at once when Penne's editor
// saved it (path, on disk).
func (s *State) settingsFileSaved(path string, fx flatte.Effects[State]) {
	if p := s.settings.path; p != "" && realPath(path) == realPath(p) {
		s.checkSettingsFile(fx)
	}
}

// useSettings makes c the settings, with what follows from them: the
// languages, and the fonts they name.
func (s *State) useSettings(c config.Settings, fx flatte.Effects[State]) {
	s.applySettings(c)
	s.refreshLanguages(fx)
	if c.Appearance.Font != "" || c.Appearance.CodeFont != "" || c.Terminal.Font != "" {
		s.loadFonts(fx) // the window falls back for a missing family
	}
}
