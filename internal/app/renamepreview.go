package app

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/workspace"
)

const (
	idRenamePreview       = "rename.preview"
	idRenamePreviewApply  = "rename.preview.apply"
	idRenamePreviewCancel = "rename.preview.cancel"
	renamePreviewRows     = 10
	renameFileRowPrefix   = "rename.preview.file:"
	renameFileCheckPrefix = "rename.preview.file.check:"
	renameOccRowPrefix    = "rename.preview.occ:"
	renameOccCheckPrefix  = "rename.preview.occ.check:"
)

type renamePreviewState struct {
	open          bool
	root          string
	pane          int
	origin        *openFile
	originVersion uint64
	oldName       string
	newName       string
	files         []renamePreviewFile
	rows          []renamePreviewRow
	listScroll
}

type renamePreviewFile struct {
	edit        lsp.FileEdit
	path        string
	open        *openFile
	version     uint64
	disk        bool
	diskVersion workspace.Version
	diskTarget  workspace.FileTarget
	occurrences []renamePreviewOccurrence
}

type renamePreviewOccurrence struct {
	edit     lsp.TextEdit
	line     int
	from     buffer.Pos
	to       buffer.Pos
	oldLine  string
	newLine  string
	included bool
}

type renamePreviewRow struct {
	file       int
	occurrence int // -1 is the file checkbox row
}

type renamePreviewInput struct {
	edit    lsp.FileEdit
	path    string
	disk    string
	open    *openFile
	version uint64
	text    buffer.Text
}

type renamePreviewRead struct {
	file        renamePreviewFile
	text        buffer.Text
	diskVersion workspace.Version
	diskTarget  workspace.FileTarget
}

func (s *State) previewRename(edit lsp.WorkspaceEdit, current string) bool {
	switch s.settings.cfg.Editor.PreviewRename {
	case config.RenamePreviewAlways:
		return true
	case config.RenamePreviewNever:
		return false
	}
	current = filepath.Clean(current)
	for _, file := range edit.Files {
		if filepath.Clean(s.uriPath(file.URI)) != current {
			return true
		}
	}
	return false
}

func (s *State) prepareRenamePreview(edit lsp.WorkspaceEdit, origin *openFile, version uint64, oldName, newName string, fx flatte.Effects[State]) {
	s.closeRenamePreview()
	s.closeQuickFix()
	s.closeCompletion()
	s.closeDocInfo()
	s.closeOverlay()
	root, pane := s.rootAbs(), s.pane
	inputs := make([]renamePreviewInput, 0, len(edit.Files))
	for _, file := range edit.Files {
		path := s.uriPath(file.URI)
		if open := s.files[path]; open != nil {
			if !open.ready() {
				s.notice = "Rename preview could not read " + s.tabName(path)
				return
			}
			inputs = append(inputs, renamePreviewInput{edit: file, path: path, open: open, version: open.doc.Version(), text: open.doc.Text()})
			continue
		}
		inputs = append(inputs, renamePreviewInput{edit: file, path: path, disk: onDisk(s.root, path)})
	}
	flatte.Latest(fx, "edit.rename.preview", func(ctx context.Context) ([]renamePreviewRead, error) {
		reads := make([]renamePreviewRead, len(inputs))
		for i, input := range inputs {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			reads[i].file = renamePreviewFile{edit: input.edit, path: input.path, open: input.open, version: input.version}
			if input.open != nil {
				reads[i].text = input.text
			} else {
				file, err := workspace.ReadPath(input.disk)
				if err != nil {
					return nil, err
				}
				reads[i].text = buffer.NewFile(file.Lines, file.CRLF, file.FinalNewline, file.AlternateEndings)
				reads[i].file.disk, reads[i].diskVersion, reads[i].diskTarget = true, file.Version, file.Target
			}
			reads[i].file.occurrences = renameOccurrences(reads[i].text, input.edit.Edits)
		}
		return reads, nil
	}, func(s *State, reads []renamePreviewRead, err error) {
		if s.rootAbs() != root || s.pane != pane || s.files[origin.path] != origin || origin.doc.Version() != version {
			return
		}
		if err != nil {
			s.notice = "Could not prepare rename preview: " + err.Error()
			return
		}
		files := make([]renamePreviewFile, len(reads))
		var rows []renamePreviewRow
		for i, read := range reads {
			file := read.file
			file.diskVersion, file.diskTarget = read.diskVersion, read.diskTarget
			if file.open != nil {
				if s.files[file.path] != file.open || file.open.doc.Version() != file.version {
					s.notice = "Rename preview is stale: " + s.tabName(file.path) + " changed"
					return
				}
			} else if s.files[file.path] != nil {
				s.notice = "Rename preview is stale: " + s.tabName(file.path) + " opened"
				return
			}
			files[i] = file
			rows = append(rows, renamePreviewRow{file: i, occurrence: -1})
			for j := range file.occurrences {
				rows = append(rows, renamePreviewRow{file: i, occurrence: j})
			}
		}
		s.renamePreview = &renamePreviewState{
			open: true, root: root, pane: pane, origin: origin, originVersion: version,
			oldName: oldName, newName: newName, files: files, rows: rows,
		}
	})
}

