// Package testfile recognizes source files used as tests and test data.
package testfile

import (
	"path"
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/lang"
)

var folders = []string{"testdata", "tests", "__tests__", "__snapshots__"}

// IsTestFile reports whether the slash-separated path names a test or test data.
func IsTestFile(p string) bool {
	dir, name := path.Split(p)
	for _, folder := range strings.Split(dir, "/") {
		if slices.Contains(folders, folder) {
			return true
		}
	}
	if strings.Contains("/"+dir, "/src/test/") {
		return true
	}
	for _, pattern := range lang.Now().Tests(path.Ext(name)) {
		if ok, _ := path.Match(pattern, name); ok {
			return true
		}
	}
	return false
}
