// Command penne is a review-first IDE.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/app"
)

func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "penne:", err)
		os.Exit(1)
	}
	if err := flatte.Run(context.Background(), app.App(app.New(abs)), flatte.WithoutDefaultQuit()); err != nil {
		fmt.Fprintln(os.Stderr, "penne:", err)
		os.Exit(1)
	}
}