func renameOccurrences(text buffer.Text, edits []lsp.TextEdit) []renamePreviewOccurrence {
	out := make([]renamePreviewOccurrence, len(edits))
	for i, edit := range edits {
		from, to := lsp.TextPos(text, edit.Range.Start), lsp.TextPos(text, edit.Range.End)
		changed, _ := text.Replace(from, to, edit.NewText)
		oldLine := text.Line(from.Line)
		newLine := changed.Line(min(from.Line, changed.Lines()-1))
		out[i] = renamePreviewOccurrence{edit: edit, line: from.Line, from: from, to: to, oldLine: oldLine, newLine: newLine, included: true}
	}
	return out
}

func (s *State) closeRenamePreview() { s.renamePreview = nil }

func (p *renamePreviewState) fileIncluded(i int) bool {
	if i < 0 || i >= len(p.files) || len(p.files[i].occurrences) == 0 {
		return false
	}
	return !slices.ContainsFunc(p.files[i].occurrences, func(o renamePreviewOccurrence) bool { return !o.included })
}

func renameFileRowID(i int) string   { return renameFileRowPrefix + strconv.Itoa(i) }
func renameFileCheckID(i int) string { return renameFileCheckPrefix + strconv.Itoa(i) }
func renameOccurrenceRowID(f, o int) string {
	return renameOccRowPrefix + strconv.Itoa(f) + ":" + strconv.Itoa(o)
}
func renameOccurrenceCheckID(f, o int) string {
	return renameOccCheckPrefix + strconv.Itoa(f) + ":" + strconv.Itoa(o)
}

func (s *State) renamePreviewView(frameW int) []layout.Node {
	p := s.renamePreview
	if p == nil || !p.open || len(p.rows) == 0 {
		return nil
	}
	anchor, over := "", false
	if p.pane >= 0 && p.pane < len(s.panes) {
		anchor, over = s.paneView(p.pane).id(idEditorBody), true
	}
	end := min(p.top+renamePreviewRows, len(p.rows))
	rows := make([]kit.ListRow, 0, end-p.top)
	for i := p.top; i < end; i++ {
		rows = append(rows, s.renamePreviewRow(i, p.rows[i]))
	}
	header := []layout.Node{
		layout.Label{Runs: []layout.Run{
			{Text: "Rename", Style: layout.TextStyle{Role: layout.TextStrong}},
			{Text: " "},
			{Text: p.oldName, Style: layout.TextStyle{Role: layout.TextCode}},
			{Text: " → ", Style: layout.TextStyle{Role: layout.TextSubtle}},
			{Text: p.newName, Style: layout.TextStyle{Role: layout.TextCode}},
		}, Truncate: true},
		layout.NewSpacer(),
		layout.Button{NodeBase: layout.NodeBase{ID: idRenamePreviewApply}, Label: "Apply", Default: true},
		layout.Button{NodeBase: layout.NodeBase{ID: idRenamePreviewCancel}, Label: "Cancel", Plain: true},
	}
	footer := "↵ Apply · Esc Cancel · Space Toggle"
	width := panelWidth(frameW, true, 48, 360) // a bound in points, which a terminal does not have
	panel := kit.Popover{ID: idRenamePreview, Anchor: anchor, Over: over, Width: width, Header: header,
		Rows: rows, ListRows: min(renamePreviewRows, len(p.rows)), Footer: footer}.Layout()
	return []layout.Node{panel}
}

