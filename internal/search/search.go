// Package search finds text across many files for Find in Files: the
// caller hands it the files (the tree's, so ignore rules are already
// applied) and a query, and it streams the matches back in batches,
// stopping when its context is cancelled. It matches lines as the editor's
// find bar does (editor.Searcher) and reads files as the editor opens them
// (workspace.Parse), skipping binary and huge ones.
package search

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/workspace"
)

// MaxFileBytes is the largest file searched; larger ones are skipped (a
// log, a dump), and counted as skipped.
const MaxFileBytes = 4 << 20

// maxPreview is how many bytes of a line a hit shows around its match,
// and previewLead how many of them come before it: a list row is narrow,
// so the match stays near its start.
const (
	maxPreview  = 160
	previewLead = 8
)

// batchEvery is how often a running search reports what it found.
const batchEvery = 50 * time.Millisecond

// File is one file to search: the folder of Files it is in (Root, which
// groups results), its path there (Rel, slash-separated, which the globs
// read), and where it is on disk. Text, when set, is searched in place of
// the disk's (an open file's unsaved text).
type File struct {
	Root string
	Rel  string
	Path string
	Text *buffer.Text
}

// Query is what to find and where: the text and the find bar's toggles,
// and globs a file (or a folder it is in) must match one of (Include, when
// any) and must match none of (Exclude). Globs read as Files ▸ Hide's do
// (workspace.MatchTail).
type Query struct {
	Text             string
	Options          editor.SearchOptions
	Include, Exclude []string
	Context          int // lines kept before and after each hit's (Hit.Before, Hit.After), for a preview
}

// Hit is one match (its line, 0-based, and bytes in that line), the
// line's text (a replacement expands the match's groups from it:
// editor.Searcher.ReplacementIn), and the line's preview, trimmed, with the
// match's bytes in it.
type Hit struct {
	Match         editor.Match
	Text          string
	Preview       string
	PFrom, PTo    int
	Before, After []string // up to Query.Context lines around Text
}

// HitIn is the hit m, on one line, whose text is line.
func HitIn(line string, m editor.Match) Hit {
	p, a, z := preview(line, m.From.Col, m.To.Col)
	return Hit{Match: m, Text: line, Preview: p, PFrom: a, PTo: z}
}

// Result is a file's hits, in order, and, for a file read from disk, its
// stamp as it was read (a replacement checks it has not changed since).
type Result struct {
	File  File
	Hits  []Hit
	Stamp workspace.FileStamp
}

// Batch is what a search found since its last batch. The last one has
// Done set, with whether the cap was reached, how many files were searched
// and skipped (binary, too large, unreadable), and an invalid pattern's
// error.
type Batch struct {
	Results   []Result
	Searched  int
	Skipped   int
	Done      bool
	Truncated bool
	Err       error
}

// under reports a file globs name, or a folder it is in: by its path in its
// folder, or its path on disk for a glob that is one.
func under(globs []string, f File) bool {
	return workspace.MatchUnder(globs, f.Rel) ||
		slices.ContainsFunc(globs, func(g string) bool { return filepath.IsAbs(g) && workspace.MatchUnder([]string{g}, f.Path) })
}

// FolderGlob is the glob for the files under folder and no other: a path in
// the project (from its top) or an absolute one.
func FolderGlob(folder string) string {
	folder = strings.NewReplacer("*", "?", "[", "?", ",", "?").Replace(filepath.ToSlash(folder)) // a glob's own characters, and the list's comma
	if filepath.IsAbs(folder) {
		return folder
	}
	return "./" + folder
}

// Run searches files in order for q, streaming batches to emit (from this
// goroutine) until it is done, has limit hits, or ctx is cancelled (then
// nothing more is emitted).
func Run(ctx context.Context, files []File, q Query, limit int, emit func(Batch)) {
	searcher, err := editor.NewSearcher(q.Text, q.Options)
	if err != nil || q.Text == "" {
		emit(Batch{Done: true, Err: err})
		return
	}
	var b Batch
	hits, last := 0, time.Now()
	for _, f := range files {
		if ctx.Err() != nil {
			return
		}
		if len(q.Include) > 0 && !under(q.Include, f) || under(q.Exclude, f) {
			continue
		}
		text, stamp, ok := read(f)
		if !ok {
			b.Skipped++
			continue
		}
		b.Searched++
		ms, truncated := searcher.FindAll(text, limit-hits)
		if len(ms) > 0 {
			r := Result{File: f, Hits: make([]Hit, len(ms)), Stamp: stamp}
			for i, m := range ms {
				line := text.Line(m.From.Line)
				r.Hits[i] = HitIn(line, m)
				if q.Context > 0 {
					l := m.From.Line
					r.Hits[i].Before = text.LinesRange(nil, l-q.Context, l)
					r.Hits[i].After = text.LinesRange(nil, l+1, l+1+q.Context)
				}
			}
			r.File.Text = nil // the snapshot stays with the caller
			b.Results = append(b.Results, r)
			hits += len(ms)
		}
		if truncated || hits >= limit {
			b.Truncated = true
			break
		}
		if time.Since(last) >= batchEvery && len(b.Results) > 0 {
			emit(b)
			b.Results, last = nil, time.Now()
		}
	}
	if ctx.Err() != nil {
		return
	}
	b.Done = true
	emit(b)
}

