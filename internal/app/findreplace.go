package app

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/workspace"
)

// Replace in Find in Files: the pane's replace field previews each hit's
// replacement in the results; a hit, a file or every listed hit is
// replaced, less the hits excluded. It is a change across files
// (changeset.go): every file has it or none, and one Undo takes it back. In
// the open file alone it is as if typed: one undo step, saved when the user
// saves. A file changed since the search read it is left alone, and the
// status line says so.

// Layout IDs of the replace controls; a row's actions are its ID with
// these suffixes.
const (
	idSearchReplace    = "search.replace"
	idSearchReplaceAll = "search.replaceAll"
	rowReplaceSuffix   = "/replace"
	rowExcludeSuffix   = "/exclude"
)

// replaceJob is a replacement under way, until its files are listed anew.
type replaceJob struct{ searchedWith searchAsk }

// replacementOf is the replacement hit row i previews; false when it
// previews none (not replacing, excluded, or no valid pattern).
func (sr *searchState) replacementOf(i int) (string, bool) {
	row := sr.rows[i]
	if !sr.replacing || row.kind != searchHit || row.excluded || sr.searcher == nil {
		return "", false
	}
	return sr.searcher.ReplacementIn(row.hit.Text, row.hit.Match, sr.repl.Value), true
}

// fileRowOf is the file row row i is (a file) or is under (a hit); -1 for
// a folder.
func (sr *searchState) fileRowOf(i int) int {
	rows := sr.rows
	for ; i >= 0; i-- {
		switch rows[i].kind {
		case searchFile:
			return i
		case searchSection:
			return -1
		}
	}
	return -1
}

// fileHitRows is the hit rows under file row f: [f+1, end).
func (sr *searchState) fileHitRows(f int) int {
	end := f + 1
	for end < len(sr.rows) && sr.rows[end].kind == searchHit {
		end++
	}
	return end
}

// fileExcluded reports file row f's hits all excluded.
func (sr *searchState) fileExcluded(f int) bool {
	end := sr.fileHitRows(f)
	for _, r := range sr.rows[f+1 : end] {
		if !r.excluded {
			return false
		}
	}
	return end > f+1
}

// toggleExcluded excludes row i's hits from replacing (a file's all of
// them), or includes them again.
func (sr *searchState) toggleExcluded(i int) {
	if i < 0 || i >= len(sr.rows) {
		return
	}
	switch sr.rows[i].kind {
	case searchHit:
		sr.rows[i].excluded = !sr.rows[i].excluded
	case searchFile:
		to := !sr.fileExcluded(i)
		for j := i + 1; j < sr.fileHitRows(i); j++ {
			sr.rows[j].excluded = to
		}
	}
}

// replacePick is a file's hits to replace: its file row and hit rows.
type replacePick struct {
	file int
	hits []int
}

// replacePicks is what replacing rows [from, to) replaces: each file's
// hits there, less the excluded.
func (sr *searchState) replacePicks(from, to int) (picks []replacePick, hits int) {
	rows := sr.rows
	for i := from; i < to; i++ {
		if rows[i].kind != searchHit || rows[i].excluded {
			continue
		}
		f := sr.fileRowOf(i)
		if len(picks) == 0 || picks[len(picks)-1].file != f {
			picks = append(picks, replacePick{file: f})
		}
		picks[len(picks)-1].hits = append(picks[len(picks)-1].hits, i)
		hits++
	}
	return picks, hits
}

// replaceAt replaces row i's hits: a hit's own, or a file's not excluded.
func (s *State) replaceAt(sr *searchState, i int, fx flatte.Effects[State]) {
	if !sr.replacing || i < 0 || i >= len(sr.rows) {
		return
	}
	from, to := i, i+1
	if sr.rows[i].kind == searchFile {
		to = sr.fileHitRows(i)
	}
	picks, n := sr.replacePicks(from, to)
	if n == 0 {
		s.notice = "Excluded from replacing"
		return
	}
	s.replacePicked(sr, picks, fx)
}

