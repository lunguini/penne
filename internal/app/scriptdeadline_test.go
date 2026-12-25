package app

import (
	"context"
	"errors"
	"testing"

	"github.com/lunguini/penne/internal/modules"
)

// A search for a v-model's listeners that was given up is the deadline's
// error, not a v-model's.
func TestAGivenUpEventSearchIsTheDeadlines(t *testing.T) {
	t.Parallel()
	a := &scriptAsk{r: &modules.Resolver{Stop: func() bool { return true }}}
	if _, err := a.usagesOf(modules.Place{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("given up: %v", err)
	}
	a.r.Stop = nil
	if _, err := a.usagesOf(modules.Place{}); !errors.Is(err, errModelEvent) {
		t.Fatalf("at no event: %v", err)
	}
}
