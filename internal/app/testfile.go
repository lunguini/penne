package app

import (
	"path"
	"slices"
	"strings"
)

// testNames are how languages name their test files, by extension: patterns
// (path.Match) of the file's name.
var testNames = map[string][]string{
	".go":    {"*_test.go"},
	".py":    {"test_*.py", "*_test.py", "conftest.py"},
	".js":    {"*.test.js", "*.spec.js"},
	".jsx":   {"*.test.jsx", "*.spec.jsx"},
	".mjs":   {"*.test.mjs", "*.spec.mjs"},
	".cjs":   {"*.test.cjs", "*.spec.cjs"},
	".ts":    {"*.test.ts", "*.spec.ts"},
	".tsx":   {"*.test.tsx", "*.spec.tsx"},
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

// testFolders hold tests and what they read, whatever the files are called.
var testFolders = []string{"testdata", "tests", "__tests__", "__snapshots__"}

// isTestFile reports whether the file at p (slash-separated) is a test, or
// a test's data.
func isTestFile(p string) bool {
	dir, name := path.Split(p)
	folders := strings.Split(dir, "/")
	if slices.ContainsFunc(folders, func(f string) bool { return slices.Contains(testFolders, f) }) || strings.Contains("/"+dir, "/src/test/") {
		return true
	}
	return slices.ContainsFunc(testNames[path.Ext(name)], func(pattern string) bool {
		ok, _ := path.Match(pattern, name)
		return ok
	})
}