func (s *State) renamePreviewRow(index int, row renamePreviewRow) kit.ListRow {
	p := s.renamePreview
	file := p.files[row.file]
	selected := index == p.cursor
	if row.occurrence < 0 {
		count := strconv.Itoa(len(file.occurrences)) + " " + pluralWord(len(file.occurrences), "change", "changes")
		toggle := layout.Toggle{NodeBase: layout.NodeBase{ID: renameFileCheckID(row.file)}, Kind: layout.ToggleCheckbox, Checked: p.fileIncluded(row.file)}
		path := s.navigationLabel(file.path)
		name, folder := filepath.Base(path), filepath.ToSlash(filepath.Dir(path))
		runs := []layout.Run{{Text: name}}
		if folder != "." {
			runs = append(runs, layout.Run{Text: "  " + folder + "/", Style: layout.TextStyle{Role: layout.TextMeta}})
		}
		return kit.ListRow{ID: renameFileRowID(row.file), Leading: []layout.Node{toggle}, Runs: runs,
			Meta: count, Selected: selected, Active: true, Strong: true, Tooltip: path}
	}
	occurrence := file.occurrences[row.occurrence]
	toggle := layout.Toggle{NodeBase: layout.NodeBase{ID: renameOccurrenceCheckID(row.file, row.occurrence)}, Kind: layout.ToggleCheckbox, Checked: occurrence.included}
	trimmed := strings.TrimLeft(occurrence.oldLine, " \t")
	indent := len(occurrence.oldLine) - len(trimmed)
	start := min(max(occurrence.from.Col-indent, 0), len(trimmed))
	end := min(max(occurrence.to.Col-indent, start), len(trimmed))
	runs := []layout.Run{{Text: "L" + strconv.Itoa(occurrence.line+1) + "  ", Style: layout.TextStyle{Role: layout.TextMeta}}}
	if prefix := trimmed[:start]; prefix != "" {
		runs = append(runs, layout.Run{Text: prefix})
	}
	if old := trimmed[start:end]; old != "" {
		runs = append(runs, layout.Run{Text: old, Style: layout.TextStyle{Color: layout.ColorDanger, Strikethrough: true}})
	}
	if replacement := occurrence.edit.NewText; replacement != "" {
		runs = append(runs, layout.Run{Text: replacement, Style: layout.TextStyle{Color: layout.ColorSuccess}})
	}
	if suffix := trimmed[end:]; suffix != "" {
		runs = append(runs, layout.Run{Text: suffix})
	}
	return kit.ListRow{ID: renameOccurrenceRowID(row.file, row.occurrence), Leading: []layout.Node{toggle}, Runs: runs, Code: true,
		Tooltip: occurrence.oldLine + " → " + occurrence.newLine, Selected: selected, Active: true}
}

func (s *State) renamePreviewKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	p := s.renamePreview
	if p == nil {
		return
	}
	switch {
	case k.Key == flatte.KeyEscape && k.Mod == 0:
		s.closeRenamePreview()
	case k.Key == flatte.KeyEnter && k.Mod == 0:
		s.applyRenamePreview(fx)
	case k.Key == flatte.KeyUp && k.Mod == 0:
		p.move(-1, len(p.rows))
		p.reveal(p.cursor, renamePreviewRows)
	case k.Key == flatte.KeyDown && k.Mod == 0:
		p.move(1, len(p.rows))
		p.reveal(p.cursor, renamePreviewRows)
	case k.Key == flatte.KeyHome && k.Mod == 0, k.Key == flatte.KeyPageUp && k.Mod == 0:
		p.move(-len(p.rows), len(p.rows))
		p.reveal(p.cursor, renamePreviewRows)
	case k.Key == flatte.KeyEnd && k.Mod == 0, k.Key == flatte.KeyPageDown && k.Mod == 0:
		p.move(len(p.rows), len(p.rows))
		p.reveal(p.cursor, renamePreviewRows)
	case k.Key == flatte.KeyDelete && k.Mod == 0:
		s.excludeRenamePreviewSelection()
	case k.Key == flatte.KeyCharacter && k.Rune == ' ' && k.Mod == 0:
		s.toggleRenamePreviewSelection()
	default:
		s.closeRenamePreview()
		return
	}
}