// confirmReplaceAll asks before replacing every listed hit not excluded,
// naming how many in how many files.
func (s *State) confirmReplaceAll(sr *searchState, fx flatte.Effects[State]) {
	sr.replacing = true
	switch {
	case sr.job != nil:
		s.notice = "Still replacing"
		return
	case sr.running:
		s.notice = "Still searching"
		return
	}
	picks, n := sr.replacePicks(0, len(sr.rows))
	if n == 0 {
		s.notice = "Nothing to replace"
		return
	}
	msg := "with “" + sr.repl.Value + "”."
	if sr.repl.Value == "" {
		msg = "with nothing, deleting them."
	}
	open, unsaved := s.openByDisk(fx), []string(nil)
	for _, p := range picks {
		if f := open[filepath.Clean(sr.rows[p.file].disk)].file; f.ready() && f.doc.Dirty() {
			unsaved = append(unsaved, baseName(f.path))
		}
	}
	if n := len(unsaved); n > 0 {
		msg += " " + sentenceList(unsaved, 3) + pluralWord(n, " has", " have") + " unsaved edits and will not be saved."
	}
	if sr.done.truncated {
		msg += " Only the listed results are replaced."
	}
	ask, which := sr.asked, s.searchIs(sr)
	flatte.Alert(fx, "search.replaceAll", flatte.AlertDialog{
		Title:   fmt.Sprintf("Replace %d %s in %d file%s?", n, pluralWord(n, "match", "matches"), len(picks), plural(len(picks))),
		Message: msg, Buttons: []string{"Replace All", "Cancel"},
	}, func(s *State, button int, err error) {
		sr := s.searchOf(which)
		if err != nil || button != 0 || sr == nil || sr.asked != ask || sr.job != nil {
			return
		}
		if picks, n := sr.replacePicks(0, len(sr.rows)); n > 0 { // as the list stands now
			s.replacePicked(sr, picks, fx)
		}
	})
}

// replaceTarget is a file with hits to replace: what the search listed of
// it, and what its step makes of it (off the loop, for one no window has).
type replaceTarget struct {
	path, disk string
	stamp      workspace.FileStamp
	hits       []search.Hit
	excluded   []buffer.Pos

	ms   []editor.Match
	reps []string
	text buffer.Text // with them replaced
}

// replaceIn is text with t's hits still there replaced.
func (t *replaceTarget) replaceIn(text buffer.Text, searcher *editor.Searcher, repl string) (buffer.Text, error) {
	if t.ms, t.reps = search.Locate(searcher, text, t.hits, repl); len(t.ms) == 0 {
		return text, errChangedSince
	}
	t.text = search.Replace(text, t.ms, t.reps)
	return t.text, nil
}

// replaceName is what a replacement is called.
func replaceName(query, repl string) string {
	const most = 30
	if repl == "" {
		return "Delete “" + agent.PlainText(query, most) + "”"
	}
	return "Replace “" + agent.PlainText(query, most) + "” with “" + agent.PlainText(repl, most) + "”"
}

