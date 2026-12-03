package app

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

func TestBuildReportURLScrubsEscapesAndOrdersFrames(t *testing.T) {
	stack := strings.Join([]string{
		"github.com/lunguini/flatte.(*loop).handle(...) ",
		"\t/Users/alice/go/pkg/mod/github.com/lunguini/flatte/loop.go:20 +0x1",
		"github.com/example/private.Fail(...) ",
		"\t/Users/alice/go/pkg/mod/github.com/example/private/fail.go:2 +0x3",
		"github.com/lunguini/penne/internal/app.(*State).onPanic(...) ",
		"\t/Users/alice/Projects/penne/internal/app/panics.go:22 +0x2",
	}, "\n")
	value := "bad & sad: /Users/alice/private.txt and /tmp/token"
	address := buildReportURL(reportCrash, "1.2.3+build & beta", "macOS 15.4 (arm64)", reportPanic{
		Where: "panics.go:22 github.com/lunguini/penne/internal/app.(*State).onPanic",
		Value: value,
		Stack: stack,
		Home:  "/Users/alice",
	})
	parsed, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	if parsed.Host != "github.com" || query.Get("template") != "crash.yml" {
		t.Fatalf("issue URL: %s", address)
	}
	if query.Get("version") != "1.2.3+build & beta" || query.Get("os") != "macOS 15.4 (arm64)" {
		t.Fatalf("version/OS were not prefilled: %v", query)
	}
	if query.Get("where") != "panics.go:22 github.com/lunguini/penne/internal/app.(*State).onPanic" {
		t.Fatalf("where field = %q", query.Get("where"))
	}
	if got, want := query.Get("panic"), "bad & sad: ~/private.txt and [path]"; got != want {
		t.Fatalf("scrubbed panic = %q, want %q", got, want)
	}
	if got, want := scrubReportText(`C:\Users\alice\private.txt and D:\temp\secret`, `C:\Users\alice`), `~\private.txt and [path]`; got != want {
		t.Fatalf("scrubbed Windows paths = %q, want %q", got, want)
	}
	if !strings.Contains(parsed.RawQuery, "panic="+url.QueryEscape(query.Get("panic"))) {
		t.Fatalf("panic value was not escaped: %s", parsed.RawQuery)
	}
	frames := query.Get("stack")
	penne := "github.com/lunguini/penne/internal/app.(*State).onPanic (panics.go:22)"
	flatte := "github.com/lunguini/flatte.(*loop).handle (loop.go:20)"
	if !strings.HasPrefix(frames, penne+"\n"+flatte) {
		t.Fatalf("Penne and Flatte frames not ordered first:\n%s", frames)
	}
	if strings.Contains(frames, "/Users/") || strings.Contains(frames, "example/private") || strings.Contains(frames, "runtime.") {
		t.Fatalf("stack retained a private or external frame:\n%s", frames)
	}
}

func TestBuildReportURLCapsEscapedLengthAndTrimsStack(t *testing.T) {
	frame := "github.com/lunguini/penne/internal/app.(*State).onPanic(...)\n\t/Users/alice/penne/internal/app/panics.go:22 +0x2\n"
	address := buildReportURL(reportCrash, "dev", "macOS 15 (arm64)", reportPanic{
		Where: "panics.go:22 github.com/lunguini/penne/internal/app.(*State).onPanic",
		Value: "something broke",
		Stack: strings.Repeat(frame, 500),
		Home:  "/Users/alice",
	})
	parsed, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	if len(address) > issueURLLimit {
		t.Fatalf("URL length = %d, limit %d", len(address), issueURLLimit)
	}
	stack := parsed.Query().Get("stack")
	if !strings.HasPrefix(stack, "github.com/lunguini/penne/internal/app.(*State).onPanic (panics.go:22)") || !strings.Contains(stack, "…") {
		t.Fatalf("stack was not trimmed from its first Penne frame:\n%s", stack)
	}

	bug, err := url.Parse(buildReportURL(reportBug, "1.2.3", "macOS 15 (arm64)", reportPanic{}))
	if err != nil {
		t.Fatal(err)
	}
	if bug.Query().Get("template") != "bug.yml" || bug.Query().Get("version") != "1.2.3" || bug.Query().Get("os") != "macOS 15 (arm64)" {
		t.Fatalf("bug report prefill: %v", bug.Query())
	}
	if bug.Query().Has("stack") || bug.Query().Has("panic") || bug.Query().Has("where") {
		t.Fatalf("bug report contains crash fields: %v", bug.Query())
	}
}

