package lang

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"testing/fstest"
)

// A user's server without a command changes the one there is, Penne's or
// that of the language extended; where there is none it is said, and with a
// command it is another server.
func TestPartOfAServer(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{}
	for id, text := range map[string]string{
		"go":         `{"server": {"args": ["-v"], "settings": {"mine": {"on": true}}}}`,
		"typescript": `{"server": {"command": "mine"}}`,
		"gox":        `{"extends": "go", "server": {"settings": {"mine": {"two": 2}}}}`,
		"python":     `{"server": null}`,
		"brew":       `{"extensions": [".brew"], "server": {"args": ["x"]}}`,
	} {
		files[id+"/"+configFile] = &fstest.MapFile{Data: []byte(text)}
	}
	folders, wrong := Read(files)
	set, more := folders.With()
	if wrong = append(wrong, more...); len(wrong) != 1 || wrong[0].String() != "brew/language.json:1: a server needs a command" {
		t.Errorf("wrong: %v", wrong)
	}
	was, now := Builtin().For("go").Server, set.For("go").Server
	if now.Command != was.Command || now.Install != was.Install || !slices.Equal(now.Args, []string{"-v"}) {
		t.Errorf("go's is %+v", now)
	}
	settings := func(s *Server) (out map[string]any) {
		b, _ := json.Marshal(s.Settings)
		_ = json.Unmarshal(b, &out)
		return out
	}
	want := settings(was)
	if want == nil {
		want = map[string]any{}
	}
	want["mine"] = map[string]any{"on": true}
	if got := settings(now); !reflect.DeepEqual(got, want) {
		t.Errorf("go's settings are %v, not %v", got, want)
	}
	want["mine"] = map[string]any{"on": true, "two": 2.0}
	if s := set.For("gox").Server; s == nil || s.Command != was.Command || !reflect.DeepEqual(settings(s), want) {
		t.Errorf("gox's is %+v", s)
	}
	if s := set.For("typescript").Server; s.Command != "mine" || s.Install != "" {
		t.Errorf("typescript's is %+v", s)
	}
	if s := set.For("python").Server; s != nil {
		t.Errorf("python's is %+v", s)
	}
	if again := Builtin().For("go").Server; !reflect.DeepEqual(again, was) {
		t.Error("Penne's own changed")
	}
}

// How a server follows files that move is one of two words.
func TestAServerMovesFiles(t *testing.T) {
	t.Parallel()
	for id, want := range map[string]Moves{"go": MovesFolders, "typescript": MovesFiles, "vue": MovesFiles, "rust": MovesFiles, "python": ""} {
		if s := Builtin().For(id).Server; s == nil || s.MovesFiles != want {
			t.Errorf("%s's is %+v", id, s)
		}
	}
	_, wrong := Read(fstest.MapFS{"brew/" + configFile: {Data: []byte(`{"server": {"command": "x", "movesFiles": "yes"}}`)}})
	if len(wrong) != 1 {
		t.Errorf("wrong: %v", wrong)
	}
}