func (s *State) renamePreviewMouse(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	p := s.renamePreview
	if p == nil || !p.open || m.Action != flatte.MousePress {
		return false
	}
	switch m.Target {
	case idRenamePreviewApply:
		s.applyRenamePreview(fx)
		return true
	case idRenamePreviewCancel:
		s.closeRenamePreview()
		return true
	}
	if m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown {
		if m.Target == idRenamePreview || strings.HasPrefix(m.Target, renameFileRowPrefix) || strings.HasPrefix(m.Target, renameOccRowPrefix) {
			p.wheel(m, len(p.rows), renamePreviewRows)
			return true
		}
	}
	for i, row := range p.rows {
		switch {
		case m.Target == renameFileRowID(row.file) || m.Target == renameFileCheckID(row.file):
			p.cursor = i
			if row.occurrence < 0 {
				s.toggleRenamePreviewFile(row.file)
			}
			return true
		case row.occurrence >= 0 && (m.Target == renameOccurrenceRowID(row.file, row.occurrence) || m.Target == renameOccurrenceCheckID(row.file, row.occurrence)):
			p.cursor = i
			s.toggleRenamePreviewOccurrence(row.file, row.occurrence)
			return true
		}
	}
	if m.Target == idRenamePreview {
		return true
	}
	s.closeRenamePreview()
	return false
}

func (s *State) toggleRenamePreviewSelection() {
	p := s.renamePreview
	if p == nil || p.cursor < 0 || p.cursor >= len(p.rows) {
		return
	}
	row := p.rows[p.cursor]
	if row.occurrence < 0 {
		s.toggleRenamePreviewFile(row.file)
		return
	}
	s.toggleRenamePreviewOccurrence(row.file, row.occurrence)
}

func (s *State) excludeRenamePreviewSelection() {
	p := s.renamePreview
	if p == nil || p.cursor < 0 || p.cursor >= len(p.rows) {
		return
	}
	row := p.rows[p.cursor]
	if row.occurrence < 0 {
		for i := range p.files[row.file].occurrences {
			p.files[row.file].occurrences[i].included = false
		}
		return
	}
	p.files[row.file].occurrences[row.occurrence].included = false
}

func (s *State) toggleRenamePreviewFile(file int) {
	p := s.renamePreview
	if p == nil || file < 0 || file >= len(p.files) {
		return
	}
	include := !p.fileIncluded(file)
	for i := range p.files[file].occurrences {
		p.files[file].occurrences[i].included = include
	}
}

func (s *State) toggleRenamePreviewOccurrence(file, occurrence int) {
	p := s.renamePreview
	if p == nil || file < 0 || file >= len(p.files) || occurrence < 0 || occurrence >= len(p.files[file].occurrences) {
		return
	}
	p.files[file].occurrences[occurrence].included = !p.files[file].occurrences[occurrence].included
}

func (s *State) applyRenamePreview(fx flatte.Effects[State]) {
	p := s.renamePreview
	if p == nil || !p.open {
		return
	}
	if s.rootAbs() != p.root || s.pane != p.pane || s.files[p.origin.path] != p.origin || p.origin.doc.Version() != p.originVersion {
		s.closeRenamePreview()
		s.notice = "Rename preview is stale"
		return
	}
	edit := lsp.WorkspaceEdit{}
	base := editBase{file: p.origin, version: p.originVersion, targets: make(map[string]editExpectation, len(p.files)), label: "Rename " + p.oldName + " → " + p.newName}
	for _, file := range p.files {
		if file.open != nil {
			if s.files[file.path] != file.open || file.open.doc.Version() != file.version {
				s.closeRenamePreview()
				s.notice = "Rename preview is stale: " + s.tabName(file.path) + " changed"
				return
			}
			base.targets[file.path] = editExpectation{open: file.open, version: file.version}
		} else {
			if s.files[file.path] != nil {
				s.closeRenamePreview()
				s.notice = "Rename preview is stale: " + s.tabName(file.path) + " opened"
				return
			}
			base.targets[file.path] = editExpectation{disk: true, diskVersion: file.diskVersion, diskTarget: file.diskTarget}
		}
		var edits []lsp.TextEdit
		for _, occurrence := range file.occurrences {
			if occurrence.included {
				edits = append(edits, occurrence.edit)
			}
		}
		if len(edits) > 0 {
			next := file.edit
			next.Edits = edits
			edit.Files = append(edit.Files, next)
		}
	}
	s.closeRenamePreview()
	if len(edit.Files) == 0 {
		s.notice = "No rename changes selected"
		return
	}
	s.applyWorkspaceEdit(edit, base, fx, func(s *State, applied bool, reason string) {
		if !applied {
			s.notice = "Rename was not applied: " + reason
		}
	})
}
