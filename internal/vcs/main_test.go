package vcs

import (
	"os"
	"testing"

	"github.com/lunguini/penne/internal/testgit"
)

// TestMain keeps the git settings of whoever runs the tests out of them.
func TestMain(m *testing.M) {
	testgit.Isolate()
	os.Exit(m.Run())
}
