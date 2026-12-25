package app

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/workspace"
)

const (
	idRenamePreview       = "rename.preview"
	idRenamePreviewApply  = "rename.preview.apply"
	idRenamePreviewCancel = "rename.preview.cancel"
	idRenamePreviewLeave  = "rename.preview.leave" // move the file without its imports
	idRenamePreviewVue    = "rename.preview.vue"
	idRenamePreviewAlso   = "rename.preview.also"
	idRenameAlsoCheck     = "rename.preview.also.check"
	renamePreviewRows     = 10
	renameColumns         = 90 // the panel's width, at most
	renamePoints          = 680
	renameLead            = 32 // how much of a line is shown before its change
	renameFileRowPrefix   = "rename.preview.file:"
	renameFileCheckPrefix = "rename.preview.file.check:"
	renameOccRowPrefix    = "rename.preview.occ:"
	renameOccCheckPrefix  = "rename.preview.occ.check:"
)

type renamePreviewState struct {
	open          bool
	moving        *treeOperation // it is of a file that moves, with these changes (movefiles.go)
	unasked       bool           // the setting answered for the user (Always)
	waiting       bool           // the imports are being looked for
	failed        string         // or could not be, and why
	folders       string         // or are not, by this server, which follows a folder and not a file
	root          string
	pane          int
	origin        *openFile
	originVersion uint64
	writes        uint64 // editBase's
	oldName       string
	newName       string
	files         []renamePreviewFile
	rows          []renamePreviewRow
	unseen        int      // the .vue files with the name that the server does not know: they stay as they are
	also          []string // the methods the server left out, whose changes are ticked together
	outside       []string // the packages' methods that go with it and keep the name
	listScroll
}

type renamePreviewFile struct {
	edit        lsp.FileEdit
	path        string
	moves       bool // it is what moves, or in it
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
	also     bool // brought by one of renamePreviewState.also
}

type renamePreviewRow struct {
	file       int // -1 is the row of the methods that go along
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

func (s *State) prepareRenamePreview(out renamed, asked editBase, oldName, newName string, fx flatte.Effects[State]) {
	edit := out.WorkspaceEdit
	origin, version := asked.file, asked.version
	s.closeRenamePreview()
	s.closeQuickFix()
	s.closeCompletion()
	s.closeDocInfo()
	s.closeOverlay()
	root, pane := s.rootAbs(), s.pane
	inputs, unread := s.editInputs(edit, origin.path)
	if unread != "" {
		s.notice = "Rename preview could not read " + unread
		return
	}
	flatte.Latest(fx, "edit.rename.preview", func(ctx context.Context) ([]renamePreviewRead, error) {
		reads, err := readEdits(ctx, inputs)
		for i := range reads {
			for j := range reads[i].file.occurrences {
				o := &reads[i].file.occurrences[j]
				o.also = out.methods.added[inputs[i].edit.URI][o.edit.Range]
			}
		}
		return reads, err
	}, func(s *State, reads []renamePreviewRead, err error) {
		if s.rootAbs() != root || s.pane != pane || s.files[origin.path] != origin || origin.doc.Version() != version {
			return
		}
		if err != nil {
			s.notice = "Could not prepare rename preview: " + err.Error()
			return
		}
		files, stale := s.editsRead(reads)
		if stale != "" {
			s.notice = "Rename preview is stale: " + stale
			return
		}
		s.renamePreview = &renamePreviewState{
			open: true, root: root, pane: pane, origin: origin, originVersion: version, writes: asked.writes,
			oldName: oldName, newName: newName, files: files, rows: previewRows(files, len(out.methods.also) > 0), unseen: out.unseen,
			also: out.methods.also, outside: out.methods.outside,
		}
	})
}

// editInputs is what readEdits needs of edit's files, the one at first
// first, then by path (a server names them in any order); unread is one that
// is open and not loaded.
func (s *State) editInputs(edit lsp.WorkspaceEdit, first string) (inputs []renamePreviewInput, unread string) {
	for _, file := range edit.Files {
		path := s.uriPath(file.URI)
		if open := s.files[path]; open != nil {
			if !open.ready() {
				return nil, s.tabName(path)
			}
			inputs = append(inputs, renamePreviewInput{edit: file, path: path, open: open, version: open.doc.Version(), text: open.doc.Text()})
			continue
		}
		inputs = append(inputs, renamePreviewInput{edit: file, path: path, disk: onDisk(s.root, path)})
	}
	slices.SortStableFunc(inputs, func(a, b renamePreviewInput) int {
		if mine, other := a.path == first, b.path == first; mine != other {
			if mine {
				return -1
			}
			return 1
		}
		return strings.Compare(a.path, b.path)
	})
	return inputs, ""
}

// readEdits reads the texts the edits are for and finds each change in them.
// It runs off the loop.
func readEdits(ctx context.Context, inputs []renamePreviewInput) ([]renamePreviewRead, error) {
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
			reads[i].text = textOf(file)
			reads[i].file.disk, reads[i].diskVersion, reads[i].diskTarget = true, file.Version, file.Target
		}
		reads[i].file.occurrences = renameOccurrences(reads[i].text, input.edit.Edits)
	}
	return reads, nil
}

