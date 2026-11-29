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
	logPath := func(d *deps) { d.panicLogDir = func() (string, error) { return logs, nil } }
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

	// Another while the alert is up: counted, not a second alert.
	d.Send(key(flatte.KeyF12))
	d.Settle()
	if s := d.State(); !strings.Contains(s.notice, "1 more errors caught") {
		t.Fatalf("notice %q", s.notice)
	}
	d.Answer(flatte.DialogResult{Button: panicOK})
	if _, ok := d.Dialog(); ok {
		t.Fatal("a second alert stacked up")
	}

	// Penne goes on: the files still open.
	selectPath(t, d, "README.md")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s := d.State(); s.currentFile().path != "README.md" || !s.currentFile().ready() {
		t.Fatalf("after the panic: %q", s.currentFile().path)
	}
}
