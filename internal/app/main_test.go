package app

import (
	"os"
	"testing"

	"github.com/lunguini/flatte/window/windowtest"
)

// TestMain fails the run when a test showed itself on the desktop of the
// person running it: a window on screen, the app activated, a menu bar,
// or a change to their clipboard.
func TestMain(m *testing.M) { os.Exit(windowtest.Main(m)) }
