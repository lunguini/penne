package lsp

import (
	"context"
	"encoding/json"
	"errors"

	"go.lsp.dev/uri"
)

// What a TypeScript server's own protocol says that LSP does not: it
// answers for any file of the project, open or not, and tells a new name
// apart from the text that keeps the old one beside it. Asked through the
// server's command for it (Service.tsserver); another server has none.

// FileRange is a range in a file, by its path on disk. Before and After are
// what a rename writes around the new name so that another name stays as it
// is: "total: " in { total: sum }, " as sum" in { total as sum }.
type FileRange struct {
	File          string
	Range         Range
	Before, After string
}

var errNoAnswer = errors.New("the TypeScript server did not answer")

// tsPlace is a place as tsserver writes it: from 1, in UTF-16.
type tsPlace struct{ Line, Offset uint32 }

func (p tsPlace) position() Position {
	return Position{Line: max(p.Line, 1) - 1, Character: max(p.Offset, 1) - 1}
}

type tsSpan struct {
	File                   string
	Start, End             tsPlace
	PrefixText, SuffixText string
}

// typescript asks the TypeScript server that answers for s's documents
// about the place at in file.
func (s *Service) typescript(ctx context.Context, command, file string, at Position, answer any) error {
	if ts := s.partner(); ts != nil {
		s = ts
	}
	request, err := tsRequest(command, file, at)
	if err != nil {
		return err
	}
	body, err := s.tsserver(ctx, request)
	return tsAnswer(body, err, answer)
}

// tsRequest is command about the place at in file, as tsserver reads it.
func tsRequest(command, file string, at Position) ([]json.RawMessage, error) {
	name, err := json.Marshal(command)
	if err != nil {
		return nil, err
	}
	arguments, err := json.Marshal(map[string]any{"file": file, "line": at.Line + 1, "offset": at.Character + 1, "filesToSearch": []string{file}})
	return []json.RawMessage{name, arguments}, err
}

// tsAnswer reads tsserver's body into answer.
func tsAnswer(body json.RawMessage, err error, answer any) error {
	if err != nil {
		return err
	}
	if len(body) == 0 || string(body) == "null" {
		return errNoAnswer
	}
	return json.Unmarshal(body, answer)
}

// RenamePlaces is where the name at at in file is written, that one name
// alone: a property or an import of the same name keeps it (Before, After).
func (s *Service) RenamePlaces(ctx context.Context, file string, at Position) ([]FileRange, error) {
	var answer struct {
		Info struct{ CanRename bool }
		Locs []struct {
			File string
			Locs []tsSpan
		}
	}
	if err := s.typescript(ctx, "rename", file, at, &answer); err != nil {
		return nil, err
	}
	if !answer.Info.CanRename {
		return nil, errNoAnswer
	}
	var out []FileRange
	for _, group := range answer.Locs {
		for _, l := range group.Locs {
			out = append(out, FileRange{File: group.File, Range: Range{Start: l.Start.position(), End: l.End.position()}, Before: l.PrefixText, After: l.SuffixText})
		}
	}
	return out, nil
}

// ReferencePlaces is where what is at at in file is used and declared.
func (s *Service) ReferencePlaces(ctx context.Context, file string, at Position) ([]FileRange, error) {
	var answer struct{ Refs []tsSpan }
	err := s.typescript(ctx, "references", file, at, &answer)
	return fileRanges(answer.Refs), err
}

// DefinitionPlaces is where what is at at in file is declared.
func (s *Service) DefinitionPlaces(ctx context.Context, file string, at Position) ([]FileRange, error) {
	var answer []tsSpan
	err := s.typescript(ctx, "definition", file, at, &answer)
	return fileRanges(answer), err
}

// tsHighlights is Highlights from tsserver, which tells the uses that give a
// name its value; its language server calls them all reads.
func (c *client) tsHighlights(ctx context.Context, q PositionQuery) ([]Highlight, error) {
	request, err := tsRequest("documentHighlights", uri.URI(q.URI).FsPath(), q.At)
	if err != nil {
		return nil, err
	}
	body, err := c.tsserver(ctx, request)
	var answer []struct {
		HighlightSpans []struct {
			tsSpan
			Kind string
		}
	}
	if err := tsAnswer(body, err, &answer); err != nil {
		return nil, err
	}
	var out []Highlight
	for _, file := range answer { // the one asked about
		for _, l := range file.HighlightSpans {
			out = append(out, Highlight{Range: Range{Start: l.Start.position(), End: l.End.position()}, Write: l.Kind == "writtenReference"})
		}
	}
	return out, nil
}

func fileRanges(spans []tsSpan) []FileRange {
	out := make([]FileRange, len(spans))
	for i, l := range spans {
		out[i] = FileRange{File: l.File, Range: Range{Start: l.Start.position(), End: l.End.position()}}
	}
	return out
}
