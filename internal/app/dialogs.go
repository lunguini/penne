package app

import "github.com/lunguini/flatte"

// Dialogs are asked for through these: the workspace that asks shows in its
// window first, as it may be behind another tab (ast-grep one-dialog-way).

func (s *State) alert(fx flatte.Effects[State], name string, d flatte.AlertDialog, then func(*State, int, error)) {
	s.comeForward()
	flatte.Alert(fx, name, d, then)
}

func (s *State) chooseOpen(fx flatte.Effects[State], name string, d flatte.OpenDialog, then func(*State, []string, error)) {
	s.comeForward()
	flatte.OpenFile(fx, name, d, then)
}

func (s *State) chooseSave(fx flatte.Effects[State], name string, d flatte.SaveDialog, then func(*State, string, error)) {
	s.comeForward()
	flatte.SaveFile(fx, name, d, then)
}
