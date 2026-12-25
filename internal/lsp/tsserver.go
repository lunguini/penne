package lsp

import (
	"context"
	"encoding/json"
	"errors"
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
	if s.beside != nil {
		s = s.beside
	}
	name, err := json.Marshal(command)
	if err != nil {
		return err
	}
	arguments, err := json.Marshal(map[string]any{"file": file, "line": at.Line + 1, "offset": at.Character + 1})
	if err != nil {
		return err
	}
	body, err := s.tsserver(ctx, []json.RawMessage{name, arguments})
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

func fileRanges(spans []tsSpan) []FileRange {
	out := make([]FileRange, len(spans))
	for i, l := range spans {
		out[i] = FileRange{File: l.File, Range: Range{Start: l.Start.position(), End: l.End.position()}}
	}
	return out
}
