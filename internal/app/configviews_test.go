package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lunguini/flatte/flatui/layout"
)

func TestConfigDiffOverviewShowsValuesAndJumps(t *testing.T) {
	t.Parallel()
	cases := []struct {
		path, before, after, want string
	}{
		{
			"settings.json",
			"{\n  \"production\": {\n    \"pool_size\": 5,\n    \"old\": true\n  }\n}\n",
			"{\n  \"production\": {\n    \"pool_size\": 20,\n    \"new\": true\n  }\n}\n",
			"property production.pool_size 5 → 20",
		},
		{
			"settings.yaml",
			"production:\n  pool_size: 5\n  old: true\n",
			"production:\n  pool_size: 20\n  new: true\n",
			"property production.pool_size 5 → 20",
		},
		{
			"settings.toml",
			"[production]\npool_size = 5\nold = true\n",
			"[production]\npool_size = 20\nnew = true\n",
			"property production.pool_size 5 → 20",
		},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()
			root := gitWorkspace(t, map[string]string{tc.path: tc.before}, map[string]string{tc.path: tc.after})
			d := openWorkspace(t, root, 200)
			dv := openForDiff(t, d, tc.path)
			if !dv.configOK || len(dv.configChanges) != 3 {
				t.Fatalf("config diff = %v, parsed %v", dv.configChanges, dv.configOK)
			}
			if frame := frameText(d.Frame()); !strings.Contains(frame, tc.want) {
				t.Fatalf("diff overview lacks %q:\n%s", tc.want, frame)
			}
			dv.pos = 2
			x, y := textAt(t, d, "production.pool_size 5 → 20")
			d.Send(click(x, y))
			if dv.pos >= 2 {
				t.Fatalf("clicking the key path did not jump: row %v", dv.pos)
			}
		})
	}
}

func TestChangedFilesListsConfigValuesAndCapsRows(t *testing.T) {
	t.Parallel()
	var before, after strings.Builder
	before.WriteString("{\n  \"production\": {\n")
	after.WriteString("{\n  \"production\": {\n")
	for i := range 8 {
		comma := ","
		if i == 7 {
			comma = ""
		}
		fmt.Fprintf(&before, "    \"pool_%d\": %d%s\n", i, i, comma)
		fmt.Fprintf(&after, "    \"pool_%d\": %d%s\n", i, i+10, comma)
	}
	before.WriteString("  }\n}\n")
	after.WriteString("  }\n}\n")
	root := gitWorkspace(t,
		map[string]string{"settings.json": before.String()},
		map[string]string{"settings.json": after.String()})
	d := openWorkspace(t, root, 180)
	d.Send(changedFilesKey)
	d.Settle()
	cl := d.State().shownChanges()
	if cl == nil || len(cl.symbols["settings.json"]) != 8 || len(cl.configSymbols["settings.json"]) != 8 {
		t.Fatalf("config rows were not loaded: %+v", cl)
	}
	frame := frameText(d.Frame())
	for _, want := range []string{"property production.pool_0 0 → 10", "All 8 properties…"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("Changed Files lacks %q:\n%s", want, frame)
		}
	}
	if strings.Contains(frame, "production.pool_7") {
		t.Fatalf("the capped list showed a later property:\n%s", frame)
	}
	if got, want := cl.lineOf(len(cl.rows)), 7; got != want {
		t.Fatalf("visible change rows = %d, want %d", got, want)
	}
	x, y := textAt(t, d, "All 8 properties…")
	d.Send(click(x, y))
	d.Settle()
	if d.State().shownDiff() == nil || !d.State().shownDiff().symbols.open || len(d.State().shownDiff().symbols.items) != 8 {
		t.Fatal("the More row did not open all config paths")
	}
}

func TestChangedFileConfigPathClickJumpsToItsLine(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t,
		map[string]string{"settings.json": "{\n  \"production\": {\n    \"pool_size\": 5\n  }\n}\n"},
		map[string]string{"settings.json": "{\n  \"production\": {\n    \"pool_size\": 20\n  }\n}\n"})
	d := openWorkspace(t, root, 180)
	d.Send(changedFilesKey)
	d.Settle()
	x, y := textAt(t, d, "production.pool_size 5 → 20")
	d.Send(click(x, y))
	d.Settle()
	s := d.State()
	dv := s.shownDiff()
	if dv == nil || !dv.configOK || dv.jump != nil {
		t.Fatalf("config path click did not open and compare the diff: %+v", dv)
	}
	line := dv.configChanges[0].symbol.B0
	row := diffRowAt(s.diffRows(dv), line, true)
	if row < 0 || float64(row) < dv.pos || float64(row) >= dv.pos+float64(s.editorRows) {
		t.Fatalf("clicked key line %d is not visible at row %d, scroll %v", line, row, dv.pos)
	}
}

func TestConfigDiffOverviewCapsRowsAndOpensPicker(t *testing.T) {
	t.Parallel()
	var before, after strings.Builder
	before.WriteString("{\n")
	after.WriteString("{\n")
	for i := range 8 {
		comma := ","
		if i == 7 {
			comma = ""
		}
		fmt.Fprintf(&before, "  \"value_%d\": %d%s\n", i, i, comma)
		fmt.Fprintf(&after, "  \"value_%d\": %d%s\n", i, i+1, comma)
	}
	before.WriteString("}\n")
	after.WriteString("}\n")
	root := gitWorkspace(t,
		map[string]string{"settings.json": before.String()},
		map[string]string{"settings.json": after.String()})
	d := openWorkspace(t, root, 200)
	dv := openForDiff(t, d, "settings.json")
	n, ok := d.State().diffOverview(dv, false, lightPalette()).(layout.Col)
	if !ok || len(n.Children) != overviewMax {
		t.Fatalf("overview has %d rows, want %d", len(n.Children), overviewMax)
	}
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "All 8 properties…") {
		t.Fatalf("overview has no More row:\n%s", frame)
	}
	x, y := textAt(t, d, "All 8 properties…")
	d.Send(click(x, y))
	if !dv.symbols.open || len(dv.symbols.items) != 8 {
		t.Fatal("More did not open all changed properties")
	}
	if !strings.Contains(frameText(d.Frame()), "Filter key paths") {
		t.Fatal("the property picker does not identify its paths")
	}
}

func TestConfigDiffFallbackShowsPlainText(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t,
		map[string]string{"broken.yaml": "value: |\n  old\n"},
		map[string]string{"broken.yaml": "value: |\n  new\n"})
	d := openWorkspace(t, root, 160)
	dv := openForDiff(t, d, "broken.yaml")
	if dv.configOK || len(dv.configChanges) != 0 {
		t.Fatalf("unsupported YAML was accepted: %+v", dv.configChanges)
	}
	if !strings.Contains(frameText(d.Frame()), "new") || strings.Contains(frameText(d.Frame()), "property value") {
		t.Fatalf("bad config did not stay a plain line diff:\n%s", frameText(d.Frame()))
	}
	if nodeByID(d.Frame().Root, d.State().id(idDiffText)) != nil {
		t.Fatal("plain fallback exposed a config semantic toggle")
	}
}
