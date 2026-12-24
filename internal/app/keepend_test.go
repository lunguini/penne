package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A file name the tree cuts off keeps its extension; a folder's, and a name
// without one, end in "…".
func TestTreeKeepsTheExtensionOfACutOffName(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{
		"a_very_long_controller_integration_test.go":    "x\n",
		"b_very_long_name_without_any_extension_at_all": "x\n",
	})
	if err := os.Mkdir(filepath.Join(root, "c_very_long_folder_named_for_a.domain"), 0o755); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root)
	d.State().sizes.treeW = 24
	out := frameText(d.Frame())
	if !strings.Contains(out, "…_test.go") {
		t.Errorf("no extension kept:\n%s", out)
	}
	if strings.Contains(out, "….domain") {
		t.Errorf("a folder cut as a file:\n%s", out)
	}
}
