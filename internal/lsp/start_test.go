package lsp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/buffer"
)

// Every server that is installed starts as its language's folder says and
// answers for a file of it: it finds the mistake, or says it formats, hovers
// or completes. Those that are not installed are named as skipped. Run by
// hand (PENNE_SERVERS_TRY=1): what a computer has may be a stand-in, as
// rustup's rust-analyzer without its component.
func TestInstalledServersStart(t *testing.T) {
	if os.Getenv("PENNE_SERVERS_TRY") == "" {
		t.Skip("PENNE_SERVERS_TRY is not set")
	}
	for _, c := range []struct {
		lang, file, text string
		problem          bool // it says something is wrong with the text
	}{
		{"c", "a.c", "int main() { return x; }\n", true},
		{"cpp", "a.cpp", "int main() { return x; }\n", true},
		{"css", "a.css", "a { colr: red }\n", true},
		{"scss", "a.scss", "$a: 1;\na { b { colr: $a } }\n", true},
		{"less", "a.less", "@a: 1;\na { b { colr: @a } }\n", true},
		{"dockerfile", "Dockerfile", "FRM a\n", true},
		{"go", "a.go", "package a\n\nfunc f() { x }\n", true},
		{"html", "a.html", "<div>\n<p>a</p>\n</div>\n", false},
		{"json", "a.json", "{\"a\": 1,, }\n", true},
		{"rust", "src/main.rs", "fn main() { let x: u8 = \"a\"; }\n", false},
		{"swift", "a.swift", "let a = 1\n", false},
		{"typescript", "a.ts", "const n: number = \"text\";\n", true},
		{"yaml", "a.yaml", "a: [1, 2\nb: : c\n", true},
		{"astro", "a.astro", "---\nconst a = 1\n---\n<p>{a}</p>\n", false},
		{"c_sharp", "a.cs", "class A {}\n", false},
		{"dart", "a.dart", "void main() { x; }\n", true},
		{"elixir", "a.ex", "defmodule A do\nend\n", false},
		{"graphql", "a.graphql", "type A { a: Int }\n", false},
		{"haskell", "a.hs", "main = x\n", true},
		{"php", "a.php", "<?php\n$a = ;\n", true},
		{"proto", "a.proto", "syntax = \"proto3\";\nmessage A { B b = 1; }\n", true},
		{"ruby", "a.rb", "class A\n", true},
		{"scala", "a.scala", "object A\n", false},
		{"svelte", "a.svelte", "<p>{a}</p>\n", false},
		{"terraform", "a.tf", "resource {}\n", true},
	} {
		t.Run(c.lang, func(t *testing.T) {
			t.Parallel()
			server, path, ok := FindServer(c.lang)
			if !ok {
				server, _ = ConfigFor(c.lang)
				t.Skipf("%s is not installed: unproven", server.Command)
			}
			server.Command = path
			root := t.TempDir()
			at := filepath.Join(root, filepath.FromSlash(c.file))
			if err := os.MkdirAll(filepath.Dir(at), 0o750); err != nil {
				t.Fatal(err)
			}
			for name, text := range map[string]string{
				at:                                  c.text,
				filepath.Join(root, "Cargo.toml"):   "[package]\nname = \"a\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
				filepath.Join(root, "go.mod"):       "module a\n\ngo 1.22\n",
				filepath.Join(root, "package.json"): "{}\n",
			} {
				if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			s := NewService(server, root, StartProcess)
			events := make(chan Event, 256)
			go s.Run(ctx, func(e Event) {
				select {
				case events <- e:
				default:
				}
			})
			defer func() { cancel(); <-s.Done() }()
			u := string(uri.File(at))
			s.Sync(u, c.lang, buffer.FromString(c.text), 1)
			ready, found := false, !c.problem
			for !ready || !found {
				select {
				case <-ctx.Done():
					t.Fatalf("%s: ready %v, a problem found %v", server.Command, ready, found)
				case e := <-events:
					switch e.Kind {
					case EventReady:
						ready = true
						t.Logf("%s offers %+v", server.Command, e.Offers)
					case EventDiagnostics:
						if strings.EqualFold(e.Diagnostics.URI, u) {
							for _, d := range e.Diagnostics.Items {
								found = true
								t.Logf("%s: %s", d.Source, d.Message)
							}
						}
					case EventRestarting, EventFailed, EventUnavailable:
						t.Fatalf("%s: %v", server.Command, e.Err)
					}
				}
			}
			if _, err := s.Hover(ctx, PositionQuery{URI: u, Version: 1}); err != nil {
				t.Logf("hover: %v", err)
			}
			edits, err := s.Formatting(ctx, DocumentQuery{URI: u, Version: 1, TabSize: 4})
			t.Logf("formatting: %d edits, %v", len(edits), err)
		})
	}
}
