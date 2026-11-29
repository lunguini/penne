package app

import (
	"errors"
	"testing"
)

func TestAnOlderWriteNeverReplacesANewerOne(t *testing.T) {
	t.Parallel()
	var o ordered
	old, newer, failing := o.ticket(), o.ticket(), o.ticket()
	var wrote []string
	save := func(name string) func() error {
		return func() error { wrote = append(wrote, name); return nil }
	}
	o.write("f", newer, save("newer"))
	o.write("f", old, save("old"))
	o.write("g", old, save("other file"))
	if err := o.write("f", failing, func() error { return errors.New("full") }); err == nil {
		t.Fatal("the error was lost")
	}
	o.write("f", newer, save("again")) // the failed one wrote nothing to keep
	if len(wrote) != 3 || wrote[0] != "newer" || wrote[1] != "other file" || wrote[2] != "again" {
		t.Fatalf("wrote %q", wrote)
	}
}
