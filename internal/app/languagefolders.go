package app

import (
	"context"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strconv"
	"slices"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/lang"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/workspace"
)

// The user's own languages are folders beside the settings file
// (languages/<name>/, internal/lang): read with the settings at start, and
// again when a file there changes, over the ones Penne has. They are the
// program's, so one window looks and every window takes them. A server
// named there is the user's own to run; a project has no such folder.

const (
	languagesFolder    = "languages"
	keyLanguagesFolder = "languagesFolder" // the row's button; key:n opens the nth problem
)

// languagesRead is the folder as read: the languages with it, what is wrong
// in it, and its files' stamps as they were before.
type languagesRead struct {
	dir     string
	langs   *lang.Set
	wrong   []lang.Problem
	stamps  map[string]workspace.FileStamp
	loaded  bool
	reading bool
}

// readLanguages reads the languages beside the settings file at p, off the
// loop.
func readLanguages(p string) languagesRead {
	r := languagesRead{dir: filepath.Join(filepath.Dir(p), languagesFolder), loaded: true}
	r.stamps = stampLanguages(r.dir) // before the read: a write after it is seen next time
	if r.stamps == nil {
		r.langs = lang.Builtin()
		return r
	}
	r.langs, r.wrong = syntax.ReadLanguages(r.dir)
	return r
}

// stampLanguages are the stamps of dir's folders and the files in them, nil
// for no dir.
func stampLanguages(dir string) map[string]workspace.FileStamp {
	folders, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	stamps := map[string]workspace.FileStamp{}
	for _, f := range folders {
		at := filepath.Join(dir, f.Name())
		stamps[f.Name()] = workspace.StatFile(at)
		files, err := os.ReadDir(at)
		if err != nil {
			continue // not a folder
		}
		for _, file := range files {
			stamps[f.Name()+"/"+file.Name()] = workspace.StatFile(filepath.Join(at, file.Name()))
		}
	}
	return stamps
}

// again is the languages read again when a file of the folder changed since r,
// else nothing (not loaded). Off the loop.
func (r languagesRead) again(p string) languagesRead {
	if !r.loaded || r.reading || maps.Equal(stampLanguages(r.dir), r.stamps) {
		return languagesRead{}
	}
	return readLanguages(p)
}

// checkLanguages looks at the folder now, not with the next look at the
// settings file (checkDisk).
func (s *State) checkLanguages(fx flatte.Effects[State]) {
	st := &s.settings
	p, was := st.path, st.languages
	if p == "" || !was.loaded || was.reading {
		return
	}
	st.languages.reading = true
	flatte.Go(fx, "languages.check",
		func(context.Context) (languagesRead, error) {
			return was.again(p), nil
		},
		func(s *State, r languagesRead, err error) {
			s.settings.languages.reading = false
			if err == nil && r.loaded {
				s.useLanguages(r, fx)
			}
		})
}

// languageFileSaved reads the folder at once when Penne's editor saved a
// file of it (path, on disk).
func (s *State) languageFileSaved(path string, fx flatte.Effects[State]) {
	if r := s.settings.languages; r.loaded {
		if rel, err := filepath.Rel(realPath(r.dir), realPath(path)); err == nil && !strings.HasPrefix(rel, "..") {
			s.checkLanguages(fx)
		}
	}
}

// useLanguages makes the languages read the program's, in every window.
func (s *State) useLanguages(r languagesRead, fx flatte.Effects[State]) {
	was := lang.Now()
	if r.langs != was {
		lang.Use(r.langs)
	}
	s.languagesChanged(was, r, fx)
	for _, w := range s.shared().each() {
		if w.s != s && w.s.settings.languages.loaded && w.s.settings.path == s.settings.path {
			w.s.languagesChanged(was, r, w.fx)
		}
	}
}

// languagesChanged is this window with the languages read: its files as they
// are said to be now, and the servers that are another now started again.
func (s *State) languagesChanged(was *lang.Set, r languagesRead, fx flatte.Effects[State]) {
	st := &s.settings
	r.reading = st.languages.reading
	st.languages = r
	if len(r.wrong) > 0 {
		s.notice = "A language file has an error: " + r.wrong[0].String()
	}
	if r.langs == was {
		return
	}
	if r.langs.Revision() != was.Revision() { // their text reads otherwise, whatever they are called
		for _, f := range s.files {
			if f.ready() {
				f.lang = ""
			}
		}
	}
	s.refreshLanguages(fx)
	for _, set := range []*lang.Set{was, r.langs} {
		for _, id := range slices.Concat(set.Names(), slices.DeleteFunc(set.Servers(), set.Has)) {
			a, b := was.For(id), r.langs.For(id)
			if !slices.Equal(a.AlsoServers, b.AlsoServers) || !reflect.DeepEqual(a.Server, b.Server) || !reflect.DeepEqual(a.ServerChoices, b.ServerChoices) || a.LanguageID != b.LanguageID {
				s.restartLanguage(id)
			}
		}
	}
}

// languageFolderSettings are the Languages group's rows on the user's own:
// the folder, and each thing wrong in it.
func (s *State) languageFolderSettings() []settingDef {
	r := s.settings.languages
	button := func(id, label string) func() layout.Node {
		return func() layout.Node {
			return layout.Button{NodeBase: layout.NodeBase{ID: setPrefix + id}, Label: label}
		}
	}
	const section = "Your languages"
	defs := []settingDef{{key: keyLanguagesFolder, group: "languages", section: section, name: "Languages folder",
		about: "A folder of files here adds a language, or changes one Penne has.", also: "add new language grammar syntax highlighting folds templates comments",
		control: button(keyLanguagesFolder+":show", "Reveal in Finder")}}
	for i, p := range r.wrong {
		defs = append(defs, settingDef{key: keyLanguagesFolder + ".wrong." + strconv.Itoa(i), group: "languages", section: section,
			name: problemPlace(p), about: sentence(p.Text), also: "languages folder error problem", control: button(keyLanguagesFolder+":"+strconv.Itoa(i), "Open")})
	}
	return defs
}

// problemPlace is where p is, for people.
func problemPlace(p lang.Problem) string {
	if p.Line == 0 {
		return p.File
	}
	return p.File + ", line " + strconv.Itoa(p.Line)
}

// languageFolderAction is a press on one of the rows' buttons.
func (s *State) languageFolderAction(option string, fx flatte.Effects[State]) {
	r := s.settings.languages
	if !r.loaded {
		return
	}
	if option == "show" {
		flatte.Go(fx, "languages.folder", func(context.Context) (struct{}, error) {
			return struct{}{}, os.MkdirAll(r.dir, 0o755) //nolint:gosec // no more private than the settings beside it
		}, func(s *State, _ struct{}, err error) {
			if err != nil {
				s.notice = "The languages folder was not made: " + err.Error()
				return
			}
			s.revealOnDisk(r.dir, fx)
		})
		return
	}
	i, err := strconv.Atoi(option)
	if err != nil || i < 0 || i >= len(r.wrong) {
		return
	}
	p := r.wrong[i]
	at := filepath.Join(r.dir, filepath.FromSlash(p.File))
	if path.Ext(p.File) == "" { // a folder
		s.revealOnDisk(at, fx)
		return
	}
	s.openAt(place{path: nameIn(s.root, at), line: max(p.Line, 1), col: 1}, fx)
}
