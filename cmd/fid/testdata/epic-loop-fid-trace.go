// This file is copied into the standalone rehearsal build before acceptance.
// Trace the real executable's calls without a mutable wrapper whose bytes
// cannot be compared with the installation record.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

func init() {
	if os.Getenv("STUB_FID_TRACE") == "" {
		return
	}
	if err := traceRehearsalFID(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func traceRehearsalFID() error {
	state := os.Getenv("STUB_STATE")
	args := os.Args[1:]
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	kind := "fid"
	if slices.Contains(args, "accept-build") {
		kind = "forbidden"
	}
	row, err := json.Marshal(map[string]any{"kind": kind, "args": args, "cwd": cwd})
	if err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(state, "calls.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(append(row, '\n'))
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if kind == "forbidden" {
		return fmt.Errorf("loop tried to accept a build")
	}
	if os.Getenv("STUB_STOP_EPIC_OBSERVE") != "" && len(args) >= 3 && slices.Equal(args[:3], []string{"--json", "merge", "epic-observe"}) {
		return fmt.Errorf("fixture stopped before epic merge observation")
	}
	if os.Getenv("STUB_INTERRUPT_BUILDER") != "" && len(args) >= 2 && slices.Equal(args[:2], []string{"--json", "park"}) {
		return waitForRehearsalPark(state)
	}
	return nil
}

func waitForRehearsalPark(state string) error {
	// Model slow interruption cleanup before touching the real ledger.
	if err := os.WriteFile(filepath.Join(state, "park-started"), nil, 0o600); err != nil {
		return err
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(state, "park-release")); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("test did not release park")
}
