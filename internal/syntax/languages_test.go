package syntax

import (
	"strings"
	"testing"
)

type kindExpectation struct {
	line int
	text string
	nth  int
	want Kind
}

func TestLineCommentPrefixes(t *testing.T) {
	for language, want := range map[string]string{
		"bash": "#", "c": "//", "cpp": "//", "go": "//", "java": "//",
		"javascript": "//", "kotlin": "//", "python": "#", "ruby": "#",
		"rust": "//", "sql": "--", "swift": "//", "toml": "#", "tsx": "//",
		"typescript": "//", "yaml": "#",
		// The configuration formats.
		"desktop": "#", "dockerfile": "#", "editorconfig": "#", "git_config": "#", "gitattributes": "#", "gitignore": "#",
		"hcl": "#", "ini": "#", "json": "//", "json5": "//", "make": "#", "nginx": "#", "properties": "#",
	} {
		if got, ok := LineComment(language); !ok || got != want {
			t.Errorf("LineComment(%q) = %q, %v; want %q", language, got, ok, want)
		}
	}
	for _, language := range []string{"css", "html", "markdown", "plain"} {
		if got, ok := LineComment(language); ok {
			t.Errorf("LineComment(%q) = %q, want no line-comment prefix", language, got)
		}
	}
}

func TestCommonLanguageKinds(t *testing.T) {
	tests := []struct {
		name, lang, file string
		cases            []kindExpectation
	}{
		{
			name: "typescript", lang: "typescript", file: "ts",
			cases: []kindExpectation{
				{1, "/** Parse a value. */", 0, KindDocComment},
				{2, "Entry", 0, KindType}, {2, "name", 0, KindProperty}, {2, "string", 0, KindBuiltin},
				{3, "MAX_ITEMS", 0, KindConstant}, {3, "42", 0, KindNumber},
				{4, "parse", 0, KindFunction}, {4, "entry", 0, KindParameter}, {4, "enabled", 0, KindParameter},
				{4, "boolean", 0, KindBuiltin}, {4, "string", 0, KindBuiltin},
				{5, "if", 0, KindControl}, {5, "return", 0, KindControl}, {5, `"no`, 0, KindString}, {5, `\n`, 0, KindEscape},
				{6, "return", 0, KindControl}, {6, "entry", 0, KindVariable}, {6, "name", 0, KindProperty},
				{8, "Parser", 0, KindType}, {9, "run", 0, KindFunction}, {9, "size", 0, KindParameter}, {9, "parse", 0, KindMethod},
				{11, "Color", 0, KindType}, {11, "Red", 0, KindConstant}, {11, "Green", 0, KindConstant},
				{12, "destructure", 0, KindFunction}, {12, "a", 0, KindParameter}, {12, "b", 0, KindParameter},
				{12, "O", 0, KindType}, {12, "c", 0, KindParameter}, {12, "rest", 0, KindParameter}, {12, "e", 0, KindParameter},
			},
		},
		{
			name: "tsx", lang: "tsx", file: "tsx",
			cases: []kindExpectation{
				{1, "/** Render a value. */", 0, KindDocComment},
				{2, "Props", 0, KindType}, {2, "name", 0, KindProperty}, {2, "string", 0, KindBuiltin},
				{3, "View", 0, KindFunction}, {3, "Props", 0, KindType}, {3, "div", 0, KindTag},
				{3, "title", 0, KindAttribute}, {3, `"item"`, 0, KindString}, {3, "name", 1, KindVariable},
			},
		},
		{
			name: "javascript", lang: "javascript", file: "js",
			cases: []kindExpectation{
				{1, "/** Parse a value. */", 0, KindDocComment},
				{2, "LIMIT", 0, KindConstant}, {2, "42", 0, KindNumber},
				{3, "parse", 0, KindFunction}, {3, "item", 0, KindParameter}, {3, "enabled", 0, KindParameter},
				{4, "if", 0, KindControl}, {4, "return", 0, KindControl}, {4, `"none`, 0, KindString}, {4, `\n`, 0, KindEscape},
				{5, "console", 0, KindBuiltin}, {5, "log", 0, KindMethod}, {5, "item", 0, KindVariable}, {5, "name", 0, KindProperty},
				{7, "destructure", 0, KindFunction}, {7, "a", 0, KindParameter}, {7, "b", 0, KindParameter}, {7, "rest", 0, KindParameter},
				{7, "c", 0, KindParameter},
			},
		},
		{
			name: "python", lang: "python", file: "py",
			cases: []kindExpectation{
				{1, `"""Module docs."""`, 0, KindDocComment},
				{2, "MAX_ITEMS", 0, KindConstant}, {2, "42", 0, KindNumber},
				{3, "Parser", 0, KindType}, {4, `"""Parser docs."""`, 0, KindDocComment},
				{5, "parse", 0, KindFunction}, {5, "self", 0, KindParameter}, {5, "item", 0, KindParameter}, {5, "Item", 0, KindType},
				{5, "enabled", 0, KindParameter}, {5, "bool", 0, KindBuiltin}, {5, "str", 0, KindBuiltin},
				{6, `"""Parse docs."""`, 0, KindDocComment}, {7, "if", 0, KindControl}, {8, "return", 0, KindControl},
				{8, "len", 0, KindBuiltin}, {8, "item", 0, KindVariable}, {8, "name", 0, KindProperty},
				{9, "return", 0, KindControl}, {9, "print", 0, KindBuiltin}, {9, `"ok`, 0, KindString}, {9, `\n`, 0, KindEscape},
				{10, "# A regular comment.", 0, KindComment},
				{11, "splat", 0, KindFunction}, {11, "args", 0, KindParameter}, {11, "kwargs", 0, KindParameter},
				{12, "f", 0, KindVariable}, {12, "a", 0, KindParameter}, {12, "b", 0, KindParameter},
				{13, "f", 0, KindMethod}, {13, "key", 0, KindProperty},
			},
		},
		{
			name: "rust", lang: "rust", file: "rs",
			cases: []kindExpectation{
				{1, "//! Module docs.", 0, KindDocComment}, {2, "/// A data item.", 0, KindDocComment},
				{3, "Item", 0, KindType}, {3, "name", 0, KindProperty}, {3, "str", 0, KindBuiltin}, {3, "bool", 0, KindBuiltin},
				{3, "static", 0, KindType},
				{4, "PI", 0, KindConstant}, {4, "f64", 0, KindBuiltin}, {4, "3.14", 0, KindNumber},
				{5, "helper", 0, KindFunction}, {5, "value", 0, KindParameter}, {5, "i32", 0, KindBuiltin},
				{7, "parse", 0, KindFunction}, {7, "self", 0, KindBuiltin}, {7, "item", 0, KindParameter}, {7, "enabled", 0, KindParameter},
				{7, "bool", 0, KindBuiltin}, {7, "f64", 0, KindBuiltin},
				{8, "if", 0, KindControl}, {8, "return", 0, KindControl}, {8, "score", 0, KindProperty}, {8, "PI", 0, KindConstant},
				{9, "println", 0, KindBuiltin}, {9, `"none`, 0, KindString}, {9, `\n`, 0, KindEscape},
				{13, "closures", 0, KindFunction}, {13, "x", 0, KindParameter}, {13, "y", 0, KindParameter},
			},
		},
		{
			name: "java", lang: "java", file: "java",
			cases: []kindExpectation{
				{1, "/** Parser docs. */", 0, KindDocComment}, {2, "Parser", 0, KindType},
				{3, "MAX_ITEMS", 0, KindConstant}, {3, "42", 0, KindNumber}, {4, "name", 0, KindProperty}, {4, "String", 0, KindBuiltin},
				{5, "/** Parse an item. */", 0, KindDocComment}, {6, "parse", 0, KindFunction}, {6, "size", 0, KindParameter}, {6, "item", 0, KindParameter},
				{6, "int", 0, KindBuiltin}, {6, "String", 0, KindBuiltin},
				{7, "if", 0, KindControl}, {7, "return", 0, KindControl}, {7, `"none`, 0, KindString}, {7, `\n`, 0, KindEscape},
				{8, "return", 0, KindControl}, {8, "trim", 0, KindMethod}, {8, "item", 0, KindVariable},
				{11, "Lambda", 0, KindType}, {11, "Function", 0, KindType}, {11, "Integer", 0, KindBuiltin}, {11, "f", 0, KindProperty}, {11, "x", 0, KindParameter},
			},
		},
		{
			name: "c", lang: "c", file: "c",
			cases: []kindExpectation{
				{1, "/** Add values. */", 0, KindDocComment}, {2, "#define", 0, KindPreprocessor}, {2, "LIMIT", 0, KindConstant},
				{3, "Item", 0, KindType}, {3, "int", 0, KindBuiltin}, {3, "count", 0, KindProperty},
				{4, "add", 0, KindFunction}, {4, "left", 0, KindParameter}, {4, "Item", 0, KindType}, {4, "item", 0, KindParameter},
				{5, "if", 0, KindControl}, {5, "return", 0, KindControl}, {5, "printf", 0, KindBuiltin}, {5, `"%d`, 0, KindString}, {5, `\n`, 0, KindEscape},
				{5, "item", 0, KindVariable}, {5, "count", 0, KindProperty},
				{8, "grade", 0, KindFunction}, {8, "void", 0, KindBuiltin}, {8, "'A'", 0, KindString},
			},
		},
		{
			name: "cpp", lang: "cpp", file: "cpp",
			cases: []kindExpectation{
				{1, "/** Parse an item. */", 0, KindDocComment}, {2, "Item", 0, KindType}, {2, "int", 0, KindBuiltin}, {2, "value", 0, KindProperty},
				{5, "parse", 0, KindFunction}, {5, "item", 0, KindParameter}, {5, "bool", 0, KindBuiltin}, {5, "enabled", 0, KindParameter},
				{6, "if", 0, KindControl}, {6, "return", 0, KindControl},
				{7, "return", 0, KindControl}, {7, "run", 0, KindMethod}, {7, `R"(raw\ntext)"`, 0, KindString},
				{10, "grade", 0, KindFunction}, {10, "char", 0, KindBuiltin}, {10, "'A'", 0, KindString},
				{11, "auto", 0, KindBuiltin}, {11, "f", 0, KindVariable}, {11, "x", 0, KindParameter},
			},
		},
		{
			name: "ruby", lang: "ruby", file: "rb",
			cases: []kindExpectation{
				{1, "## Parser docs.", 0, KindDocComment}, {2, "Parser", 0, KindType}, {3, "LIMIT", 0, KindConstant}, {3, "42", 0, KindNumber},
				{4, "initialize", 0, KindFunction}, {4, "name", 0, KindParameter}, {5, "@name", 0, KindProperty}, {5, "name", 1, KindVariable},
				{7, "greet", 0, KindFunction}, {7, "user", 0, KindParameter}, {8, "if", 0, KindControl}, {8, "user", 0, KindVariable},
				{9, "puts", 0, KindBuiltin}, {9, `"hi`, 0, KindString}, {9, `\n`, 0, KindEscape}, {9, "user", 0, KindVariable},
				{11, "return", 0, KindControl}, {11, "nil", 0, KindBuiltin},
			},
		},
		{
			name: "swift", lang: "swift", file: "swift",
			cases: []kindExpectation{
				{1, "/// Parser docs.", 0, KindDocComment}, {2, "Parser", 0, KindType},
				{3, "MAX_ITEMS", 0, KindConstant}, {3, "42", 0, KindNumber},
				{4, "name", 0, KindProperty}, {4, "String", 0, KindBuiltin},
				{5, "parse", 0, KindFunction}, {5, "item", 0, KindParameter}, {5, "Item", 0, KindType}, {5, "enabled", 0, KindParameter}, {5, "Bool", 0, KindBuiltin}, {5, "String", 0, KindBuiltin},
				{6, "if", 0, KindControl}, {7, "print", 0, KindBuiltin}, {7, "item", 0, KindVariable}, {7, "name", 0, KindProperty},
				{8, "return", 0, KindControl}, {8, "uppercased", 0, KindMethod},
				{10, "return", 0, KindControl}, {10, `"none`, 0, KindString}, {10, `\n`, 0, KindEscape},
				{13, "helper", 0, KindFunction}, {13, "value", 0, KindParameter}, {13, "Int", 0, KindBuiltin},
				{14, "Box", 0, KindType}, {14, "init", 0, KindFunction},
			},
		},
		{
			name: "kotlin", lang: "kotlin", file: "kt",
			cases: []kindExpectation{
				{1, "/** Parser docs. */", 0, KindDocComment},
				{2, "Item", 0, KindType}, {2, "name", 0, KindProperty}, {2, "String", 0, KindBuiltin},
				{3, "MAX_ITEMS", 0, KindConstant}, {3, "42", 0, KindNumber},
				{5, "parse", 0, KindFunction}, {5, "item", 0, KindParameter}, {5, "Item", 0, KindType}, {5, "enabled", 0, KindParameter}, {5, "Boolean", 0, KindBuiltin}, {5, "String", 0, KindBuiltin},
				{6, "if", 0, KindControl}, {6, "return", 0, KindControl}, {6, `"none`, 0, KindString}, {6, `\n`, 0, KindEscape},
				{7, "println", 0, KindBuiltin}, {7, "item", 0, KindVariable}, {7, "name", 0, KindProperty},
				{8, "created", 0, KindVariable}, {8, "Item", 0, KindType}, {8, `"new"`, 0, KindString},
				{9, "return", 0, KindControl}, {9, "created", 0, KindVariable}, {9, "name", 0, KindProperty}, {9, "trim", 0, KindMethod},
				{12, "helper", 0, KindFunction}, {12, "value", 0, KindParameter}, {12, "Int", 0, KindBuiltin}, {12, "return", 0, KindControl},
				{13, "f", 0, KindVariable}, {13, "x", 0, KindParameter}, {13, "Int", 0, KindBuiltin},
			},
		},
		{
			name: "bash", lang: "bash", file: "sh",
			cases: []kindExpectation{
				{2, "## Print one item.", 0, KindDocComment}, {3, "MAX_ITEMS", 0, KindVariable}, {3, "42", 0, KindNumber},
				{4, "show_item", 0, KindFunction}, {5, "item", 0, KindVariable},
				{6, "if", 0, KindControl}, {6, "item", 0, KindVariable}, {7, "printf", 0, KindBuiltin}, {7, `"%s`, 0, KindString}, {7, `\n`, 0, KindEscape},
				{8, "return", 0, KindControl}, {8, "0", 0, KindNumber}, {11, "show_item", 0, KindMethod},
				{12, "greet", 0, KindFunction}, {12, "name", 0, KindVariable}, {12, "echo", 0, KindBuiltin}, {12, "hi", 0, KindString},
			},
		},
		{
			name: "json", lang: "json", file: "json",
			cases: []kindExpectation{
				{2, `"name"`, 0, KindProperty}, {2, `"item`, 0, KindString}, {2, `\n`, 0, KindEscape},
				{3, "enabled", 0, KindProperty}, {3, "true", 0, KindBuiltin}, {4, "count", 0, KindProperty}, {4, "42", 0, KindNumber},
			},
		},
		{
			// .jsonc and the rc files Penne name as JSON: the grammar reads comments and trailing commas.
			name: "jsonc", lang: "json", file: "jsonc",
			cases: []kindExpectation{
				{1, "// Compiler options", 0, KindComment}, {3, "/* block */", 0, KindComment},
				{4, `"compilerOptions"`, 0, KindProperty}, {5, `"target"`, 0, KindProperty}, {5, "// trailing", 0, KindComment},
				{6, "true", 0, KindBuiltin}, {7, `"node"`, 0, KindString}, {9, "null", 0, KindBuiltin},
			},
		},
		{
			name: "json5", lang: "json5", file: "json5",
			cases: []kindExpectation{
				{1, "// Compiler options", 0, KindComment}, {3, "unquoted", 0, KindProperty}, {3, "'single'", 0, KindString},
				{4, `"quoted"`, 0, KindProperty}, {4, "1.5e3", 0, KindNumber}, {4, "0xC8", 0, KindNumber},
				{5, "trailing", 0, KindProperty}, {6, "multi", 0, KindProperty}, {6, "'''line", 0, KindString},
			},
		},
		{
			name: "ini", lang: "ini", file: "ini",
			cases: []kindExpectation{
				{1, "; Session settings", 0, KindComment}, {2, "[", 0, KindPunctuation}, {2, "session", 0, KindType},
				{3, "timeout", 0, KindProperty}, {3, "30", 0, KindString},
				{4, "name", 0, KindProperty}, {4, `"quoted name"`, 0, KindString},
				{5, "flag", 0, KindProperty}, {6, "; another comment", 0, KindComment}, {7, "# hash comment", 0, KindComment}, // the last line, which the grammar reads only before a line break
			},
		},
		{
			// A .env file is a properties file; dotenv's export prefix is a keyword before the key.
			name: "dotenv", lang: "properties", file: "env",
			cases: []kindExpectation{
				{1, "# Database", 0, KindComment}, {2, "DATABASE_URL", 0, KindProperty}, {2, "postgres://user", 0, KindString},
				{3, "export", 0, KindKeyword}, {3, "DEBUG", 0, KindProperty}, {3, "true", 0, KindString},
				{4, `"hello world"`, 0, KindString}, {5, "EMPTY", 0, KindProperty}, {6, `"hi`, 0, KindString}, {6, `\n`, 0, KindEscape},
			},
		},
		{
			name: "properties", lang: "properties", file: "properties",
			cases: []kindExpectation{
				{1, "# Database settings", 0, KindComment}, {2, "host", 0, KindProperty}, {2, "localhost", 0, KindString},
				{3, ":", 0, KindOperator}, {3, "5432", 0, KindString}, {4, "Hello", 0, KindString}, {4, "${", 0, KindPunctuation}, {4, "host", 0, KindProperty},
				{5, `\\`, 0, KindEscape},
			},
		},
		{
			name: "editorconfig", lang: "editorconfig", file: "editorconfig",
			cases: []kindExpectation{
				{1, "# EditorConfig is awesome: https://EditorConfig.org", 0, KindComment}, {2, "root", 0, KindProperty}, {2, "true", 0, KindConstant},
				{4, "[", 0, KindPunctuation}, {4, "*", 0, KindEscape}, {5, "charset", 0, KindProperty}, {5, "utf-8", 0, KindEscape},
				{7, "indent_size", 0, KindProperty}, {7, "4", 0, KindNumber}, {8, "true", 0, KindConstant},
				{10, "yml", 0, KindString}, {10, "yaml", 0, KindString}, {13, "Makefile", 0, KindString}, {14, "tab", 0, KindEscape},
			},
		},
		{
			name: "git_config", lang: "git_config", file: "gitconfig",
			cases: []kindExpectation{
				{1, "core", 0, KindType}, {2, "autocrlf", 0, KindProperty}, {2, "input", 0, KindString},
				{4, "# Rebase by default", 0, KindComment}, {5, "pull", 0, KindType}, {5, "rebase", 0, KindString},
				{6, "rebase", 0, KindProperty}, {6, "true", 0, KindBuiltin}, {7, "alias", 0, KindType}, {8, "st", 0, KindProperty}, {8, "status", 0, KindString},
			},
		},
		{
			name: "desktop", lang: "desktop", file: "desktop",
			cases: []kindExpectation{
				{1, "Desktop Entry", 0, KindType}, {2, "Type", 0, KindProperty}, {2, "Application", 0, KindType},
				{3, "Penne", 0, KindString}, {4, " %F", 0, KindEscape}, {5, "false", 0, KindConstant}, {6, "Development", 0, KindEscape},
				{8, "Desktop Action Gallery", 0, KindType},
			},
		},
		{
			name: "dockerfile", lang: "dockerfile", file: "dockerfile",
			cases: []kindExpectation{
				{1, "# syntax=docker/dockerfile:1", 0, KindComment}, {2, "FROM", 0, KindKeyword}, {2, "AS", 0, KindKeyword}, {2, "build", 0, KindVariable},
				{4, "ENV", 0, KindKeyword}, {4, "CGO_ENABLED", 0, KindProperty}, {4, "GOOS", 0, KindProperty}, {5, "--chmod=644", 0, KindAttribute},
				{9, "LABEL", 0, KindKeyword}, {9, "org.opencontainers.image.source", 0, KindProperty}, {9, `"https://example.com/repo"`, 0, KindString},
				{10, "ARG", 0, KindKeyword}, {10, "VERSION", 0, KindProperty}, {11, "--from=build", 0, KindAttribute},
				{14, `"/usr/local/bin/app"`, 0, KindString}, {15, `"--help"`, 0, KindString},
			},
		},
		{
			name: "make", lang: "make", file: "makefile",
			cases: []kindExpectation{
				{1, "VERSION", 0, KindVariable}, {1, "?=", 0, KindOperator}, {3, "CFLAGS", 0, KindVariable},
				{5, ".PHONY", 0, KindBuiltin}, {5, "all", 0, KindFunction}, {5, "clean", 0, KindFunction}, {8, "build/app", 0, KindFunction},
				{9, "@", 0, KindPunctuation}, {10, "CC", 0, KindVariable}, {10, "$(", 0, KindOperator}, {10, "@", 0, KindBuiltin}, {10, "^", 0, KindBuiltin},
				{15, "ifeq", 0, KindControl}, {15, "OS", 0, KindVariable}, {16, "BIN", 0, KindVariable}, {17, "else", 0, KindControl}, {19, "endif", 0, KindControl},
				{21, "include", 0, KindKeyword}, {21, "extra.mk", 0, KindString}, {22, "export", 0, KindKeyword},
			},
		},
		{
			name: "xml", lang: "xml", file: "xml",
			cases: []kindExpectation{
				{1, "xml", 0, KindKeyword}, {1, "version", 0, KindProperty}, {1, "1.0", 0, KindNumber}, {1, "UTF-8", 0, KindEscape},
				{2, "project", 0, KindTag}, {2, "xmlns", 0, KindProperty}, {2, "http://maven.apache.org/POM/4.0.0", 0, KindString},
				{3, "<!-- A comment -->", 0, KindComment}, {4, "modelVersion", 0, KindTag}, {6, "maven.compiler.source", 0, KindTag}, {6, "&amp;", 0, KindEscape},
			},
		},
		{
			// A .plist is XML by another suffix.
			name: "plist", lang: "xml", file: "plist",
			cases: []kindExpectation{
				{2, "DOCTYPE", 0, KindKeyword}, {2, "plist", 0, KindType}, {2, "http://www.apple.com/DTDs/PropertyList-1.0.dtd", 0, KindLink},
				{3, "plist", 0, KindTag}, {5, "key", 0, KindTag}, {6, "string", 0, KindTag},
			},
		},
		{
			name: "hcl", lang: "hcl", file: "tf",
			cases: []kindExpectation{
				{1, "# Main configuration", 0, KindComment}, {2, "terraform", 0, KindKeyword},
				{3, "required_version", 0, KindProperty}, {3, `">= 1.5"`, 0, KindString},
				{6, "variable", 0, KindKeyword}, {6, `"environment"`, 0, KindString}, {7, "type", 0, KindProperty}, {7, "string", 0, KindBuiltin},
				{11, "resource", 0, KindKeyword}, {11, `"aws_instance"`, 0, KindString}, {11, `"web"`, 0, KindString},
				{12, "ami", 0, KindProperty}, {12, "data", 0, KindBuiltin}, {12, "aws_ami", 0, KindProperty},
				{13, `"t3.micro"`, 0, KindString}, {14, "2", 0, KindNumber}, {16, "var", 0, KindBuiltin}, {16, "environment", 0, KindProperty},
				{20, "output", 0, KindKeyword}, {21, "value", 0, KindProperty}, {21, "aws_instance", 0, KindBuiltin}, {21, "public_ip", 0, KindProperty},
			},
		},
		{
			name: "gomod", lang: "gomod", file: "gomod",
			cases: []kindExpectation{
				{1, "module", 0, KindKeyword}, {3, "go", 0, KindKeyword}, {3, "1.26.0", 0, KindString}, {5, "tool", 0, KindKeyword},
				{7, "require", 0, KindKeyword}, {8, "v0.3.1", 0, KindString}, {9, "// indirect", 0, KindComment},
				{12, "replace", 0, KindKeyword}, {12, "=>", 0, KindOperator},
			},
		},
		{
			name: "nginx", lang: "nginx", file: "nginx",
			cases: []kindExpectation{
				{1, "# Default server", 0, KindComment}, {2, "server", 0, KindKeyword},
				{3, "listen", 0, KindKeyword}, {3, "80", 0, KindNumber}, {4, "server_name", 0, KindKeyword}, {4, "example.com", 0, KindVariable},
				{7, "location", 0, KindKeyword}, {7, "/api/ ", 0, KindEscape}, {8, "proxy_pass", 0, KindKeyword}, {8, "http://127.0.0.1:8080", 0, KindVariable},
				{12, "~*", 0, KindOperator}, {13, "7d", 0, KindNumber},
			},
		},
		{
			name: "yaml", lang: "yaml", file: "yaml",
			cases: []kindExpectation{
				{1, "# Configuration docs", 0, KindComment}, {2, "name", 0, KindProperty}, {2, `"item`, 0, KindString}, {2, `\n`, 0, KindEscape},
				{3, "enabled", 0, KindProperty}, {3, "true", 0, KindConstant}, {4, "items", 0, KindProperty}, {5, "defaults", 0, KindProperty},
				{5, "defaults", 1, KindVariable}, {6, "retry", 0, KindProperty}, {6, "3", 0, KindNumber}, {7, "defaults", 0, KindVariable},
			},
		},
		{
			name: "toml", lang: "toml", file: "toml",
			cases: []kindExpectation{
				{1, "# Server docs", 0, KindComment}, {2, "title", 0, KindProperty}, {2, `"item`, 0, KindString}, {2, `\n`, 0, KindEscape},
				{3, `"quoted key"`, 0, KindProperty}, {3, "true", 0, KindBuiltin}, {5, "host", 0, KindProperty}, {5, `"localhost"`, 0, KindString},
				{6, "port", 0, KindProperty}, {6, "42", 0, KindNumber},
			},
		},
		{
			name: "html", lang: "html", file: "html",
			cases: []kindExpectation{
				{1, "<!-- Template docs -->", 0, KindComment}, {2, "a", 0, KindTag}, {2, "href", 0, KindAttribute}, {2, "https://example.com", 0, KindLink}, {2, "Open", 0, KindLink},
				{3, "h1", 0, KindTag}, {3, "title", 0, KindAttribute}, {3, "item", 0, KindString}, {3, "Heading", 0, KindHeading},
				{4, "p", 0, KindTag}, {4, "&amp;", 0, KindEscape},
			},
		},
		{
			name: "css", lang: "css", file: "css",
			cases: []kindExpectation{
				{1, "/** Card styles. */", 0, KindDocComment}, {2, "card", 0, KindProperty}, {3, "--gap", 0, KindVariable},
				{4, "color", 0, KindProperty}, {4, "12abef", 0, KindConstant}, {5, "opacity", 0, KindProperty}, {5, "0.5", 0, KindNumber},
				{6, "content", 0, KindProperty}, {6, `"item`, 0, KindString}, {6, `\n`, 0, KindEscape},
			},
		},
		{
			name: "sql", lang: "sql", file: "sql",
			cases: []kindExpectation{
				{1, "--! SQL docs", 0, KindDocComment}, {2, "CREATE", 0, KindKeyword}, {2, "TABLE", 0, KindKeyword},
				{2, "items", 0, KindType},
				{3, "id", 0, KindProperty}, {3, "INTEGER", 0, KindBuiltin}, {4, "name", 0, KindProperty}, {4, "TEXT", 0, KindBuiltin},
				{6, "SELECT", 0, KindKeyword}, {6, "COUNT", 0, KindMethod}, {6, "id", 0, KindVariable}, {6, "FROM", 0, KindKeyword}, {6, "items", 0, KindType},
				{6, "WHERE", 0, KindKeyword}, {6, "$1", 0, KindParameter},
				{7, "CREATE", 0, KindKeyword}, {7, "TYPE", 0, KindKeyword}, {7, "mood", 0, KindType}, {7, "'sad'", 0, KindString},
			},
		},
		{
			name: "markdown", lang: "markdown", file: "md",
			cases: []kindExpectation{
				{1, "Notes", 0, KindHeading}, {3, "parseItem", 0, KindLink}, {3, "https://example.com", 0, KindLink},
				{4, `\*`, 0, KindEscape}, {6, "true", 0, KindString},
				{8, "A", 0, KindHeading}, {8, "link", 0, KindLink}, {8, "https://example.com", 0, KindLink}, {8, "heading", 0, KindHeading},
				{10, "[x](y)", 0, KindString}, {13, "[x](y)", 0, KindNone}, {16, "[x](y)", 0, KindString},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := "kinds." + tt.file
			lines := fixture(t, path)
			r, ok := HighlightLanguage(path, tt.lang, lines)
			if !ok {
				t.Fatalf("%s did not produce highlights", tt.lang)
			}
			for _, c := range tt.cases {
				line := c.line - 1
				start := tokenIndex(lines[line], c.text, c.nth)
				if start < 0 {
					t.Errorf("line %d: token %q occurrence %d missing from %q", c.line, c.text, c.nth, lines[line])
					continue
				}
				got := kindAt(r, line, start, start+len(c.text))
				if got == KindNone {
					got = kindCovering(r, line, start, start+len(c.text))
				}
				if got != c.want {
					t.Errorf("line %d %q: kind %d, want %d (spans %v)", c.line, c.text, got, c.want, kinds(r, lines, line))
				}
			}
		})
	}
}