// editsRead is the files read, unless one is not as it was then (stale says
// which).
func (s *State) editsRead(reads []renamePreviewRead) (files []renamePreviewFile, stale string) {
	files = make([]renamePreviewFile, 0, len(reads))
	for _, read := range reads {
		file := read.file
		file.diskVersion, file.diskTarget = read.diskVersion, read.diskTarget
		if stale := s.editStaleSince(file); stale != "" {
			return nil, stale
		}
		if len(file.occurrences) > 0 {
			files = append(files, file)
		}
	}
	return files, ""
}

// editStaleSince says that file is not as it was read ("": it is, as far as
// the editor knows).
func (s *State) editStaleSince(file renamePreviewFile) string {
	switch {
	case file.open == nil && s.files[file.path] != nil:
		return s.tabName(file.path) + " opened"
	case file.open != nil && (s.files[file.path] != file.open || file.open.doc.Version() != file.version):
		return s.tabName(file.path) + " changed"
	}
	return ""
}

// previewRows are the rows of files, each under its own; also: the row of
// what goes along is first.
func previewRows(files []renamePreviewFile, also bool) (rows []renamePreviewRow) {
	if also {
		rows = append(rows, renamePreviewRow{file: -1, occurrence: -1})
	}
	for i, file := range files {
		rows = append(rows, renamePreviewRow{file: i, occurrence: -1})
		for j := range file.occurrences {
			rows = append(rows, renamePreviewRow{file: i, occurrence: j})
		}
	}
	return rows
}

