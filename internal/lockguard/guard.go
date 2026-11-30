// Package lockguard guards blocking boundaries in the synchronous writer call
// chain. Stack inspection avoids a process-global flag: independent commands in
// parallel tests may hold locks for unrelated repositories. It is also enabled
// in production and subprocess journeys, before even an injected runner runs.
package lockguard

import (
	"fmt"
	"runtime"
)

// Holding marks the dynamic extent of a journal write callback.
//
//go:noinline
func Holding(fn func() error) error { return fn() }

func Check(operation string) error {
	pcs := make([]uintptr, 256)
	n := runtime.Callers(2, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for {
		frame, more := frames.Next()
		if frame.Function == "github.com/mbell-nzl/fid/internal/lockguard.Holding" {
			return fmt.Errorf("%s under journal write lock", operation)
		}
		if !more {
			return nil
		}
	}
}

// Git guards the network-capable verbs used by fid's backup and restore adapter.
func Git(args []string) error {
	for _, arg := range args {
		switch arg {
		case "fetch", "push", "clone", "ls-remote":
			return Check("git network operation")
		}
	}
	return nil
}