// replacePicked replaces picks as one change across files; the status line
// says what changed, and the results list the files anew.
func (s *State) replacePicked(sr *searchState, picks []replacePick, fx flatte.Effects[State]) {
	if sr.job != nil {
		s.notice = "Still replacing"
		return
	}
	if sr.searcher == nil {
		return
	}
	searcher, repl := sr.searcher, sr.repl.Value
	set := &changeSet{name: replaceName(sr.asked.text, repl)}
	open := s.openByDisk(fx)
	var targets []*replaceTarget
	var steps []changeStep
	stale := 0
	for _, p := range picks {
		file := sr.rows[p.file]
		t := &replaceTarget{path: file.path, disk: filepath.Clean(file.disk), stamp: file.stamp, excluded: sr.excludedIn(p.file)}
		for _, i := range p.hits {
			t.hits = append(t.hits, sr.rows[i].hit)
		}
		st := changeStep{name: baseName(t.path), path: t.disk}
		at, ok := open[t.disk]
		switch f := at.file; {
		case !ok:
			st.disk = t.diskEdit(searcher, repl)
		case !f.ready():
			s.notice = "Nothing was replaced: " + st.name + " is still opening"
			return
		case f.stale():
			stale++
			continue
		default:
			before := f.doc.Text()
			after, err := t.replaceIn(before, searcher, repl)
			if err != nil {
				stale++
				continue
			}
			st.win, st.file, st.version = at.hubWindow, f, f.doc.Version()
			st.edit = func(w hubWindow, f *openFile) {
				w.s.afterFileEdit(f, w.s.viewForFile(f).ReplaceRanges(t.ms, t.reps, false), w.fx)
			}
			if f.savedWith() {
				st.disk = at.s.saveEdit(f, after)
				st.disk.optional = true
			}
			set.files = append(set.files, &changedFile{disk: t.disk, before: before, beforeVer: st.version, newFinal: f.newFinal})
		}
		if len(set.files) == len(steps) { // no window has it
			set.files = append(set.files, &changedFile{disk: t.disk})
		}
		targets, steps = append(targets, t), append(steps, st)
	}
	job := &replaceJob{searchedWith: sr.asked}
	sr.job = job
	if len(steps) == 1 && steps[0].file != nil && steps[0].win.s == s { // as if it were typed
		steps[0].disk = nil
		s.landSteps(set.name, steps, nil, fx)
		s.replaced(job, nil, targets, steps, stale, fx)
		return
	}
	s.runSteps(set.name, steps, fx, func(s *State, err error) {
		if err != nil {
			s.notice = "Nothing was replaced: " + err.Error()
			if sr := s.searchOf(withJob(job)); sr != nil {
				sr.job = nil
			}
			return
		}
		s.replaced(job, set, targets, steps, stale, fx)
	})
}

// diskEdit is t's replacements in its file on disk, left out when that
// changed since the search read it.
func (t *replaceTarget) diskEdit(searcher *editor.Searcher, repl string) *diskEdit {
	return &diskEdit{
		disk: t.disk, optional: true,
		check: func() error {
			if !t.stamp.File() || workspace.StatFile(t.disk) != t.stamp {
				return errChangedSince
			}
			return nil
		},
		change: func(text buffer.Text) (buffer.Text, error) { return t.replaceIn(text, searcher, repl) },
	}
}

// replaced ends job, whose steps, one for each of targets, were made: set
// (nil: one step in one editor) is kept for Undo, less the files left alone
// (stale more were not even tried), the status line says what changed, and
// the files are listed anew off the loop.
func (s *State) replaced(job *replaceJob, set *changeSet, targets []*replaceTarget, steps []changeStep, stale int, fx flatte.Effects[State]) {
	var files []*changedFile
	var made []*replaceTarget
	var unsaved []string
	hits := 0
	for i, st := range steps {
		if st.left() {
			stale++
			continue
		}
		t := targets[i]
		if hits += len(t.ms); st.written != nil {
			t.stamp = st.written.stamp
		}
		made = append(made, t)
		if set != nil {
			set.files[i].landed(st)
			files = append(files, set.files[i])
			if st.disk == nil {
				unsaved = append(unsaved, st.name)
			}
		}
	}
	if set != nil && len(files) > 0 {
		set.files = files
		s.shared().keepChange(set, s.deps.undoLimit)
	}
	s.notice = fmt.Sprintf("Replaced %d %s in %d file%s", hits, pluralWord(hits, "match", "matches"), len(made), plural(len(made)))
	if stale > 0 {
		s.notice += fmt.Sprintf("; %d file%s changed since the search, left alone", stale, plural(stale))
	}
	s.notice += unsavedWords(unsaved)

	q, limit := search.Query{Text: job.searchedWith.text, Options: job.searchedWith.opts}, s.deps.searchLimit
	if s.findWin.search.job == job {
		q.Context = previewContext
	}
	flatte.Go(fx, "search.again", func(ctx context.Context) (map[string]relisted, error) {
		out := make(map[string]relisted, len(made))
		for _, t := range made {
			r := relisted{stamp: t.stamp, excluded: shiftPast(t.excluded, t.ms, t.reps)}
			search.Run(ctx, []search.File{{Path: t.disk, Text: &t.text}}, q, limit, func(b search.Batch) {
				if len(b.Results) > 0 {
					r.hits = b.Results[0].Hits
				}
			})
			out[t.path] = r
		}
		return out, nil
	}, func(s *State, files map[string]relisted, _ error) {
		if sr := s.searchOf(withJob(job)); sr != nil {
			if sr.job = nil; sr.asked == job.searchedWith {
				sr.relist(files)
				if sr == &s.findWin.search {
					s.followFindPreview(fx)
				}
			}
		}
	})
}

