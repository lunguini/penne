package app

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"unicode"
	"unicode/utf8"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/restore"
)

func validBookmarkMnemonic(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z'
}

func (s *State) bookmarkMenuItems() []flatte.MenuItem {
	item := func(id, label string, enabled bool) flatte.MenuItem {
		it := s.commandItem(id)
		it.Label = label
		if chord := s.chord(id); chord != "" && len(it.Keys) == 0 {
			it.Label += "  " + chord
		}
		it.Disabled = !enabled
		return it
	}
	items := []flatte.MenuItem{
		item(mBookmarkMnemonic, "Toggle Mnemonic Bookmark…", s.canEditMenu(mBookmarkMnemonic)),
		item(mShowBookmarks, "Show Bookmarks…", len(s.bookmarks) > 0),
		{Separator: true},
	}
	ids := [...]string{
		mGoToBookmark0, mGoToBookmark1, mGoToBookmark2, mGoToBookmark3, mGoToBookmark4,
		mGoToBookmark5, mGoToBookmark6, mGoToBookmark7, mGoToBookmark8, mGoToBookmark9,
	}
	for i, id := range ids {
		items = append(items, item(id, "Go to Bookmark "+string(rune('0'+i)), s.hasBookmark(string(rune('0'+i)))))
	}
	return items
}

func (s *State) hasBookmark(key string) bool {
	return slices.ContainsFunc(s.bookmarks, func(b restore.Bookmark) bool { return b.Key == key })
}

func (s *State) bookmarkGlyph(path string, line int) string {
	anonymous := false
	for _, bookmark := range s.bookmarks {
		if bookmark.Path == path && bookmark.Line == line {
			if bookmark.Key != "" {
				return bookmark.Key
			}
			anonymous = true
		}
	}
	if anonymous {
		return "●"
	}
	return ""
}

func (s *State) toggleBookmark() {
	f := s.currentFile()
	if !f.ready() || s.focused() != PaneEditor {
		return
	}
	line := f.doc.Cursor().Line
	for i, bookmark := range s.bookmarks {
		if bookmark.Path == f.path && bookmark.Line == line && bookmark.Key == "" {
			s.bookmarks = slices.Delete(s.bookmarks, i, i+1)
			return
		}
	}
	s.bookmarks = append(s.bookmarks, restore.Bookmark{Path: f.path, Line: line})
}

func (s *State) openBookmarkPicker() {
	f := s.currentFile()
	if !f.ready() || s.focused() != PaneEditor {
		return
	}
	s.closeQuickFix()
	s.closeCompletion()
	s.closeDocInfo()
	s.closeOverlay()
	s.closeNavigation()
	cur := f.doc.Cursor()
	keys := make([]string, 0, 36)
	for r := '0'; r <= '9'; r++ {
		keys = append(keys, string(r))
	}
	for r := 'A'; r <= 'Z'; r++ {
		keys = append(keys, string(r))
	}
	targets := make([]navigationTarget, len(keys))
	cursor, firstUnused, current := 0, -1, false
	for i, key := range keys {
		targets[i] = navigationTarget{bookmark: key, text: "Available"}
		if b, ok := s.bookmarkForKey(key); ok {
			targets[i].text = s.navigationLabel(b.Path) + ":" + strconv.Itoa(b.Line+1)
			if b.Path == f.path && b.Line == cur.Line {
				cursor = i
				current = true
			}
		} else if firstUnused < 0 {
			firstUnused = i
		}
	}
	if !current && firstUnused >= 0 {
		cursor = firstUnused
	}
	s.openNavigationPopup(navigationBookmarkKeys, cur, targets, len(targets), false)
	s.navigation.cursor = cursor
	s.navigation.reveal(cursor, s.navigationRows())
}

func (s *State) bookmarkForKey(key string) (restore.Bookmark, bool) {
	for _, bookmark := range s.bookmarks {
		if bookmark.Key == key {
			return bookmark, true
		}
	}
	return restore.Bookmark{}, false
}

func (s *State) setMnemonicBookmark(key string) {
	f := s.currentFile()
	if !f.ready() || s.focused() != PaneEditor || len(key) != 1 {
		s.closeNavigation()
		return
	}
	r, _ := utf8.DecodeRuneInString(key)
	if !validBookmarkMnemonic(r) {
		s.closeNavigation()
		return
	}
	key = string(unicode.ToUpper(r))
	cur := f.doc.Cursor()
	for i, bookmark := range s.bookmarks {
		if bookmark.Key != key {
			continue
		}
		if bookmark.Path == f.path && bookmark.Line == cur.Line {
			s.bookmarks = slices.Delete(s.bookmarks, i, i+1)
		} else {
			s.bookmarks[i].Path, s.bookmarks[i].Line = f.path, cur.Line
		}
		s.closeNavigation()
		return
	}
	s.bookmarks = append(s.bookmarks, restore.Bookmark{Path: f.path, Line: cur.Line, Key: key})
	s.closeNavigation()
}