func kindCovering(r Result, line, start, end int) Kind {
	for _, s := range r.Lines[line] {
		if s.Start <= start && end <= s.End {
			return s.Kind
		}
	}
	return KindNone
}

// TestDeclarationAndCallKinds pins one meaning for KindFunction and
// KindMethod in every language, as IntelliJ colours them: a function's or
// method's name where it is declared is KindFunction, and any call (a
// plain function's or a method's) is KindMethod.
func TestDeclarationAndCallKinds(t *testing.T) {
	t.Parallel()
	tests := []struct {
		lang, path, src string
		decls, calls    []string
	}{
		{"go", "a.go", "package a\nfunc helper() {}\ntype T struct{}\nfunc (T) run() { helper(); T{}.run() }",
			[]string{"helper", "run"}, []string{"helper(", "run("}},
		{"javascript", "a.js", "function helper() {}\nclass T { run() { helper(); this.run(); } }",
			[]string{"helper", "run"}, []string{"helper(", "run("}},
		{"typescript", "a.ts", "function helper(): void {}\nclass T { run(): void { helper(); this.run(); } }",
			[]string{"helper", "run"}, []string{"helper(", "run("}},
		{"tsx", "a.tsx", "function helper() {}\nclass T { run() { helper(); this.run(); } }",
			[]string{"helper", "run"}, []string{"helper(", "run("}},
		{"python", "a.py", "def helper(): pass\nclass T:\n    def run(self):\n        helper(); self.run()",
			[]string{"helper", "run"}, []string{"helper(", "run("}},
		{"rust", "a.rs", "fn helper() {}\nstruct T;\nimpl T { fn run(&self) { helper(); self.run(); } }",
			[]string{"helper", "run"}, []string{"helper(", "run("}},
		{"java", "A.java", "class T { void run() { helper(); this.run(); } }",
			[]string{"run"}, []string{"helper(", "run("}},
		{"c", "a.c", "void helper(void) {}\nvoid run(struct T *t) { helper(); t->run(); }",
			[]string{"helper", "run"}, []string{"helper(", "run("}},
		{"cpp", "a.cpp", "void helper() {}\nclass T { void run() { helper(); this->run(); } };",
			[]string{"helper", "run"}, []string{"helper(", "run("}},
		{"kotlin", "a.kt", "fun helper() {}\nclass T { fun run() { helper(); this.run() } }",
			[]string{"helper", "run"}, []string{"helper(", "run("}},
		{"swift", "a.swift", "func helper() {}\nclass T { func run() { helper(); self.run() } }",
			[]string{"helper", "run"}, []string{"helper(", "run("}},
		{"ruby", "a.rb", "def helper; end\nclass T\n  def run\n    self.run()\n  end\nend",
			[]string{"helper", "run"}, []string{"run("}},
		{"bash", "a.sh", "helper() { :; }\nhelper",
			[]string{"helper"}, []string{"\nhelper"}},
	}
	for _, tt := range tests {
		t.Run(tt.lang, func(t *testing.T) {
			t.Parallel()
			lines := strings.Split(tt.src, "\n")
			r, ok := HighlightLanguage(tt.path, tt.lang, lines)
			if !ok {
				t.Fatalf("%s did not highlight", tt.lang)
			}
			check := func(at int, name string, want Kind) {
				t.Helper()
				line := strings.Count(tt.src[:at], "\n")
				col := at - (strings.LastIndex(tt.src[:at], "\n") + 1)
				if got := kindAt(r, line, col, col+len(name)); got != want {
					t.Errorf("%s at %d:%d: kind %d, want %d (spans %v)", name, line+1, col, got, want, kinds(r, lines, line))
				}
			}
			for _, d := range tt.decls { // the first occurrence is the declaration
				check(strings.Index(tt.src, d), d, KindFunction)
			}
			for _, c := range tt.calls { // the last is the call
				name := strings.Trim(c, "(\n")
				check(strings.LastIndex(tt.src, c)+strings.Index(c, name), name, KindMethod)
			}
		})
	}
}

