package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lunguini/flatte"
)

// Panic alert buttons.
const (
	panicOK = iota
	panicCopy
)

// panicState is the caught-error alert: up while one shows, and how many
// more were caught meanwhile (one alert at a time).
type panicState struct {
	showing bool
	more    int
}

// onPanic answers a panic Flatte caught in Penne's code: the details go to
// a log, and an alert says what happened in short — Penne keeps running
// from where it was.
func (s *State) onPanic(p flatte.Panic, fx flatte.Effects[State]) {
	details := fmt.Sprintf("Penne caught a panic at %s\n\n%v\n\n%s", time.Now().Format(time.RFC3339), p, p.Stack)
	logged := writePanicLog(details)
	if s.panics.showing {
		s.panics.more++
		s.notice = fmt.Sprintf("%d more errors caught (Penne kept running)", s.panics.more)
		return
	}
	s.panics.showing, s.panics.more = true, 0
	flatte.Alert(fx, "panic.alert", flatte.AlertDialog{
		Title:   "Something went wrong",
		Message: panicMessage(p, logged),
		Buttons: []string{"OK", "Copy Details"},
	}, func(s *State, button int, err error) {
		s.panics.showing = false
		if err == nil && button == panicCopy {
			fx.SetClipboard(details)
		}
	})
}

// panicMessage is the alert's text: that Penne is still running, the
// cause in short, where in the code, and where the details are.
func panicMessage(p flatte.Panic, logged string) string {
	cause := fmt.Sprint(p.Value)
	cause = strings.TrimPrefix(cause, "runtime error: ")
	if r := []rune(cause); len(r) > 160 {
		cause = string(r[:159]) + "…"
	}
	var b strings.Builder
	b.WriteString("Penne caught an error and kept running; your work is safe. ")
	b.WriteString("If something looks off, save and restart.\n\n")
	b.WriteString(cause)
	if w := p.Where(); w != "" {
		b.WriteString("\n(" + w + ")")
	}
	if logged != "" {
		b.WriteString("\n\nDetails: " + tildePath(logged))
	}
	return b.String()
}

// panicLogDir is where caught panics are written (beside the settings);
// tests point it elsewhere.
var panicLogDir = func() (string, error) {
	p, err := configPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), "logs"), nil
}

// writePanicLog writes details to a new log file and returns its path ("":
// not written).
func writePanicLog(details string) string {
	dir, err := panicLogDir()
	if err != nil || dir == "" {
		return ""
	}
	if os.MkdirAll(dir, 0o700) != nil {
		return ""
	}
	path := filepath.Join(dir, "panic-"+time.Now().Format("20060102-150405.000")+".log")
	if os.WriteFile(path, []byte(details), 0o600) != nil {
		return ""
	}
	return path
}
