package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestWithoutPSN(t *testing.T) {
	t.Parallel()
	args, psn := withoutPSN([]string{"-psn_0_12345", "-tui", "dir"})
	if !psn || !reflect.DeepEqual(args, []string{"-tui", "dir"}) {
		t.Fatalf("withoutPSN = %q, %v", args, psn)
	}
	args, psn = withoutPSN([]string{"-version"})
	if psn || !reflect.DeepEqual(args, []string{"-version"}) {
		t.Fatalf("withoutPSN = %q, %v", args, psn)
	}
}

func TestAppLaunch(t *testing.T) {
	t.Parallel()
	const bundle = "/Applications/Penne.app/Contents/MacOS/penne"
	for _, c := range []struct {
		name string
		l    launch
		want bool
	}{
		{"Finder", launch{exe: bundle}, true},
		{"Launch Services with a psn", launch{exe: bundle, psn: true, term: "xterm"}, true},
		{"terminal through the cask link", launch{exe: bundle, stdinTTY: true, term: "xterm-256color"}, false},
		{"terminal with stdin redirected", launch{exe: bundle, term: "xterm-256color"}, false},
		{"a tty without TERM", launch{exe: bundle, stdinTTY: true}, false},
		{"a project argument", launch{exe: bundle, args: 1}, false},
		{"a project argument with a psn", launch{exe: bundle, args: 1, psn: true}, false},
		{"not in a bundle", launch{exe: "/opt/homebrew/bin/penne"}, false},
		{"a folder named MacOS", launch{exe: "/src/MacOS/penne"}, false},
		{"Contents not in an app", launch{exe: "/src/Penne/Contents/MacOS/penne"}, false},
	} {
		if got := appLaunch(c.l); got != c.want {
			t.Errorf("%s: appLaunch = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAppRoot(t *testing.T) {
	t.Parallel()
	home, last := t.TempDir(), t.TempDir()
	file := filepath.Join(last, "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, last, want string
		launcher         bool
	}{
		{"the last workspace", last, last, false},
		{"first launch", "", home, true},
		{"gone", filepath.Join(last, "gone"), home, true},
		{"a file", file, home, true},
		{"the root folder", "/", home, true},
		{"relative", "src", home, true},
	} {
		root, launcher := appRoot(c.last, home)
		if root != c.want || launcher != c.launcher {
			t.Errorf("%s: appRoot = %q, %v; want %q, %v", c.name, root, launcher, c.want, c.launcher)
		}
	}
}
