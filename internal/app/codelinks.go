package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/term"
)

// Links in code: what the language server says leads somewhere (a style's
// @import, a class to its rule, an #include) and web addresses written out,
// in any file. ⌘-click and Go to Definition follow one. An import path that
// the server links to its documentation on the web still goes to the code it
// imports: that link is in the context menu.

const actOpenLink = "code.link"

// extrasDelay is how long after the last edit a file's links are asked for.
const extrasDelay = 500 * time.Millisecond

// extrasTries is how often a file is asked about when nothing answers, until
// its servers do or it is edited.
const extrasTries = 4

// codeLink is a link in bytes of its line.
type codeLink struct {
	line, from, to int
	target         string // a URL
	written        bool   // the text is the address
}

func (l codeLink) web() bool { return !strings.HasPrefix(l.target, "file:") }

// leads reports a link that a ⌘-click follows, and not one beside a name.
func (l codeLink) leads() bool { return l.written || !l.web() }

// codeExtras is what a server says of a whole document, of one version of
// its text: the links go as it is edited, until the next answer.
type codeExtras struct {
	asked   int32 // the version last asked about
	failed  int   // how often in a row the servers did not answer
	version uint64
	links   []codeLink
	colors  inlayHints // the swatches of its colors, which move with edits (swatches.go)
}

// extrasLater asks for the shown files' links and colors once their text has rested.
func (s *State) extrasLater(fx flatte.Effects[State]) {
	wanted := s.extrasWanted()
	if len(wanted) == 0 {
		s.extras.stop()
		return
	}
	s.extras.start(fx, "lsp.extras", extrasDelay, fmt.Sprint(wanted), func(s *State) {
		for _, w := range s.extrasWanted() {
			s.askExtras(w, fx)
		}
	})
}

// extrasWanted are the shown files not asked about at their version.
func (s *State) extrasWanted() []extrasWant {
	var out []extrasWant
	seen := map[*openFile]bool{}
	for i := range s.panes {
		v := s.paneView(i)
		if v.pane.terminal() != nil || !v.file.ready() {
			continue
		}
		f := v.file.openFile
		svc := s.servingService(f)
		if seen[f] || f.lspVersion == 0 || f.extras.asked == f.lspVersion {
			continue
		}
		if o := svc.offers(); !o.Links && (!o.Colors || !s.swatches()) {
			continue
		}
		seen[f] = true
		out = append(out, extrasWant{f, svc})
	}
	return out
}

type extrasWant struct {
	f   *openFile
	svc *languageService
}

func (w extrasWant) String() string { return w.f.path + "@" + strconv.Itoa(int(w.f.lspVersion)) }

func (s *State) askExtras(w extrasWant, fx flatte.Effects[State]) {
	f, service := w.f, w.svc.service
	f.extras.asked = f.lspVersion
	uri, asked, text, version := s.fileURI(f.path), f.lspVersion, f.doc.Text(), f.doc.Version()
	offers, swatches := w.svc.offers(), s.swatches()
	type answer struct {
		links       []codeLink
		colors      map[int]inlayLine
		noLinks, no error // of the links, of the colors
	}
	flatte.Latest(fx, "lsp.extras:"+f.path, func(ctx context.Context) (answer, error) {
		a := answer{noLinks: lsp.ErrNotOffered, no: lsp.ErrNotOffered}
		if offers.Colors && swatches {
			var colors []lsp.Color
			colors, a.no = service.Colors(ctx, uri, asked)
			a.colors = swatchLines(colors, text)
		}
		if offers.Links {
			var links []lsp.Link
			links, a.noLinks = service.Links(ctx, uri, asked)
			a.links = codeLinks(links, text)
		}
		return a, ctx.Err()
	}, func(s *State, a answer, err error) {
		if err != nil || s.files[f.path] != f || f.extras.asked != asked || f.doc.Version() != version {
			return
		}
		if gone := func(err error) bool { return err != nil && !errors.Is(err, lsp.ErrNotOffered) }; !gone(a.noLinks) && !gone(a.no) {
			f.extras.failed = 0
		} else if f.extras.failed++; f.extras.failed < extrasTries { // a server that just started may still be reading the project
			f.extras.asked = 0
			s.extrasLater(fx)
		}
		if a.noLinks == nil {
			f.extras.links, f.extras.version = a.links, version
		}
		if a.no == nil {
			f.extras.colors.lines = a.colors
		}
	})
}

