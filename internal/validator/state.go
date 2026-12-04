package validator

import "fmt"

// State describes the lifecycle state of a commit stack's validation.
//
//sumtype:decl
type State interface {
	sealedState()
	// Cached reports whether the state represents a completed validation result
	// that can be reused without re-running the validation command.
	Cached() bool
	// MarshalText encodes the state as its canonical wire/storage string.
	MarshalText() ([]byte, error)
	// Resettable reports whether a commit stack in this state can be queued for retry.
	Resettable() bool
	// String returns the canonical wire/storage name of the state.
	String() string
}

// ParseState parses a stored or serialized validation state name into its sealed State.
func ParseState(raw string) (State, error) {
	switch raw {
	case "pending":
		return StatePending{}, nil
	case "running":
		return StateRunning{}, nil
	case "passed":
		return StatePassed{}, nil
	case "skipped":
		return StateSkipped{}, nil
	case "failed":
		return StateFailed{}, nil
	case "error":
		return StateError{}, nil
	case "retry":
		return StateRetry{}, nil
	default:
		return nil, fmt.Errorf("unknown validation state %q", raw)
	}
}

// StatePending indicates validation has not yet run for the commit stack.
type StatePending struct{}

func (StatePending) Cached() bool                 { return false }
func (StatePending) MarshalText() ([]byte, error) { return []byte("pending"), nil }
func (StatePending) Resettable() bool             { return false }
func (StatePending) String() string               { return "pending" }
func (StatePending) sealedState()                 {}

// StateRunning indicates validation is currently executing for the commit stack.
type StateRunning struct{}

func (StateRunning) Cached() bool                 { return false }
func (StateRunning) MarshalText() ([]byte, error) { return []byte("running"), nil }
func (StateRunning) Resettable() bool             { return false }
func (StateRunning) String() string               { return "running" }
func (StateRunning) sealedState()                 {}

// StatePassed indicates validation succeeded for the commit stack.
type StatePassed struct{}

func (StatePassed) Cached() bool                 { return true }
func (StatePassed) MarshalText() ([]byte, error) { return []byte("passed"), nil }
func (StatePassed) Resettable() bool             { return true }
func (StatePassed) String() string               { return "passed" }
func (StatePassed) sealedState()                 {}

// StateSkipped indicates the user chose to skip checks for the commit stack.
type StateSkipped struct{}

func (StateSkipped) Cached() bool                 { return true }
func (StateSkipped) MarshalText() ([]byte, error) { return []byte("skipped"), nil }
func (StateSkipped) Resettable() bool             { return true }
func (StateSkipped) String() string               { return "skipped" }
func (StateSkipped) sealedState()                 {}

// StateFailed indicates the validation command exited with a failure.
type StateFailed struct{}

func (StateFailed) Cached() bool                 { return true }
func (StateFailed) MarshalText() ([]byte, error) { return []byte("failed"), nil }
func (StateFailed) Resettable() bool             { return true }
func (StateFailed) String() string               { return "failed" }
func (StateFailed) sealedState()                 {}

// StateError indicates validation could not complete due to an infrastructure or config error.
type StateError struct{}

func (StateError) Cached() bool                 { return false }
func (StateError) MarshalText() ([]byte, error) { return []byte("error"), nil }
func (StateError) Resettable() bool             { return true }
func (StateError) String() string               { return "error" }
func (StateError) sealedState()                 {}

// StateRetry indicates a previously completed stack was queued for re-validation.
type StateRetry struct{}

func (StateRetry) Cached() bool                 { return false }
func (StateRetry) MarshalText() ([]byte, error) { return []byte("retry"), nil }
func (StateRetry) Resettable() bool             { return false }
func (StateRetry) String() string               { return "retry" }
func (StateRetry) sealedState()                 {}