// chosen is the edit of the changes that are ticked, and what each file is
// expected to be when it is made.
func (p *renamePreviewState) chosen() (edit lsp.WorkspaceEdit, targets map[string]editExpectation) {
	targets = make(map[string]editExpectation, len(p.files))
	for _, file := range p.files {
		if file.open != nil {
			targets[file.path] = editExpectation{open: file.open, version: file.version}
		} else {
			targets[file.path] = editExpectation{disk: true, diskVersion: file.diskVersion, diskTarget: file.diskTarget}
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
	return edit, targets
}

func renameOccurrences(text buffer.Text, edits []lsp.TextEdit) []renamePreviewOccurrence {
	out := make([]renamePreviewOccurrence, 0, len(edits))
	for _, edit := range edits {
		from, to := lsp.TextPos(text, edit.Range.Start), lsp.TextPos(text, edit.Range.End)
		changed, _ := text.Replace(from, to, edit.NewText)
		oldLine := text.Line(from.Line)
		newLine := changed.Line(min(from.Line, changed.Lines()-1))
		if from.Line == to.Line && oldLine == newLine && !strings.Contains(edit.NewText, "\n") {
			continue // gopls writes a package's name again when only its folder moves
		}
		out = append(out, renamePreviewOccurrence{edit: edit, line: from.Line, from: from, to: to, oldLine: oldLine, newLine: newLine, included: true})
	}
	return out
}

// changedPart is what differs between a path in the code and the one put in
// its place, by whole names: lead and tail bytes of both are the same.
func changedPart(was, now string) (lead, tail int) {
	short := min(len(was), len(now))
	for i := 0; i < short && was[i] == now[i]; i++ {
		if was[i] == '/' {
			lead = i + 1
		}
	}
	for i := 1; lead > 0 && i <= short-lead && was[len(was)-i] == now[len(now)-i]; i++ {
		if strings.IndexByte("/\"'`", was[len(was)-i]) >= 0 {
			tail = i
		}
	}
	return lead, tail
}

// closeRenamePreview leaves everything as it is; a move whose imports are
// being looked for is given up.
func (s *State) closeRenamePreview() {
	if p := s.renamePreview; p != nil && p.waiting {
		s.stopMove()
	}
	s.renamePreview = nil
}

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
	if p == nil || !p.open || len(p.rows) == 0 && p.moving == nil {
		return nil
	}
	anchor, over, room := "", false, frameW-8
	if p.pane >= 0 && p.pane < len(s.panes) {
		v := s.paneView(p.pane)
		anchor, over = v.id(idEditorBody), true
		if v.body.W > 0 && p.moving == nil { // a move is of no code there
			room = min(room, v.body.W-2) // within the code view
		}
	}
	end := min(p.top+renamePreviewRows, len(p.rows))
	rows := make([]kit.ListRow, 0, end-p.top)
	for i := p.top; i < end; i++ {
		rows = append(rows, s.renamePreviewRow(i, p.rows[i]))
	}
	verb, names := "Rename", []layout.Run{}
	if p.moving != nil {
		verb = p.moving.verb()
	}
	names = append(names, layout.Run{Text: verb, Style: layout.TextStyle{Role: layout.TextStrong}}, layout.Run{Text: " "},
		layout.Run{Text: p.oldName, Style: layout.TextStyle{Role: layout.TextCode}},
		layout.Run{Text: " → ", Style: layout.TextStyle{Role: layout.TextSubtle}},
		layout.Run{Text: p.newName, Style: layout.TextStyle{Role: layout.TextCode}})
	header := []layout.Node{layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Runs: names, Truncate: true}}
	// What changes on a line of its own: beside the names it would not fit.
	note := layout.Label{NodeBase: layout.NodeBase{PadLeft: 1, PadRight: 1}, Style: layout.TextStyle{Role: layout.TextMeta, Color: layout.ColorSecondary}, Wrap: true}
	var notes []layout.Node
	says := func(text string) {
		note.Text = text
		notes = append(notes, note)
	}
	footer := ""
	switch {
	case p.waiting:
		says("Looking for its imports…")
	case p.failed != "":
		says("Imports could not be looked up: " + p.failed)
	case p.folders != "":
		says(p.folders + " updates imports when a whole folder moves, not for one file. The package name in " + p.oldName + " and the code that uses it stay as they are.")
	default:
		says(p.changes())
		footer = "Space Toggle"
		if p.moving != nil && p.moving.mend.missed != "" {
			says("Some imports could not be looked up: " + p.moving.mend.missed)
		}
	}
	if len(p.outside) > 0 {
		says("Outside the project, " + sentenceList(p.outside, 2) + " " + pluralWord(len(p.outside), "keeps its name", "keep their names"))
	}
	if p.unseen > 0 {
		notes = append(notes, kit.ListRow{ID: idRenamePreviewVue, Title: strconv.Itoa(p.unseen) + " .vue " + pluralWord(p.unseen, "file keeps", "files keep") + " the old name",
			Meta: applyKeys(s.inWindow()), Tooltip: "Find them  " + applyKeys(s.inWindow()), Active: true, Plain: true}.Layout())
	}
	width := panelWidth(room+8, true, renameColumns, renamePoints) // a bound in points, which a terminal does not have
	panel := kit.Popover{ID: idRenamePreview, Anchor: anchor, Over: over, Width: width, Header: header, Children: notes,
		Rows: rows, ListRows: min(renamePreviewRows, len(p.rows)), Footer: footer, Preview: p.buttons(verb, s.inWindow())}.Layout()
	return []layout.Node{panel}
}

// changes says how much changes: of a move, how many files beside its own.
func (p *renamePreviewState) changes() string {
	n, others := 0, 0
	for _, f := range p.files {
		n += len(f.occurrences)
		if !f.moves {
			others++
		}
	}
	changes := fmt.Sprintf("%d change%s in ", n, plural(n))
	switch {
	case p.moving == nil:
		return changes + fmt.Sprintf("%d file%s", others, plural(others))
	case others == 0:
		return changes + "what moves alone"
	case others == len(p.files):
		return changes + fmt.Sprintf("%d other file%s", others, plural(others))
	}
	return changes + fmt.Sprintf("%d other file%s and what moves", others, plural(others))
}