func TestBlockCommentDelimiters(t *testing.T) {
	cLike := "/*"
	for _, language := range []string{"c", "cpp", "css", "go", "hcl", "java", "javascript", "json", "json5", "kotlin", "rust", "sql", "swift", "tsx", "typescript"} {
		if open, close, ok := BlockComment(language); !ok || open != cLike || close != "*/" {
			t.Errorf("BlockComment(%q) = %q, %q, %v", language, open, close, ok)
		}
	}
	for _, language := range []string{"html", "markdown", "xml"} {
		if open, close, ok := BlockComment(language); !ok || open != "<!--" || close != "-->" {
			t.Errorf("BlockComment(%q) = %q, %q, %v", language, open, close, ok)
		}
	}
	// What has a line comment only.
	for _, language := range []string{"bash", "python", "ruby", "yaml", "toml", "ini", "make", "properties", "desktop", "dockerfile", "editorconfig", "git_config", "gitattributes", "gitignore", "nginx", "plain"} {
		if open, close, ok := BlockComment(language); ok {
			t.Errorf("BlockComment(%q) = %q, %q, want none", language, open, close)
		}
	}
	if open, close, ok := BlockComment("Go"); !ok || open != "/*" || close != "*/" {
		t.Errorf("BlockComment is not case-blind: %q, %q, %v", open, close, ok)
	}
}

