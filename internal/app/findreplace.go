package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/workspace"
)

// Replace in Find in Files: the pane's replace field previews each hit's
// replacement in the results; a hit, a file or every listed hit is
// replaced, less the hits excluded. An open file changes in its editor
// (one undo step a file; saving stays the user's, or auto save's); any
// other file is written at once, atomically, and only when it has not
// changed since the search read it. The status line then says what
// changed.

// Layout IDs of the replace controls; a row's actions are its ID with
// these suffixes.
const (
	idSearchReplace    = "search.replace"
	idSearchReplaceAll = "search.replaceAll"
	rowReplaceSuffix   = "/replace"
	rowExcludeSuffix   = "/exclude"
)

// replaceJob is a replacement under way: the files still being written
// and what changed so far.
type replaceJob struct {
	pending      int
	hits, files  int      // replaced
	stale        int      // files left alone: changed since the search
	failed       []string // files not replaced for another reason: "name: why"
	searchedWith searchAsk
}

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
	msg := "with “" + sr.repl.Value + "”. Open files change in their editors, where Undo takes it back; the others are saved now."
	if sr.repl.Value == "" {
		msg = "with nothing, deleting them. Open files change in their editors, where Undo takes it back; the others are saved now."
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

// replacePicked replaces picks: open files in their docs at once, the
// others written off the loop; the status line says what changed when the
// last is done.
func (s *State) replacePicked(sr *searchState, picks []replacePick, fx flatte.Effects[State]) {
	if sr.job != nil {
		s.notice = "Still replacing"
		return
	}
	if sr.searcher == nil {
		return
	}
	job := &replaceJob{searchedWith: sr.asked}
	sr.job = job
	// What to replace, read before any of it changes the rows.
	type target struct {
		path, disk string
		stamp      workspace.FileStamp
		hits       []search.Hit
		excluded   []buffer.Pos
	}
	targets := make([]target, len(picks))
	for k, p := range picks {
		file := sr.rows[p.file]
		t := target{path: file.path, disk: file.disk, stamp: file.stamp, excluded: sr.excludedIn(p.file)}
		for _, i := range p.hits {
			t.hits = append(t.hits, sr.rows[i].hit)
		}
		targets[k] = t
	}
	searcher, repl, savePath, root := sr.searcher, sr.repl.Value, s.penneWrites(s.deps.savePath), s.root
	keep := s.keepBefore(keptReplace)
	for _, t := range targets {
		if f, ok := s.files[t.path]; ok { // open: its editor changes, one undo step
			if !f.ready() {
				job.failed = append(job.failed, baseName(t.path)+": still opening")
				continue
			}
			ms, reps := search.Locate(searcher, f.doc.Text(), t.hits, repl)
			if len(ms) == 0 {
				job.stale++
				continue
			}
			s.keepText(f.path, f.doc.Text(), f.newFinal, keptReplace, fx)
			s.afterFileEdit(f, s.viewForFile(f).ReplaceRanges(ms, reps, false), fx)
			job.hits, job.files = job.hits+len(ms), job.files+1
			s.researchFile(sr, t.path, f.doc.Text(), t.stamp, shiftPast(t.excluded, ms, reps))
			continue
		}
		job.pending++
		flatte.Go(fx, "search.replace",
			func(context.Context) (replaceWritten, error) {
				return writeReplaced(t.disk, t.stamp, t.hits, searcher, repl, savePath, keep)
			},
			func(s *State, done replaceWritten, err error) {
				job.pending--
				switch {
				case s.root != root: // another workspace: only the job ends
				case errors.Is(err, errReplaceStale), errors.Is(err, workspace.ErrChangedOnDisk), errors.Is(err, workspace.ErrMoved):
					job.stale++
				case err != nil:
					job.failed = append(job.failed, baseName(t.path)+": "+err.Error())
				default:
					job.hits, job.files = job.hits+done.n, job.files+1
					if sr := s.searchOf(withJob(job)); sr != nil && sr.asked == job.searchedWith {
						s.researchFile(sr, t.path, done.text, done.stamp, shiftPast(t.excluded, done.ms, done.reps))
					}
				}
				s.endReplace(job)
			})
	}
	s.endReplace(job)
}

// errReplaceStale is a file changed since the search read it.
var errReplaceStale = errors.New("changed since the search")

// replaceWritten is a file written with its replacements: how many, the
// new text and its stamp, and where they went.
type replaceWritten struct {
	n     int
	text  buffer.Text
	stamp workspace.FileStamp
	ms    []editor.Match
	reps  []string
}

// writeReplaced replaces hits in the file at disk through editOnDisk,
// unless it changed since the search stamped it, and saves it atomically
// (refused if it changes while being written).
func writeReplaced(disk string, stamp workspace.FileStamp, hits []search.Hit, searcher *editor.Searcher, repl string,
	savePath func(string, string, workspace.Version, workspace.FileTarget) (workspace.Saved, error), keep func(string, buffer.Text)) (replaceWritten, error) {
	var done replaceWritten
	written, err := editOnDisk([]diskEdit{{
		disk: disk,
		check: func() error {
			if !stamp.File() || workspace.StatFile(disk) != stamp {
				return errReplaceStale
			}
			return nil
		},
		change: func(text buffer.Text) (buffer.Text, error) {
			done.ms, done.reps = search.Locate(searcher, text, hits, repl)
			if len(done.ms) == 0 {
				return text, errReplaceStale
			}
			return search.Replace(text, done.ms, done.reps), nil
		},
	}}, savePath, keep)
	if err != nil {
		return replaceWritten{}, err
	}
	done.n, done.text, done.stamp = len(done.ms), written[0].text, written[0].stamp
	return done, nil
}

// endReplace says what the job changed once its last file is done.
func (s *State) endReplace(job *replaceJob) {
	sr := s.searchOf(withJob(job))
	if job.pending > 0 || sr == nil {
		return
	}
	sr.job = nil
	msg := fmt.Sprintf("Replaced %d %s in %d file%s", job.hits, pluralWord(job.hits, "match", "matches"), job.files, plural(job.files))
	if job.stale > 0 {
		msg += fmt.Sprintf("; %d file%s changed since the search, left alone", job.stale, plural(job.stale))
	}
	if len(job.failed) > 0 {
		msg += "; not replaced: " + strings.Join(job.failed, ", ")
	}
	s.notice = msg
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

// researchFile lists path's hits anew from its text after a replacement,
// those at excluded places still excluded; a file with none left goes
// from the list, its folder too when it was the last there.
func (s *State) researchFile(sr *searchState, path string, text buffer.Text, stamp workspace.FileStamp, excluded []buffer.Pos) {
	f := slices.IndexFunc(sr.rows, func(r searchRow) bool { return r.kind == searchFile && r.path == path })
	if f < 0 {
		return
	}
	end := sr.fileHitRows(f)
	file := sr.rows[f]
	file.stamp = stamp
	var res search.Result
	q := search.Query{Text: sr.asked.text, Options: sr.asked.opts}
	search.Run(context.Background(), []search.File{{Root: file.section, Rel: file.label, Path: file.disk, Text: &text}}, q, s.deps.searchLimit,
		func(b search.Batch) {
			if len(b.Results) > 0 {
				res = b.Results[0]
			}
		})
	var rows []searchRow
	if len(res.Hits) > 0 {
		file.count = len(res.Hits)
		rows = append(rows, file)
		for _, h := range res.Hits {
			rows = append(rows, searchRow{kind: searchHit, section: file.section, path: path, hit: h, excluded: slices.Contains(excluded, h.Match.From)})
		}
	} else {
		sr.done.files--
	}
	sr.done.hits += len(res.Hits) - (end - f - 1)
	sr.rows = slices.Replace(sr.rows, f, end, rows...)
	if f > 0 && sr.rows[f-1].kind == searchSection && (f == len(sr.rows) || sr.rows[f].kind == searchSection) {
		sr.rows = slices.Delete(sr.rows, f-1, f) // its folder has no file left
	}
	sr.sel = min(sr.sel, len(sr.rows)-1)
	if sr.sel >= 0 && sr.rows[sr.sel].kind == searchSection {
		sr.sel = sr.nextHit(sr.sel, 1)
	}
	if sr.sel >= 0 && sr.sel < len(sr.rows) && sr.rows[sr.sel].kind == searchSection {
		sr.sel = -1
	}
}

// withJob picks the search running job.
func withJob(job *replaceJob) func(*searchState) bool {
	return func(sr *searchState) bool { return sr.job == job }
}
