package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/markdown"
	"github.com/lunguini/penne/internal/syntax"
)

// Markdown's own completion: in a link's target, the workspace's files
// (as paths from the document) and, after its "#", the target document's
// headings (as the slugs a link names); after a fence's backticks, the
// languages Penne highlights. Elsewhere the words fallback answers, when
// asked.

// mdSpot is what the text before the cursor is in.
type mdSpot uint8

const (
	mdNone   mdSpot = iota
	mdPath          // a link's target: ](here or ![](here
	mdAnchor        // a link's #anchor: ](#here or ](file.md#here
	mdFence         // an opening fence's language: ```here
)

// mdCompletion is where completion in a Markdown line stands: the spot,
// the byte column what is completed starts at, and for an anchor the
// file before its "#" ("": this document).
type mdCompletion struct {
	spot  mdSpot
	start int
	file  string
}

// markdownTriggers start completion in Markdown as they are typed: a
// link's "(" and "#", a fence's "`".
const markdownTriggers = "(#`"

// mdCompletionMax is the most bytes of another document read for its
// headings.
const mdCompletionMax = 4 << 20

// markdownCompletionAt is where pos stands in Markdown text t.
func markdownCompletionAt(t buffer.Text, pos buffer.Pos) mdCompletion {
	if pos.Line < 0 || pos.Line >= t.Lines() {
		return mdCompletion{}
	}
	line := t.Line(pos.Line)
	before := line[:min(max(pos.Col, 0), len(line))]
	if start, ok := fenceInfoStart(before); ok && !inFence(t, pos.Line) {
		return mdCompletion{spot: mdFence, start: start}
	}
	i := strings.LastIndex(before, "](")
	if i < 0 {
		return mdCompletion{}
	}
	target := before[i+2:]
	if strings.ContainsAny(target, " \t()<>\"'") || strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
		return mdCompletion{}
	}
	if file, _, ok := strings.Cut(target, "#"); ok {
		return mdCompletion{spot: mdAnchor, start: i + 2 + len(file) + 1, file: file}
	}
	return mdCompletion{spot: mdPath, start: i + 2}
}

// fenceInfoStart is where an opening fence's language starts when before
// (a line up to the cursor) is a fence with only a language so far: up to
// three spaces, three or more backticks or tildes, then a word.
func fenceInfoStart(before string) (int, bool) {
	_, n, at := fenceRun(before)
	if n < 3 {
		return 0, false
	}
	for _, r := range before[at:] {
		if !buffer.WordRune(r) && !strings.ContainsRune("_+-.#", r) {
			return 0, false
		}
	}
	return at, true
}

// fenceRun is a fence's marker at the start of line: its character, how
// many there are and where they end (n 0: none).
func fenceRun(line string) (ch byte, n, end int) {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	if i >= len(line) || line[i] != '`' && line[i] != '~' {
		return 0, 0, 0
	}
	ch = line[i]
	j := i
	for j < len(line) && line[j] == ch {
		j++
	}
	return ch, j - i, j
}

// inFence reports whether line i of t is inside a fenced block that a
// line before it opened.
func inFence(t buffer.Text, i int) bool {
	var open byte
	openN := 0
	for l := range i {
		line := t.Line(l)
		ch, n, end := fenceRun(line)
		switch {
		case n < 3:
		case open == 0 && (ch == '~' || !strings.ContainsRune(line[end:], '`')):
			open, openN = ch, n
		case open != 0 && ch == open && n >= openN && strings.TrimSpace(line[end:]) == "":
			open = 0
		}
	}
	return open != 0
}

// completionStart is where what is completed at pos of path's text t
// starts: in Markdown a link's target, its anchor or a fence's language,
// else the word before pos.
func completionStart(path string, t buffer.Text, pos buffer.Pos) int {
	if isMarkdown(path) {
		if at := markdownCompletionAt(t, pos); at.spot != mdNone {
			return at.start
		}
	}
	line := t.Line(pos.Line)
	return wordStart(line, min(max(pos.Col, 0), len(line)))
}

