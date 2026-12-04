// Package jobs defines the durable job lifecycle independently of Asynq.
package jobs

import (
	"errors"
	"fmt"
)

type State string

const (
	Accepted    State = "accepted"
	Dispatching State = "dispatching"
	Queued      State = "queued"
	Running     State = "running"
	RetryWait   State = "retry_wait"
	Succeeded   State = "succeeded"
	Failed      State = "failed"
	DeadLetter  State = "dead_letter"
	Cancelled   State = "cancelled"
)

var ErrInvalidTransition = errors.New("invalid job state transition")

var transitions = map[State]map[State]bool{
	Accepted:    {Dispatching: true, Cancelled: true},
	Dispatching: {Queued: true, Accepted: true, Failed: true},
	Queued:      {Running: true, Cancelled: true, DeadLetter: true},
	Running:     {Succeeded: true, RetryWait: true, Failed: true, DeadLetter: true},
	RetryWait:   {Queued: true, Running: true, Cancelled: true, DeadLetter: true},
}

func CanTransition(from, to State) bool { return transitions[from][to] }

func Transition(from, to State) error {
	if !CanTransition(from, to) {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, from, to)
	}
	return nil
}
