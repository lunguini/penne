package app

import (
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/semdiff"
)

func configLines(text string) []string {
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

func configByPath(changes []configChange) map[string]configChange {
	out := make(map[string]configChange, len(changes))
	for _, change := range changes {
		out[change.path] = change
	}
	return out
}

func TestConfigDiffFileFormats(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		path, format string
	}{
		{"settings.json", "json"},
		{"SETTINGS.JSON", "json"},
		{"settings.yaml", "yaml"},
		{"settings.yml", "yaml"},
		{"settings.toml", "toml"},
		{"README.md", ""},
	} {
		if got := configDiffFormat(tc.path); got != tc.format {
			t.Errorf("configDiffFormat(%q) = %q, want %q", tc.path, got, tc.format)
		}
		if got := isConfigPath(tc.path); got != (tc.format != "") {
			t.Errorf("isConfigPath(%q) = %v, want %v", tc.path, got, tc.format != "")
		}
	}
}

func TestConfigDiffYMLExtension(t *testing.T) {
	t.Parallel()
	if _, ok := configDiff("settings.yml", configLines("enabled: false"), configLines("enabled: true")); !ok {
		t.Fatal("valid YAML with a .yml extension was not parsed")
	}
}

func TestConfigDiffJSONPathsValuesAndLines(t *testing.T) {
	t.Parallel()
	old := configLines(`{
  "production": {
    "pool_size": 5,
    "stable": true,
    "old": "x"
  },
  "gone": 3
}`)
	new := configLines(`{
  "production": {
    "pool_size": 20,
    "stable": true,
    "fresh": "y"
  },
  "new_root": 4
}`)
	changes, ok := configDiff("settings.json", old, new)
	if !ok {
		t.Fatal("valid JSON was not parsed")
	}
	got := configByPath(changes)
	if len(got) != 5 {
		t.Fatalf("got %d changes: %+v", len(got), changes)
	}
	pool := got["production.pool_size"]
	if pool.symbol.What != semdiff.Modified || pool.oldValue != "5" || pool.newValue != "20" || pool.symbol.A0 != 2 || pool.symbol.B0 != 2 {
		t.Fatalf("pool_size = %+v", pool)
	}
	if added := got["production.fresh"]; added.symbol.What != semdiff.Added || added.newValue != `"y"` || added.symbol.B0 != 4 {
		t.Fatalf("fresh = %+v", added)
	}
	if removed := got["production.old"]; removed.symbol.What != semdiff.Removed || removed.oldValue != `"x"` || removed.symbol.A0 != 4 {
		t.Fatalf("old = %+v", removed)
	}
	if _, ok := got["production.stable"]; ok {
		t.Fatal("an unchanged key was listed")
	}
}

func TestConfigDiffJSONArrayIndices(t *testing.T) {
	t.Parallel()
	changes, ok := configDiff("settings.json", configLines(`{"servers":[{"port":8080}]}`), configLines(`{"servers":[{"port":9090},{"port":7070}]}`))
	if !ok {
		t.Fatal("valid JSON array was not parsed")
	}
	got := configByPath(changes)
	if len(got) != 2 || got["servers[0].port"].oldValue != "8080" || got["servers[0].port"].newValue != "9090" || got["servers[1].port"].symbol.What != semdiff.Added {
		t.Fatalf("array changes = %+v", changes)
	}
}

func TestConfigDiffYAMLNestedKeysAndLists(t *testing.T) {
	t.Parallel()
	old := configLines("production:\n  pool_size: 5\n  keep: true\nservers:\n  - name: api\n    port: 8080\n")
	new := configLines("production:\n  pool_size: 20\n  endpoint: https://example.test\nservers:\n  - name: api\n    port: 9090\n")
	changes, ok := configDiff("settings.yaml", old, new)
	if !ok {
		t.Fatal("valid YAML was not parsed")
	}
	got := configByPath(changes)
	if len(got) != 4 {
		t.Fatalf("got %d changes: %+v", len(got), changes)
	}
	for path, values := range map[string][3]any{
		"production.pool_size": {semdiff.Modified, "5", "20"},
		"production.keep":      {semdiff.Removed, "true", ""},
		"production.endpoint":  {semdiff.Added, "", "https://example.test"},
		"servers[0].port":      {semdiff.Modified, "8080", "9090"},
	} {
		change := got[path]
		if change.symbol.What != values[0] || change.oldValue != values[1] || change.newValue != values[2] {
			t.Errorf("%s = %+v, want %v", path, change, values)
		}
	}
}

func TestConfigDiffTOMLSectionsAndDottedKeys(t *testing.T) {
	t.Parallel()
	old := configLines("[production]\npool_size = 5\nkeep = true\nold = \"x\"\n")
	new := configLines("[production]\npool_size = 20\nkeep = true\nfresh = \"y\"\n")
	changes, ok := configDiff("settings.toml", old, new)
	if !ok {
		t.Fatal("valid TOML was not parsed")
	}
	got := configByPath(changes)
	if len(got) != 3 {
		t.Fatalf("got %d changes: %+v", len(got), changes)
	}
	if change := got["production.pool_size"]; change.symbol.What != semdiff.Modified || change.oldValue != "5" || change.newValue != "20" {
		t.Fatalf("pool_size = %+v", change)
	}
	if change := got["production.fresh"]; change.symbol.What != semdiff.Added || change.newValue != `"y"` {
		t.Fatalf("fresh = %+v", change)
	}
}

func TestConfigDiffFallsBackWhenAFileDoesNotParse(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		path string
		text string
	}{
		{"bad.json", `{"production": `},
		{"duplicate.json", `{"value": 1, "value": 2}`},
		{"bad.yaml", "value: |\n  block text\n"},
		{"bad.toml", "[production]\npool_size\n"},
		{"bad.conf", "value=1\n"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()
			if changes, ok := configDiff(tc.path, configLines(tc.text), configLines(tc.text)); ok || len(changes) != 0 {
				t.Fatalf("unsupported input parsed: %v, %v", changes, ok)
			}
		})
	}
}

func TestConfigDiffCapsValues(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", configValueMax+30)
	changes, ok := configDiff("settings.json", configLines(`{"value":"`+long+`"}`), configLines(`{"value":"short"}`))
	if !ok || len(changes) != 1 {
		t.Fatalf("changes = %v, parsed = %v", changes, ok)
	}
	if len([]rune(changes[0].oldValue)) > configValueMax || !strings.Contains(changes[0].oldValue, "…") {
		t.Fatalf("old value was not capped: %q", changes[0].oldValue)
	}
	if !strings.HasSuffix(changes[0].oldValue, `"`) {
		t.Fatalf("quoted value lost its closing quote: %q", changes[0].oldValue)
	}
}

func TestConfigDiffLimitsInputSize(t *testing.T) {
	t.Parallel()
	tooManyLines := make([]string, configLinesMax+1)
	if _, ok := configDiff("settings.json", tooManyLines, tooManyLines); ok {
		t.Fatal("an oversized line list was parsed")
	}
	tooLarge := configLines(`{"value":"` + strings.Repeat("x", configBytesMax) + `"}`)
	if _, ok := configDiff("settings.json", tooLarge, tooLarge); ok {
		t.Fatal("an oversized config was parsed")
	}
}
