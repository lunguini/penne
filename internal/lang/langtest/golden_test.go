package langtest

import "testing"

func TestAskedOnly(t *testing.T) {
	golden := "# line comment\n\n\tplain nim\n# true\n\tgo nim\n# templates\na\nb\n\t= nim\nc\n\t= go\n# settings\nx | y\n"
	want := "# line comment\n\n\tplain\n# true\n\tgo\n# templates\nc\n\t= go\n# settings\nx | y\n"
	if got := AskedOnly(golden, map[string]bool{"go": true, "plain": true}); got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
	if got := AskedOnly(golden, map[string]bool{"go": true, "plain": true, "nim": true}); got != golden {
		t.Errorf("all asked: %q", got)
	}
}