// buttons are the answers to the preview; of a move, with the imports (once
// there are some to show), without them, or not at all.
func (p *renamePreviewState) buttons(verb string, g bool) layout.Node {
	apply := layout.Button{NodeBase: layout.NodeBase{ID: idRenamePreviewApply}, Label: "Apply", Default: true}
	leave := layout.Button{NodeBase: layout.NodeBase{ID: idRenamePreviewLeave}, Label: verb + " Without Updating  " + applyKeys(g)}
	var buttons []layout.Node
	switch {
	case p.moving == nil:
		buttons = []layout.Node{apply}
	case p.failed != "" || p.folders != "":
		leave.Label, leave.Default = verb+" Anyway", true
		buttons = []layout.Node{leave}
	case p.waiting:
		buttons = []layout.Node{leave}
	default:
		apply.Label = verb + " and Update Imports"
		buttons = []layout.Node{apply, leave}
	}
	buttons = append(buttons, layout.Button{NodeBase: layout.NodeBase{ID: idRenamePreviewCancel}, Label: "Cancel"})
	base, inset := layout.NodeBase{PadLeft: 1, PadRight: 1, Gap: 1}, layout.Col{NodeBase: layout.NodeBase{H: layout.MenuInsetSize(), NoPadding: true}}
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), NoPadding: true}, Children: []layout.Node{inset,
		layout.Fit{Preferred: layout.Row{NodeBase: base, Children: buttons}, Fallback: layout.Col{NodeBase: base, Children: buttons}}, inset}}
}

