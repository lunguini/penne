package app

import (
	"github.com/lunguini/flatte/window"

	"github.com/lunguini/penne/internal/fonts"
)

// WindowOptions is how Penne's window is set up: its size limits, the
// hidden title bar it draws its own header in, and the code and terminal
// font it ships. The app and every window snapshot start from it, so a
// snapshot renders what the window shows.
func WindowOptions() window.Options {
	return window.Options{
		Title: "Penne", Width: 140, Height: 44, MinWidth: 80, MinHeight: 20,
		Autosave: "penne.main", HideTitleBar: true, TitleBarHeight: TitleBarPoints,
		Fonts: fonts.Files(),
	}
}
