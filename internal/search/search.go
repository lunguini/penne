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
	"os"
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
}

// Hit is one match: its line (0-based) and bytes in that line, and the
// line's preview, trimmed, with the match's bytes in it.
type Hit struct {
	Line, From, To int
	Preview        string
	PFrom, PTo     int
}

// Result is a file's hits, in order.
type Result struct {
	File File
	Hits []Hit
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
		if len(q.Include) > 0 && !workspace.MatchUnder(q.Include, f.Rel) || workspace.MatchUnder(q.Exclude, f.Rel) {
			continue
		}
		text, ok := read(f)
		if !ok {
			b.Skipped++
			continue
		}
		b.Searched++
		ms, truncated := searcher.FindAll(text, limit-hits)
		if len(ms) > 0 {
			r := Result{File: f, Hits: make([]Hit, len(ms))}
			for i, m := range ms {
				line := text.Line(m.From.Line)
				p, a, z := preview(line, m.From.Col, m.To.Col)
				r.Hits[i] = Hit{Line: m.From.Line, From: m.From.Col, To: m.To.Col, Preview: p, PFrom: a, PTo: z}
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
// (workspace.Parse's rule) and not over MaxFileBytes.
func read(f File) (buffer.Text, bool) {
	if f.Text != nil {
		return *f.Text, true
	}
	fh, err := os.Open(f.Path)
	if err != nil {
		return buffer.Text{}, false
	}
	defer fh.Close()
	if fi, err := fh.Stat(); err != nil || !fi.Mode().IsRegular() || fi.Size() > MaxFileBytes {
		return buffer.Text{}, false
	}
	data, err := io.ReadAll(io.LimitReader(fh, MaxFileBytes+1))
	if err != nil || len(data) > MaxFileBytes {
		return buffer.Text{}, false
	}
	parsed, err := workspace.Parse(f.Rel, data)
	if errors.Is(err, workspace.ErrBinary) || err != nil {
		return buffer.Text{}, false
	}
	return buffer.New(parsed.Lines), true
}

// preview is line with its leading space trimmed and cut to at most
// previewLead bytes before [from, to) and maxPreview in all ("…" where it
// was cut), and where the match is in it.
func preview(line string, from, to int) (string, int, int) {
	start := len(line) - len(strings.TrimLeft(line, " \t"))
	start = min(start, from)
	if from-start > previewLead {
		start = runeStart(line, from-previewLead)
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

// runeStart moves i back onto the first byte of the character it is in.
func runeStart(s string, i int) int {
	for i > 0 && i < len(s) && s[i]&0xC0 == 0x80 {
		i--
	}
	return i
}