func (s *State) renamePreviewRow(index int, row renamePreviewRow) kit.ListRow {
	p := s.renamePreview
	selected := index == p.cursor
	if row.file < 0 {
		names, n := strings.Join(p.also, ", "), 0
		p.eachAlso(func(*renamePreviewOccurrence) { n++ })
		return kit.ListRow{ID: idRenamePreviewAlso, Leading: []layout.Node{p.checkNode(index)},
			Runs: []layout.Run{{Text: "Also "}, {Text: sentenceList(p.also, 3), Style: layout.TextStyle{Role: layout.TextCode}}},
			Meta: strconv.Itoa(n) + " " + pluralWord(n, "change", "changes"), Selected: selected, Active: true, Strong: true, Tooltip: names}
	}
	file := p.files[row.file]
	if row.occurrence < 0 {
		count := strconv.Itoa(len(file.occurrences)) + " " + pluralWord(len(file.occurrences), "change", "changes")
		toggle := p.checkNode(index)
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
	toggle := p.checkNode(index)
	from, to, replacement := occurrence.from, occurrence.to, occurrence.edit.NewText
	if from.Line == to.Line {
		lead, tail := changedPart(occurrence.oldLine[from.Col:to.Col], replacement)
		from.Col, to.Col, replacement = from.Col+lead, to.Col-tail, replacement[lead:len(replacement)-tail]
	}
	hit := search.Hit{Text: occurrence.oldLine, Match: editor.Match{From: from, To: to}}
	shown, start, end := hit.Preview(renameLead) // what changes in view, however long the line
	runs := []layout.Run{{Text: "L" + strconv.Itoa(occurrence.line+1) + "  ", Style: layout.TextStyle{Role: layout.TextMeta}}}
	if prefix := shown[:start]; prefix != "" {
		runs = append(runs, layout.Run{Text: prefix})
	}
	if old := shown[start:end]; old != "" {
		runs = append(runs, layout.Run{Text: old, Style: layout.TextStyle{Color: layout.ColorDanger, Strikethrough: true}})
	}
	if replacement != "" {
		runs = append(runs, layout.Run{Text: replacement, Style: layout.TextStyle{Color: layout.ColorSuccess}})
	}
	if suffix := shown[end:]; suffix != "" {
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
	case p.moving != nil && s.applies(k):
		s.leaveImports(fx)
	case p.unseen > 0 && s.applies(k):
		s.findUnrenamed(fx)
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
		_, _, exclude := p.check(p.cursor)
		exclude(false)
	case k.Key == flatte.KeyCharacter && k.Rune == ' ' && k.Mod == 0:
		p.checkEvent(p.cursor, k)
	case p.moving != nil: // answered by its own keys alone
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
	case idRenamePreviewLeave:
		s.leaveImports(fx)
		return true
	case idRenamePreviewCancel:
		s.closeRenamePreview()
		return true
	case idRenamePreviewVue:
		s.findUnrenamed(fx)
		return true
	}
	if isWheel(m.Button) {
		if m.Target == idRenamePreview || m.Target == idRenamePreviewAlso || strings.HasPrefix(m.Target, renameFileRowPrefix) || strings.HasPrefix(m.Target, renameOccRowPrefix) {
			p.wheel(m, len(p.rows), renamePreviewRows)
			return true
		}
	}
	for i, row := range p.rows {
		check, _, _ := p.check(i)
		rowID := renameFileRowID(row.file)
		if row.file < 0 {
			rowID = idRenamePreviewAlso
		} else if row.occurrence >= 0 {
			rowID = renameOccurrenceRowID(row.file, row.occurrence)
		}
		if m.Target == rowID || m.Target == check {
			p.cursor = i
			m.Target = check // a press on the row is one on its checkbox, as on its label
			p.checkEvent(i, m)
			return true
		}
	}
	if m.Target == idRenamePreview {
		return true
	}
	s.closeRenamePreview()
	return false
}

// findUnrenamed leaves the rename for the .vue files it would not change.
func (s *State) findUnrenamed(fx flatte.Effects[State]) {
	name := s.renamePreview.oldName
	s.closeRenamePreview()
	s.findNameInVue(name, fx)
}

// check is row i's checkbox: its ID, whether it is ticked (a file's when
// all its changes are), and what ticking it does.
func (p *renamePreviewState) check(i int) (id string, on bool, set func(bool)) {
	if i < 0 || i >= len(p.rows) {
		return "", false, func(bool) {}
	}
	row := p.rows[i]
	if row.file < 0 {
		on := true
		p.eachAlso(func(o *renamePreviewOccurrence) { on = on && o.included })
		return idRenameAlsoCheck, on, func(on bool) {
			p.eachAlso(func(o *renamePreviewOccurrence) { o.included = on })
		}
	}
	occ := p.files[row.file].occurrences
	if row.occurrence < 0 {
		return renameFileCheckID(row.file), p.fileIncluded(row.file), func(on bool) {
			for k := range occ {
				occ[k].included = on
			}
		}
	}
	return renameOccurrenceCheckID(row.file, row.occurrence), occ[row.occurrence].included, func(on bool) { occ[row.occurrence].included = on }
}

// eachAlso does do with each change of the methods that go along.
func (p *renamePreviewState) eachAlso(do func(*renamePreviewOccurrence)) {
	for i := range p.files {
		for j := range p.files[i].occurrences {
			if o := &p.files[i].occurrences[j]; o.also {
				do(o)
			}
		}
	}
}

// checkNode is row i's checkbox, drawn by flatui.Toggle.
func (p *renamePreviewState) checkNode(i int) layout.Node {
	id, on, _ := p.check(i)
	return flatui.Toggle{Checked: on}.Layout(id, layout.ToggleCheckbox, "", false)
}

// checkEvent gives row i's checkbox ev (flatui.Toggle.Handle: Space, or a
// press on it, flips it).
func (p *renamePreviewState) checkEvent(i int, ev flatte.Event) {
	id, on, set := p.check(i)
	t := flatui.Toggle{Checked: on}
	if t.Handle(id, ev) {
		set(t.Checked)
	}
}

func (s *State) applyRenamePreview(fx flatte.Effects[State]) {
	p := s.renamePreview
	if p == nil || !p.open {
		return
	}
	if p.moving != nil {
		switch {
		case p.failed != "" || p.folders != "":
			s.leaveImports(fx)
		case !p.waiting: // else there is nothing to agree to yet
			s.renamePreview = nil
			s.applyMove(p, fx)
		}
		return
	}
	if s.rootAbs() != p.root || s.pane != p.pane || s.files[p.origin.path] != p.origin || p.origin.doc.Version() != p.originVersion {
		s.closeRenamePreview()
		s.notice = "Rename preview is stale"
		return
	}
	for _, file := range p.files {
		if stale := s.editStaleSince(file); stale != "" {
			s.closeRenamePreview()
			s.notice = "Rename preview is stale: " + stale
			return
		}
	}
	edit, targets := p.chosen()
	base := editBase{file: p.origin, version: p.originVersion, writes: p.writes, targets: targets, label: "Rename " + p.oldName + " → " + p.newName}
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