// markdownSource is a Markdown file's source when the cursor is at pos:
// the spot's own items there, else the words fallback when asked (a
// trigger typed elsewhere gives nothing).
func (s *State) markdownSource(f *openFile, pos buffer.Pos) completionSource {
	at := markdownCompletionAt(f.doc.Text(), pos)
	switch at.spot {
	case mdPath:
		dir, self := filepath.Dir(s.copyPath(f.path)), s.copyPath(f.path)
		files := s.searchFiles()
		paths := make([]string, 0, len(files))
		for _, file := range files {
			if file.Path != self {
				paths = append(paths, file.Path)
			}
		}
		return func(ctx context.Context, req completionRequest) (completionList, error) {
			return linkPathItems(ctx, req, at, dir, paths)
		}
	case mdAnchor:
		// The target: this document (the request's text), another one
		// open (its text now) or one on disk only (abs).
		var open *buffer.Text
		disk := ""
		if at.file != "" {
			_, target, abs, ok := s.markdownFileReference(f.path, at.file)
			if !ok {
				return noCompletion
			}
			if o := s.files[target]; o != nil && o.ready() {
				t := o.doc.Text()
				open = &t
			} else {
				disk = abs
			}
		}
		return func(_ context.Context, req completionRequest) (completionList, error) {
			src := req.text.String()
			switch {
			case open != nil:
				src = open.String()
			case disk != "":
				var err error
				if src, err = readHead(disk, mdCompletionMax); err != nil {
					return completionList{}, err
				}
			}
			return headingItems(req, at, markdown.Parse(src)), nil
		}
	case mdFence:
		return func(_ context.Context, req completionRequest) (completionList, error) {
			return fenceItems(req, at), nil
		}
	}
	words := s.wordsSource(f)
	return func(ctx context.Context, req completionRequest) (completionList, error) {
		if req.trigger != 0 && !req.manual {
			return completionList{}, nil
		}
		return words(ctx, req)
	}
}

func noCompletion(context.Context, completionRequest) (completionList, error) {
	return completionList{}, nil
}

// readHead is the first max bytes of the file at path.
func readHead(path string, max int64) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, max))
	return string(b), err
}

// linkPathItems is the files (absolute paths) as link targets from dir,
// ranked by what is typed after "](" and capped; nearer files sort first.
func linkPathItems(ctx context.Context, req completionRequest, at mdCompletion, dir string, files []string) (completionList, error) {
	line := req.text.Line(req.pos.Line)
	typed := line[at.start:min(req.pos.Col, len(line))]
	names := make([]string, 0, len(files))
	for i, p := range files {
		if i%4096 == 0 && ctx.Err() != nil {
			return completionList{}, ctx.Err()
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			continue
		}
		names = append(names, strings.ReplaceAll(filepath.ToSlash(rel), " ", "%20"))
	}
	hits := fuzzy.Rank(typed, names, completionCap+1)
	out := completionList{incomplete: len(hits) > completionCap}
	edit := textEdit{from: buffer.Pos{Line: req.pos.Line, Col: at.start}, to: req.pos}
	for _, h := range hits[:min(len(hits), completionCap)] {
		name := names[h.Index]
		it := completionItem{label: name, kind: kindFile, sort: strconv.Itoa(1000+strings.Count(name, "/")) + name, edit: edit}
		it.edit.text = name
		out.items = append(out.items, it)
	}
	return out, nil
}

// headingItems is doc's headings as anchors, in the document's order.
func headingItems(req completionRequest, at mdCompletion, doc markdown.Doc) completionList {
	var out completionList
	edit := textEdit{from: buffer.Pos{Line: req.pos.Line, Col: at.start}, to: req.pos}
	var walk func([]markdown.Block)
	walk = func(blocks []markdown.Block) {
		for _, b := range blocks {
			if b.Kind == markdown.Heading && b.Anchor != "" {
				it := completionItem{label: b.Anchor, detail: b.Text.Plain(), kind: kindHeading, sort: rankKey(len(out.items)), edit: edit}
				it.edit.text = b.Anchor
				out.items = append(out.items, it)
			}
			walk(b.Blocks)
			for _, item := range b.Items {
				walk(item.Blocks)
			}
		}
	}
	walk(doc.Blocks)
	return out
}

// fenceItems is the languages Penne highlights, by the name a fence
// gives, with their display names.
func fenceItems(req completionRequest, at mdCompletion) completionList {
	var out completionList
	edit := textEdit{from: buffer.Pos{Line: req.pos.Line, Col: at.start}, to: req.pos}
	for _, lang := range syntax.Languages() {
		it := completionItem{label: lang.Name, edit: edit}
		if !strings.EqualFold(lang.Label, lang.Name) {
			it.detail = lang.Label
		}
		it.edit.text = lang.Name
		out.items = append(out.items, it)
	}
	return out
}