func TestPreviousCrashIsOfferedOnlyOnce(t *testing.T) {
	t.Parallel()
	logs := t.TempDir()
	crashPath := filepath.Join(logs, "crash-20261202-120000.000.log")
	contents := "panic: fatal problem\n\ngoroutine 1 [running]:\ngithub.com/lunguini/penne/internal/app.(*State).Handle(...)\n\t/Users/alice/penne/internal/app/app.go:50 +0x1\nruntime.goexit(...)\n\t/usr/local/go/src/runtime/asm_arm64.s:123 +0x1\n"
	if err := os.WriteFile(crashPath, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	revealed := make(chan string, 1)
	newDriver := func() *flatest.Driver[State] {
		s := testState(t, copyFixture(t), func(d *deps) {
			d.panicLogDir = func() (string, error) { return logs, nil }
			d.revealPath = func(_ context.Context, path string) error { revealed <- path; return nil }
			d.reportOSInfo = func() string { return "macOS 15 (arm64)" }
		})
		d := flatest.Start(App(s), 120)
		t.Cleanup(d.Close)
		d.Settle()
		return d
	}

	first := newDriver()
	dialog, ok := first.Dialog()
	if !ok || dialog.Alert == nil || dialog.Alert.Title != "Penne quit unexpectedly last time" {
		t.Fatalf("previous crash alert: %+v", dialog)
	}
	if strings.Join(dialog.Alert.Buttons, "|") != "Report on GitHub|Show Log|Dismiss" {
		t.Fatalf("crash alert buttons: %v", dialog.Alert.Buttons)
	}
	if _, err := os.Stat(crashPath + ".offered"); err != nil {
		t.Fatalf("crash was not marked offered: %v", err)
	}
	first.Answer(flatte.DialogResult{Button: crashShowLogButton})
	first.Settle()
	select {
	case got := <-revealed:
		if got != crashPath {
			t.Fatalf("revealed %q, want %q", got, crashPath)
		}
	default:
		t.Fatal("Show Log did not reveal the crash file")
	}

	second := newDriver()
	if dialog, ok := second.Dialog(); ok {
		t.Fatalf("previous crash was offered again: %+v", dialog)
	}
}

func TestPruneCrashLogsKeepsNewest(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 7; i++ {
		name := "crash-20261202-12000" + string(rune('0'+i)) + ".000.log"
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("crash"), 0o600); err != nil {
			t.Fatal(err)
		}
		if i < 4 {
			if err := os.WriteFile(path+".offered", nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	pruneCrashLogs(dir, 3, "")
	files, err := filepath.Glob(filepath.Join(dir, "crash-*.log"))
	if err != nil || len(files) != 3 {
		t.Fatalf("kept %d crash logs, err=%v", len(files), err)
	}
	for i := 0; i < 4; i++ {
		old := filepath.Join(dir, "crash-20261202-12000"+string(rune('0'+i))+".000.log")
		if _, err := os.Stat(old); !os.IsNotExist(err) {
			t.Fatalf("old crash log %q remains: %v", old, err)
		}
		if _, err := os.Stat(old + ".offered"); !os.IsNotExist(err) {
			t.Fatalf("old crash marker %q remains: %v", old+".offered", err)
		}
	}
}

func TestPruneCrashLogsDropsEarlierEmptyLogs(t *testing.T) {
	dir := t.TempDir()
	crash := filepath.Join(dir, "crash-20261202-120000.000.log")
	if err := os.WriteFile(crash, []byte("fatal error: concurrent map writes"), 0o600); err != nil {
		t.Fatal(err)
	}
	var current string
	for i := 1; i <= 6; i++ { // six clean launches after the crash
		current = filepath.Join(dir, "crash-20261202-12000"+string(rune('0'+i))+".000.log")
		if err := os.WriteFile(current, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		pruneCrashLogs(dir, 5, current)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "crash-*.log"))
	if len(files) != 2 || files[0] != crash || files[1] != current {
		t.Fatalf("kept %v, want the crash and the current run's log", files)
	}
}

func TestHelpMenuReportIssueOpensBugForm(t *testing.T) {
	t.Parallel()
	opened := make(chan string, 1)
	s := testState(t, copyFixture(t), func(d *deps) {
		d.openURL = func(_ context.Context, address string) error { opened <- address; return nil }
		d.reportOSInfo = func() string { return "macOS 15.4 (arm64)" }
	})
	d := flatest.Start(App(s), 120)
	t.Cleanup(d.Close)
	d.Settle()
	menus := Menus(s)
	var help flatte.Menu
	found := false
	for i := range menus {
		if menus[i].Title == "Help" {
			help, found = menus[i], true
			break
		}
	}
	if !found || len(help.Items) != 1 || help.Items[0].ID != mReportIssue || help.Items[0].Label != "Report an Issue…" || help.Items[0].Role != flatte.MenuRoleNone {
		t.Fatalf("Help menu: %+v", help)
	}
	d.Send(flatte.MenuEvent{ID: mReportIssue})
	d.Settle()
	select {
	case address := <-opened:
		parsed, err := url.Parse(address)
		if err != nil || parsed.Query().Get("template") != "bug.yml" || parsed.Query().Get("version") != "dev" || parsed.Query().Get("os") != "macOS 15.4 (arm64)" {
			t.Fatalf("bug report URL %q, parse error %v", address, err)
		}
	default:
		t.Fatal("Help ▸ Report an Issue… did not emit an open-URL effect")
	}
}