// What a line opens a deeper one in, of the languages whose blocks are not
// all in brackets, and what it does not.
func TestLinesThatOpenABlock(t *testing.T) {
	t.Parallel()
	for language, lines := range map[string]struct{ opens, not []string }{
		"bash":     {[]string{"if x; then", "for i in a; do", "else", "case $x in"}, []string{"fi", "done", "echo then x", "for i in"}},
		"elixir":   {[]string{"def f(x) do", "fn x ->", "else", "with {:ok, a} <- b do"}, []string{"end", "x = 1", "def f(x), do: x"}},
		"elm":      {[]string{"main =", "case x of", "let"}, []string{"x + 1"}},
		"fish":     {[]string{"if test -n a", "function f", "for x in y"}, []string{"end", "if a; echo b; end"}},
		"fsharp":   {[]string{"let f x =", "| Some x ->", "if a then"}, []string{"let x = 1"}},
		"gdscript": {[]string{"func f():", "if x:"}, []string{"x = 1"}},
		"haskell":  {[]string{"main = do", "f x =", "case x of", "  where"}, []string{"f x = x"}},
		"lua":      {[]string{"if x then", "function M.f(a, b)", "local f = function()", "repeat", "return {"}, []string{"end", "f(a)", "function f() return 1 end"}},
		"make":     {[]string{"all: build", "build:", "%.o: %.c"}, []string{"X := 1", "X = a:b", "\techo a: b", "# a: b", "X ::= 1"}},
		"nim":      {[]string{"proc f() =", "if x:", "type"}, []string{"x = 1"}},
		"nix":      {[]string{"let", "x =", "{"}, []string{"x = 1;"}},
		"ocaml":    {[]string{"let f x =", "| Some x ->", "module M = struct"}, []string{"x"}},
		"php":      {[]string{"function f() {", "case 1:", "["}, []string{"$x = 1;"}},
		"ruby": {
			[]string{"def f", "def f(a = 1)", "class A < B", "x = if a", "xs.each do |x|", "loop do", "rescue E => e", "private def f"},
			[]string{"end", "x = 1", "def f = 1", "def f; end", "puts x if y", "do_it"},
		},
		"scala":    {[]string{"def f =", "case a =>", "x match", "class A {"}, []string{"val x = 1"}},
		"starlark": {[]string{"def f():"}, []string{"x = 1"}},
		"zig":      {[]string{"fn f() void {", "foo("}, []string{"x;"}},
	} {
		in := IndentFor(language)
		for _, l := range lines.opens {
			if !in.Opens(l) {
				t.Errorf("%s: %q opens no block", language, l)
			}
		}
		for _, l := range lines.not {
			if in.Opens(l) {
				t.Errorf("%s: %q opens a block", language, l)
			}
		}
	}
}
