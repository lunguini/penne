package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

func TestAPanicShowsAnAlertAndPenneKeepsRunning(t *testing.T) {
	t.Parallel()
	logs := t.TempDir()
	logPath := func(d *deps) {
		d.panicLogDir = func() (string, error) { return logs, nil }
		d.panicked = nil // this test panics on purpose
	}
	app := App(testState(t, copyFixture(t), logPath))
	handle := app.Handle
	app.Handle = func(s *State, ev flatte.Event, fx flatte.Effects[State]) {
		if k, ok := ev.(flatte.KeyEvent); ok && k.Key == flatte.KeyF12 {
			var m map[string]int
			m["x"] = 1 //nolint:staticcheck // the bug this test recovers from
		}
		handle(s, ev, fx)
	}
	d := flatest.Start(app, 120)
	t.Cleanup(d.Close)
	d.Settle()

	d.Send(key(flatte.KeyF12))
	d.Settle()
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || dlg.Alert.Title != "Something went wrong" {
		t.Fatalf("no alert: %+v", dlg)
	}
	msg := dlg.Alert.Message
	for _, want := range []string{"kept running", "assignment to entry in nil map", "panics_test.go:", "Details: "} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message lacks %q:\n%s", want, msg)
		}
	}
	files, _ := filepath.Glob(filepath.Join(logs, "panic-*.log"))
	if len(files) != 1 {
		t.Fatalf("%d logs", len(files))
	}
	if b, _ := os.ReadFile(files[0]); !strings.Contains(string(b), "goroutine") {
		t.Fatalf("the log has no stack:\n%s", b)
	}

	// The same error again: counted, not logged or alerted again.
	d.Answer(flatte.DialogResult{Button: panicOK})
	d.Send(key(flatte.KeyF12))
	d.Settle()
	if s := d.State(); !strings.Contains(s.notice, "again (2 times)") {
		t.Fatalf("notice %q", s.notice)
	}
	if _, ok := d.Dialog(); ok {
		t.Fatal("a repeat alerted again")
	}
	if files, _ := filepath.Glob(filepath.Join(logs, "panic-*.log")); len(files) != 1 {
		t.Fatalf("a repeat wrote a log: %d", len(files))
	}

	// It keeps happening: Penne offers to quit, once; Keep Running goes on.
	d.Send(key(flatte.KeyF12))
	d.Settle()
	dlg, ok = d.Dialog()
	if !ok || dlg.Alert == nil || dlg.Alert.Title != "This error keeps happening" || dlg.Alert.Buttons[panicQuit] != "Quit Penne" {
		t.Fatalf("no quit offer: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Button: panicKeep})
	for range 3 {
		d.Send(key(flatte.KeyF12))
		d.Settle()
	}
	if _, ok := d.Dialog(); ok {
		t.Fatal("the offer came back after Keep Running")
	}

	// Penne goes on: the files still open.
	selectPath(t, d, "README.md")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s := d.State(); s.currentFile().path != "README.md" || !s.currentFile().ready() {
		t.Fatalf("after the panic: %q", s.currentFile().path)
	}
}

// Quit Penne in the repeating-error alert quits as ⌘Q does.
func TestARepeatingPanicOffersToQuit(t *testing.T) {
	t.Parallel()
	app := App(testState(t, copyFixture(t), func(d *deps) { d.panicked = nil }))
	handle := app.Handle
	app.Handle = func(s *State, ev flatte.Event, fx flatte.Effects[State]) {
		if k, ok := ev.(flatte.KeyEvent); ok && k.Key == flatte.KeyF12 {
			var m map[string]int
			m["x"] = 1 //nolint:staticcheck // the bug this test recovers from
		}
		handle(s, ev, fx)
	}
	d := flatest.Start(app, 120)
	t.Cleanup(d.Close)
	d.Settle()
	d.Send(key(flatte.KeyF12))
	d.Settle()
	d.Answer(flatte.DialogResult{Button: panicOK})
	for range panicRepeats - 1 {
		d.Send(key(flatte.KeyF12))
		d.Settle()
	}
	if dlg, ok := d.Dialog(); !ok || dlg.Alert == nil || dlg.Alert.Title != "This error keeps happening" {
		t.Fatalf("no quit offer: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Button: panicQuit})
	if !d.Quit() {
		t.Fatal("Quit Penne did not quit")
	}
}
