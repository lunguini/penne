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
	panicReport
)

// The repeating-error alert's buttons.
const (
	panicQuit = iota
	panicKeep
	panicCopyRepeat
)

// panicRepeats is how often one error must happen before Penne offers to
// quit: a bug on a path every event takes would otherwise alert forever.
const panicRepeats = 3

// panicState is the caught-error alert: up while one shows, how many more
// were caught meanwhile (one alert at a time), and each distinct error
// seen, so a repeating one alerts and logs once.
type panicState struct {
	showing bool
	more    int
	seen    map[string]*seenPanic
}

// seenPanic is one distinct error: how often it happened, and whether the
// quit offer was made for it.
type seenPanic struct {
	count   int
	offered bool
}

// panicKey names a distinct error: where it happened and what it was.
func panicKey(p flatte.Panic) string { return p.Where() + "|" + fmt.Sprint(p.Value) }

// onPanic answers a panic Flatte caught in Penne's code: the details go to
// a log, and an alert says what happened in short — Penne keeps running
// from where it was.
func (s *State) onPanic(p flatte.Panic, fx flatte.Effects[State]) {
	if s.deps.panicked != nil {
		s.deps.panicked(p)
	}
	details := fmt.Sprintf("Penne caught a panic at %s\n\n%v\n\n%s", time.Now().Format(time.RFC3339), p, p.Stack)
	if s.panics.seen == nil {
		s.panics.seen = map[string]*seenPanic{}
	}
	key := panicKey(p)
	if seen := s.panics.seen[key]; seen != nil { // the same error again: counted, logged and alerted once
		seen.count++
		s.notice = fmt.Sprintf("The same error happened again (%d times)", seen.count)
		if seen.count >= panicRepeats && !seen.offered && !s.panics.showing {
			seen.offered = true
			s.offerQuit(p, seen.count, details, fx)
		}
		return
	}
	s.panics.seen[key] = &seenPanic{count: 1}
	logged := s.writePanicLog(details)
	if s.panics.showing {
		s.panics.more++
		s.notice = fmt.Sprintf("%d more errors caught (Penne kept running)", s.panics.more)
		return
	}
	s.panics.showing, s.panics.more = true, 0
	flatte.Alert(fx, "panic.alert", flatte.AlertDialog{
		Title:   "Something went wrong",
		Message: s.panicMessage(p, logged),
		Buttons: []string{"OK", "Copy Details", "Report on GitHub"},
	}, func(s *State, button int, err error) {
		s.panics.showing = false
		if err != nil {
			return
		}
		switch button {
		case panicCopy:
			fx.SetClipboard(details)
		case panicReport:
			home, _ := s.deps.homeDir()
			s.openCrashReport(reportPanic{
				Where: p.Where(), Value: fmt.Sprint(p.Value), Stack: string(p.Stack), Home: home,
			}, logged, fx)
		}
	})
}

// offerQuit is the alert for an error that keeps happening: Penne may not
// work until it restarts, so it offers to quit (as ⌘Q does, unsaved work
// kept or asked about) or to keep running without asking again.
func (s *State) offerQuit(p flatte.Panic, count int, details string, fx flatte.Effects[State]) {
	s.panics.showing = true
	cause := strings.TrimPrefix(fmt.Sprint(p.Value), "runtime error: ")
	msg := fmt.Sprintf("The same error happened %d times, so part of Penne is stuck. Quit and open Penne again; quitting keeps your work as ⌘Q does.\n\n%s", count, cause)
	if w := p.Where(); w != "" {
		msg += "\n(" + w + ")"
	}
	flatte.Alert(fx, "panic.repeat", flatte.AlertDialog{
		Title:   "This error keeps happening",
		Message: msg,
		Buttons: []string{"Quit Penne", "Keep Running", "Copy Details"},
	}, func(s *State, button int, err error) {
		s.panics.showing = false
		switch {
		case err != nil:
		case button == panicQuit:
			s.requestQuit(fx)
		case button == panicCopyRepeat:
			fx.SetClipboard(details)
		}
	})
}

// panicMessage is the alert's text: that Penne is still running, the
// cause in short, where in the code, and where the details are.
func (s *State) panicMessage(p flatte.Panic, logged string) string {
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
		b.WriteString("\n\nDetails: " + s.tildePath(logged))
	}
	return b.String()
}

// writePanicLog writes details to a new log file and returns its path ("":
// not written).
func (s *State) writePanicLog(details string) string {
	dir, err := s.deps.panicLogDir()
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
