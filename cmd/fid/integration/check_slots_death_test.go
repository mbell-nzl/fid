//go:build integration && linux

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckSlotsCancellationAndKilledHolder(t *testing.T) {
	t.Parallel()
	j := newSlotJourney(t, "")
	// The descendant closes inherited descriptors, so descriptor inheritance
	// alone cannot hide a still-running process group after the parent dies.
	p22Write(t, j.state, "check.sh", fmt.Sprintf(`#!/bin/sh
exec 5>&-
state='%s'
name=$(basename "$PWD")
if [ "$name" = '%s' ]; then
  echo $$ > "$state/leader.pid"
  sh -c 'echo $$ > "$1"; while :; do sleep 0.01; done' sh "$state/descendant.pid" &
  child=$!
  trap 'kill "$child"; wait "$child" 2>/dev/null' EXIT
else
  for file in "$state/leader.pid" "$state/descendant.pid"; do
    pid=$(cat "$file")
    if [ -r "/proc/$pid/stat" ]; then
      awk '{print $3}' "/proc/$pid/stat" >> "$state/observed"
    fi
  done
fi
date -u +%%Y-%%m-%%dT%%H:%%M:%%S.%%NZ > "$state/$name.start.tmp"
mv "$state/$name.start.tmp" "$state/$name.start"
while [ ! -e "$state/$name.release" ]; do sleep 0.01; done
date -u +%%Y-%%m-%%dT%%H:%%M:%%S.%%NZ > "$state/$name.end"
`, j.state, filepath.Base(j.roots[0])))
	first := j.start(0, "first")
	j.stamp(0, "start")
	waitFile(t, filepath.Join(j.state, "descendant.pid"))
	second := j.start(1, "cancelled")
	j.waiting()
	before := p21JournalEventCount(t, j.roots[0])
	if err := second.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := second.cmd.Wait(); err == nil {
		t.Fatal("interrupted wait succeeded")
	}
	if after := p21JournalEventCount(t, j.roots[0]); after != before {
		t.Fatalf("cancel wrote events: %d -> %d", before, after)
	}
	second = j.start(1, "after-kill")
	j.waiting()
	if err := first.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = first.cmd.Wait()
	j.stamp(1, "start")
	observed, err := os.ReadFile(filepath.Join(j.state, "observed"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, state := range strings.Fields(string(observed)) {
		if state != "Z" && state != "X" {
			t.Fatalf("previous check group still executing when waiter started: %s", observed)
		}
	}
	if _, err := os.Stat(filepath.Join(j.state, filepath.Base(j.roots[0])+".end")); !os.IsNotExist(err) {
		t.Fatalf("killed check reached its end marker: %v", err)
	}
	j.release(0)
	j.release(1)
	j.wait(second)
	status := j.call(j.roots[0], "status")
	if waits, ok := p21Path(t, status, "result", "waiting_checks").([]any); ok && len(waits) > 0 {
		t.Fatalf("stale waits: %v", waits)
	}
}
