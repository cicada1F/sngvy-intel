package jobs

import (
	"errors"
	"testing"
)

func TestAllowedLifecycle(t *testing.T) {
	path := []State{Accepted, Dispatching, Queued, Running, RetryWait, Queued, Running, Succeeded}
	for i := 1; i < len(path); i++ {
		if err := Transition(path[i-1], path[i]); err != nil {
			t.Fatalf("transition %s -> %s: %v", path[i-1], path[i], err)
		}
	}
}

func TestTerminalStatesCannotReopen(t *testing.T) {
	for _, terminal := range []State{Succeeded, Failed, DeadLetter, Cancelled} {
		if err := Transition(terminal, Running); !errors.Is(err, ErrInvalidTransition) {
			t.Fatalf("expected invalid transition from %s, got %v", terminal, err)
		}
	}
}