// read is f's text: its unsaved one, else the disk's when it is text
// (workspace.Parse's rule) and not over MaxFileBytes, with its stamp
// before reading (a write meanwhile shows as a change).
func read(f File) (buffer.Text, workspace.FileStamp, bool) {
	if f.Text != nil {
		return *f.Text, workspace.FileStamp{}, true
	}
	fh, err := os.Open(f.Path)
	if err != nil {
		return buffer.Text{}, workspace.FileStamp{}, false
	}
	defer fh.Close()
	fi, err := fh.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > MaxFileBytes {
		return buffer.Text{}, workspace.FileStamp{}, false
	}
	data, err := io.ReadAll(io.LimitReader(fh, MaxFileBytes+1))
	if err != nil || len(data) > MaxFileBytes {
		return buffer.Text{}, workspace.FileStamp{}, false
	}
	parsed, err := workspace.Parse(f.Rel, data)
	if errors.Is(err, workspace.ErrBinary) || err != nil {
		return buffer.Text{}, workspace.FileStamp{}, false
	}
	return buffer.New(parsed.Lines), workspace.StampOf(fi), true
}

// preview is line with its leading space trimmed and cut to about
// previewLead bytes before [from, to) (at a word's start: cutStart) and
// maxPreview in all ("…" where it was cut), and where the match is in it.
func preview(line string, from, to int) (string, int, int) {
	start := len(line) - len(strings.TrimLeft(line, " \t"))
	start = min(start, from)
	if from-start > previewLead {
		start = max(cutStart(line, runeStart(line, from-previewLead), from), start)
	}
	end := len(line)
	if end-start > maxPreview {
		end = runeStart(line, start+maxPreview)
	}
	p := line[start:end]
	shift := start
	if start > 0 && start > len(line)-len(strings.TrimLeft(line, " \t")) {
		p, shift = "…"+p, start-len("…")
	}
	if end < len(line) {
		p += "…"
	}
	return p, min(from-shift, len(p)), min(to-shift, len(p))
}

// cutStart is where a preview cut near cut begins, never past from: the
// start of the word cut falls in when that is near, else the next word's,
// so a preview never begins with part of a word or with spaces.
func cutStart(line string, cut, from int) int {
	back := cut
	for back > 0 && wordByte(line[back-1]) && wordByte(line[back]) {
		back--
	}
	if back < cut && cut-back <= previewLead {
		return back
	}
	at := cut
	for at < from && wordByte(line[at]) && back < cut { // inside a long word: past it
		at++
	}
	for at < from && !wordByte(line[at]) {
		at++
	}
	return at
}

// wordByte reports a byte of a word: a letter, digit or _, or part of a
// character past ASCII (so a cut never splits one).
func wordByte(b byte) bool {
	return b == '_' || b >= 0x80 || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// runeStart moves i back onto the first byte of the character it is in.
func runeStart(s string, i int) int {
	for i > 0 && i < len(s) && s[i]&0xC0 == 0x80 {
		i--
	}
	return i
}

// Locate is the matches of hits still where they were found in t (a hit
// whose line changed since is left out, its match gone or moved), in
// order, with what replacing each with repl inserts (regex groups
// expanded: editor.Searcher.ReplacementIn). searcher is the query's.
func Locate(searcher *editor.Searcher, t buffer.Text, hits []Hit, repl string) ([]editor.Match, []string) {
	var ms []editor.Match
	var reps []string
	line, found := -1, []editor.Match(nil)
	for _, h := range hits {
		l := h.Match.From.Line
		if l >= t.Lines() {
			continue
		}
		if l != line { // a match never spans lines, so its line alone says
			line, found = l, nil
			if t.Line(l) == h.Text {
				found, _ = searcher.FindAll(buffer.New([]string{h.Text}), math.MaxInt)
			}
		}
		for _, m := range found {
			if m.From.Col == h.Match.From.Col && m.To.Col == h.Match.To.Col {
				m.From.Line, m.To.Line = l, l
				ms = append(ms, m)
				reps = append(reps, searcher.ReplacementIn(h.Text, m, repl))
				break
			}
		}
	}
	return ms, reps
}

// Replace is t with each of ms (in order, not overlapping) replaced by
// reps' text.
func Replace(t buffer.Text, ms []editor.Match, reps []string) buffer.Text {
	for i := len(ms) - 1; i >= 0; i-- { // from the end, so the earlier places hold
		t, _ = t.Replace(ms[i].From, ms[i].To, reps[i])
	}
	return t
}