func (s *State) goToBookmark(key rune, fx flatte.Effects[State]) {
	for _, bookmark := range s.bookmarks {
		if bookmark.Key == string(key) {
			s.closeQuickFix()
			s.closeCompletion()
			s.openNavigationTarget(navigationTarget{path: bookmark.Path, line: bookmark.Line}, fx)
			return
		}
	}
	s.notice = "No bookmark " + string(key)
}

func (s *State) shiftBookmarks(f *openFile, c editor.TextChange) {
	s.moveBookmarks(f.path, c.Hunks, f.doc.Lines())
}

// tellBookmarks tells of the files with a bookmark.
func (s *State) tellBookmarks(tell func(path string)) {
	for _, b := range s.bookmarks {
		tell(b.Path)
	}
}

// moveBookmarks is shiftBookmarks for the file at path, of so many lines
// now, open or not.
func (s *State) moveBookmarks(path string, hs editor.Hunks, lines int) {
	for i := range s.bookmarks {
		if b := &s.bookmarks[i]; b.Path == path {
			at, _ := hs.At(b.Line)
			b.Line = min(at, lines-1)
		}
	}
}

func (s *State) showBookmarks(fx flatte.Effects[State]) {
	if len(s.bookmarks) == 0 {
		s.notice = "No bookmarks"
		return
	}
	s.closeQuickFix()
	s.closeCompletion()
	s.closeDocInfo()
	s.closeOverlay()
	s.closeNavigation()
	seq, root := s.navigationSeq, s.rootAbs()
	bookmarks := slices.Clone(s.bookmarks)
	slices.SortFunc(bookmarks, func(a, b restore.Bookmark) int {
		switch {
		case a.Path < b.Path:
			return -1
		case a.Path > b.Path:
			return 1
		case a.Line < b.Line:
			return -1
		case a.Line > b.Line:
			return 1
		case a.Key < b.Key:
			return -1
		case a.Key > b.Key:
			return 1
		}
		return 0
	})
	sources := s.navigationSources()
	flatte.Latest(fx, "navigation.bookmarks", func(ctx context.Context) ([]navigationTarget, error) {
		return bookmarkTargets(ctx, root, bookmarks, sources), nil
	}, func(s *State, targets []navigationTarget, err error) {
		if s.rootAbs() != root || s.navigationSeq != seq {
			return
		}
		if err != nil {
			s.notice = "Could not read bookmarks: " + err.Error()
			return
		}
		if len(targets) == 0 {
			s.notice = "No bookmarks"
			return
		}
		s.openNavigationPopup(navigationBookmarks, s.navigationAnchor(), targets, len(targets), false)
	})
}

func bookmarkTargets(ctx context.Context, root string, bookmarks []restore.Bookmark, sources map[string]buffer.Text) []navigationTarget {
	targets := make([]navigationTarget, len(bookmarks))
	byFile := map[string][]int{}
	raw := make([]rawNavigationTarget, len(bookmarks))
	for i, bookmark := range bookmarks {
		absolute := bookmark.Path
		if !filepath.IsAbs(absolute) {
			absolute = filepath.Join(root, filepath.FromSlash(absolute))
		}
		absolute = filepath.Clean(absolute)
		raw[i] = rawNavigationTarget{path: bookmark.Path, line: bookmark.Line}
		targets[i] = navigationTarget{path: bookmark.Path, line: bookmark.Line, bookmark: bookmark.Key}
		byFile[absolute] = append(byFile[absolute], i)
	}
	for _, absolute := range slices.Sorted(maps.Keys(byFile)) {
		if ctx.Err() != nil {
			return nil
		}
		indexes := byFile[absolute]
		text, open := sources[absolute]
		var lines map[int]string
		if !open {
			wanted := make([]rawNavigationTarget, len(indexes))
			for j, i := range indexes {
				wanted[j] = raw[i]
			}
			lines = readNavigationLines(ctx, absolute, wanted)
		}
		for _, i := range indexes {
			if open {
				if raw[i].line >= 0 && raw[i].line < text.Lines() {
					targets[i].text = text.Line(raw[i].line)
				}
			} else {
				targets[i].text = lines[raw[i].line]
			}
		}
	}
	return targets
}

func (s *State) removeBookmarkPopupRow() {
	n := s.navigation
	if n == nil || n.kind != navigationBookmarks || n.cursor < 0 || n.cursor >= len(n.targets) {
		return
	}
	target := n.targets[n.cursor]
	for i, bookmark := range s.bookmarks {
		if bookmark.Path == target.path && bookmark.Line == target.line && bookmark.Key == target.bookmark {
			s.bookmarks = slices.Delete(s.bookmarks, i, i+1)
			break
		}
	}
	n.targets = slices.Delete(n.targets, n.cursor, n.cursor+1)
	if len(n.targets) == 0 {
		s.closeNavigation()
		s.notice = "No bookmarks"
		return
	}
	n.total = len(n.targets)
	n.rows = n.rows[:0]
	for i := range n.targets {
		n.rows = append(n.rows, navigationRow{target: i})
	}
	n.cursor = min(n.cursor, len(n.targets)-1)
	n.top = min(n.top, max(0, len(n.rows)-s.navigationRows()))
}