// excludedIn is where file row f's excluded hits are.
func (sr *searchState) excludedIn(f int) []buffer.Pos {
	var out []buffer.Pos
	for _, r := range sr.rows[f+1 : sr.fileHitRows(f)] {
		if r.excluded {
			out = append(out, r.hit.Match.From)
		}
	}
	return out
}

// shiftPast moves places on a line past replacements of ms (in order) by
// how much longer or shorter each made the line.
func shiftPast(places []buffer.Pos, ms []editor.Match, reps []string) []buffer.Pos {
	out := slices.Clone(places)
	for k := range out {
		d := 0
		for i, m := range ms {
			if m.From.Line == places[k].Line && m.To.Col <= places[k].Col {
				d += len(reps[i]) - (m.To.Col - m.From.Col)
			}
		}
		out[k].Col += d
	}
	return out
}

// relisted is a file's hits after a replacement, those at excluded still
// excluded.
type relisted struct {
	hits     []search.Hit
	stamp    workspace.FileStamp
	excluded []buffer.Pos
}

// relist puts files' hits, by the path of the file's row, in the place of
// those listed; a file with none left goes from the list, its folder too
// when it was the last there. The pick stays on its row, or goes to the
// next.
func (sr *searchState) relist(files map[string]relisted) {
	rows, sel := make([]searchRow, 0, len(sr.rows)), sr.sel
	for i := 0; i < len(sr.rows); {
		row, end := sr.rows[i], i+1
		if row.kind == searchFile {
			end = sr.fileHitRows(i)
		}
		at := len(rows)
		if r, ok := files[row.path]; ok && row.kind == searchFile {
			sr.done.hits += len(r.hits) - (end - i - 1)
			if len(r.hits) == 0 {
				sr.done.files--
			} else {
				row.count, row.stamp = len(r.hits), r.stamp
				rows = append(rows, row)
				for _, h := range r.hits {
					rows = append(rows, searchRow{kind: searchHit, section: row.section, path: row.path, hit: h, digits: digitsOf(r.hits), excluded: slices.Contains(r.excluded, h.Match.From)})
				}
			}
		} else {
			rows = append(rows, sr.rows[i:end]...)
		}
		if i <= sr.sel && sr.sel < end {
			sel = at + min(sr.sel-i, len(rows)-at)
		}
		i = end
	}
	kept := rows[:0]
	picked := sel
	for i, row := range rows {
		if row.kind == searchSection && (i+1 == len(rows) || rows[i+1].kind == searchSection) { // its folder has no file left
			if i < sel {
				picked--
			}
			continue
		}
		kept = append(kept, row)
	}
	sr.rows, sr.sel = kept, min(picked, len(kept)-1)
	if sr.sel >= 0 && sr.rows[sr.sel].kind == searchSection {
		sr.sel = sr.nextHit(sr.sel, 1)
	}
	if sr.sel >= 0 && sr.rows[sr.sel].kind == searchSection {
		sr.sel = -1
	}
}

// withJob picks the search running job.
func withJob(job *replaceJob) func(*searchState) bool {
	return func(sr *searchState) bool { return sr.job == job }
}