// codeLinks are a server's links of text, those on one line.
func codeLinks(links []lsp.Link, text buffer.Text) []codeLink {
	var out []codeLink
	for _, l := range links {
		from, to := lsp.TextPos(text, l.Range.Start), lsp.TextPos(text, l.Range.End)
		if from.Line != to.Line || from.Col >= to.Col {
			continue
		}
		out = append(out, codeLink{line: from.Line, from: from.Col, to: to.Col, target: l.Target,
			written: strings.HasPrefix(text.Line(from.Line)[from.Col:to.Col], l.Target)})
	}
	return out
}

// codeLinkAt is the link at p in f.
func codeLinkAt(f *openFile, p buffer.Pos) (codeLink, bool) {
	if !f.ready() || p.Line >= f.doc.Lines() {
		return codeLink{}, false
	}
	if f.extras.version == f.doc.Version() {
		for _, l := range f.extras.links {
			if l.line == p.Line && p.Col >= l.from && p.Col < l.to {
				return l, true
			}
		}
	}
	line := f.doc.Line(p.Line)
	if len(line) > largeLineChars {
		return codeLink{}, false
	}
	u, from, to := term.URLIn(line, p.Col)
	return codeLink{line: p.Line, from: from, to: to, target: u, written: true}, u != ""
}

// placeInLink is the line and column (from 1, in UTF-16) that a file link's
// fragment names: L9,1-L9,6 or 9,1.
var placeInLink = regexp.MustCompile(`^L?(\d+)(?:,(\d+))?`)

// openCodeLink follows a link: the web in the browser, a file in a tab.
func (s *State) openCodeLink(target string, fx flatte.Effects[State]) {
	u, err := url.Parse(target)
	switch {
	case err == nil && (u.Scheme == "http" || u.Scheme == "https"):
		s.openURL(target, fx)
		return
	case err != nil || u.Scheme != "file":
		s.notice = "Cannot open " + target
		return
	}
	p := s.linkPlace(target)
	if fi, err := os.Stat(onDisk(s.root, p.path)); err != nil || fi.IsDir() {
		s.notice = "No file " + s.navigationLabel(p.path)
		return
	}
	s.openAt(p, fx)
}

// linkPlace is where a file link leads.
func (s *State) linkPlace(target string) place {
	file, fragment, _ := strings.Cut(target, "#")
	p := place{path: filepath.ToSlash(s.uriPath(file)), onDisk: true, utf16: true}
	if text, err := url.PathUnescape(fragment); err == nil {
		if m := placeInLink.FindStringSubmatch(text); m != nil {
			p.line, _ = strconv.Atoi(m[1])
			p.col, _ = strconv.Atoi(m[2])
			p.line, p.col = max(p.line, 1), max(p.col, 1)
		}
	}
	return p
}

// linkSays is what resting on a link says: the file it leads to, as the
// address of a web link is there to read.
func (s *State) linkSays(l codeLink) string {
	if l.web() {
		return ""
	}
	p := s.linkPlace(l.target)
	says := s.navigationLabel(p.path)
	if p.line > 0 {
		says += ":" + strconv.Itoa(p.line)
	}
	return says
}

// codeLinkItems are the context menu's items for the link at p.
func (s *State) codeLinkItems(f *openFile, p buffer.Pos) []flatte.MenuItem {
	l, ok := codeLinkAt(f, p)
	if !ok {
		return nil
	}
	if !l.web() {
		return []flatte.MenuItem{action(actOpenLink, l.target, "Open "+s.linkSays(l)), menuSep}
	}
	return []flatte.MenuItem{action(actOpenLink, l.target, "Open "+l.target), action(actCopy, l.target, "Copy "+l.target), menuSep}
}
