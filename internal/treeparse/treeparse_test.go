package treeparse

import (
	"context"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/grammars"
)

func TestParseGivesATree(t *testing.T) {
	t.Parallel()
	entry := grammars.DetectLanguageByName("go")
	for _, strict := range []bool{false, true} {
		tree, err := Parse(entry, []byte("package p\n\nfunc f() {}\n"), Limits{Strict: strict})
		if err != nil || tree == nil || tree.RootNode() == nil {
			t.Fatalf("strict=%v: tree %v err %v", strict, tree, err)
		}
		tree.Release()
	}
}

func TestParseStopsAtItsLimits(t *testing.T) {
	t.Parallel()
	entry := grammars.DetectLanguageByName("go")
	source := []byte("package p\n\n" + strings.Repeat("func f() { x := []int{1, 2, 3}; _ = x }\n", 2000))
	tree, err := Parse(entry, source, Limits{Nodes: 100})
	if err == nil && tree != nil {
		defer tree.Release()
		if !tree.ParseStoppedEarly() {
			t.Fatal("a 100-node limit did not stop a long parse")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tree, err = Parse(entry, source, Limits{Ctx: ctx})
	if err == nil && tree != nil {
		defer tree.Release()
		if !tree.ParseStoppedEarly() {
			t.Fatal("a cancelled parse ran to the end")
		}
	}
}
