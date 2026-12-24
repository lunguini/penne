package app

import (
	"os"
	"testing"

	"github.com/lunguini/flatte/window/windowtest"

	"github.com/lunguini/penne/internal/testgit"
)

// TestMain fails the run when a test showed itself on the desktop of the
// person running it: a window on screen, the app activated, a menu bar,
// or a change to their clipboard. Their git settings stay out of it.
func TestMain(m *testing.M) {
	testgit.Isolate()
	os.Exit(windowtest.Main(m))
}
