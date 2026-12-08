package zmx

import (
	"strings"
	"testing"
)

func TestParseList(t *testing.T) {
	out := "  name=penne-api-1a2b\tpid=13115\tclients=1\tcreated=1796050661\tcwd=file://host.local/Users/me/api\n" +
		"  name=done\tpid=7\tclients=0\tended=1796050662\texit_code=0\n" +
		"garbage line\n"
	got := parseList(out)
	if len(got) != 1 {
		t.Fatalf("sessions %+v", got)
	}
	if s := got["penne-api-1a2b"]; s.Pid != 13115 || s.Dir != "/Users/me/api" || s.Clients != 1 {
		t.Fatalf("session %+v", s)
	}
	if len(parseList("No sessions found in /tmp/zmx-501\n")) != 0 {
		t.Fatal("the empty message read as a session")
	}
}

func TestNamesAndArgv(t *testing.T) {
	n, other := NewName("my project/x"), NewName("my project/x")
	if !strings.HasPrefix(n, Prefix+"my_project_x-") || len(n) != len(Prefix+"my_project_x-")+8 || n == other {
		t.Fatalf("name %q", n)
	}
	argv := Argv("/bin/zmx", "penne-a-1", "a b", []string{"/bin/zsh", "-l"})
	want := []string{"/bin/zmx", "attach", "--labels", "app=penne project=a_b", "penne-a-1", "/bin/zsh", "-l"}
	if strings.Join(argv, "|") != strings.Join(want, "|") {
		t.Fatalf("argv %q", argv)
	}
}

func TestOwned(t *testing.T) {
	if !Owned(NewName("api")) || Owned("work") || Owned("penne") {
		t.Fatal("Owned")
	}
}
