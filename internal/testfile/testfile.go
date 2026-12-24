// Package testfile recognizes source files used as tests and test data.
package testfile

import (
	"path"
	"slices"
	"strings"
)

var names = map[string][]string{
	".go":    {"*_test.go"},
	".py":    {"test_*.py", "*_test.py", "conftest.py"},
	".js":    {"*.test.js", "*.spec.js", "vitest.setup.js", "vitestSetup.js", "setupTests.js", "jest.setup.js"},
	".jsx":   {"*.test.jsx", "*.spec.jsx"},
	".mjs":   {"*.test.mjs", "*.spec.mjs", "vitest.setup.mjs"},
	".cjs":   {"*.test.cjs", "*.spec.cjs", "jest.setup.cjs"},
	".ts":    {"*.test.ts", "*.spec.ts", "vitest.setup.ts", "vitestSetup.ts", "setupTests.ts", "jest.setup.ts"},
	".tsx":   {"*.test.tsx", "*.spec.tsx", "setupTests.tsx"},
	".vue":   {"*.test.vue", "*.spec.vue"},
	".rs":    {"*_test.rs", "tests.rs"},
	".java":  {"*Test.java", "*Tests.java", "*IT.java"},
	".kt":    {"*Test.kt", "*Tests.kt"},
	".cs":    {"*Test.cs", "*Tests.cs"},
	".swift": {"*Test.swift", "*Tests.swift"},
	".php":   {"*Test.php"},
	".rb":    {"*_test.rb", "*_spec.rb", "test_*.rb"},
	".c":     {"*_test.c", "test_*.c"},
	".cc":    {"*_test.cc", "*_unittest.cc"},
	".cpp":   {"*_test.cpp", "*_unittest.cpp"},
}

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
	for _, pattern := range names[path.Ext(name)] {
		if ok, _ := path.Match(pattern, name); ok {
			return true
		}
	}
	return false
}
