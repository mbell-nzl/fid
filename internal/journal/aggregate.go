package journal

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

type aggregateSequenceTracker struct {
	sequences  map[string]int
	projection *sql.DB
	// eventIDs and dated, when set, refuse a repeated Event ID and a dated
	// ID that isn't its date's next sequence, as export does.
	eventIDs map[string]struct{}
	dated    *DatedEventIDs
}

func newAggregateSequenceTracker() *aggregateSequenceTracker {
	return &aggregateSequenceTracker{sequences: make(map[string]int)}
}

func newReplayTracker() *aggregateSequenceTracker {
	return &aggregateSequenceTracker{sequences: make(map[string]int), eventIDs: make(map[string]struct{}), dated: NewDatedEventIDs()}
}

func (tracker *aggregateSequenceTracker) add(event Event) error {
	if err := tracker.check(event); err != nil {
		return err
	}
	if tracker.eventIDs != nil {
		if err := tracker.dated.Admit(event.EventID); err != nil {
			return err
		}
		tracker.eventIDs[event.EventID] = struct{}{}
	}
	if event.IsV2() {
		tracker.sequences[event.Aggregate.Type+"/"+event.Aggregate.ID] = event.Aggregate.Sequence
	}
	return nil
}

// check does not admit the Event; it may cache already applied state.
// Verification records an Event only after its projection transaction
// succeeds in the disposable validation database.
func (tracker *aggregateSequenceTracker) check(event Event) error {
	if err := tracker.seed(event); err != nil {
		return err
	}
	if tracker.eventIDs != nil {
		if _, repeated := tracker.eventIDs[event.EventID]; repeated {
			return fmt.Errorf("journal repeats Event ID %q", event.EventID)
		}
		if _, _, err := tracker.dated.check(event.EventID); err != nil {
			return err
		}
	}
	if event.IsV2() {
		key := event.Aggregate.Type + "/" + event.Aggregate.ID
		if want := tracker.sequences[key] + 1; event.Aggregate.Sequence != want {
			return fmt.Errorf("aggregate %s sequence %d, want %d", key, event.Aggregate.Sequence, want)
		}
	}
	return nil
}

func validateNextAggregateSequence(conn *sql.DB, journalDir string, event Event) error {
	sequence, err := nextAggregateSequence(conn, journalDir, event.Aggregate)
	if err != nil {
		return err
	}
	if event.Aggregate.Sequence != sequence {
		return fmt.Errorf("aggregate %s/%s sequence %d, want %d", event.Aggregate.Type, event.Aggregate.ID, event.Aggregate.Sequence, sequence)
	}
	return nil
}

// NextAggregateSequence returns the next Event-v2 sequence for one aggregate.
// Callers hold the journal write lock while deriving and appending the Event.
func NextAggregateSequence(journalDir string, aggregate Aggregate) (int, error) {
	conn, err := openSequenceProjection(journalDir)
	if err != nil {
		return 0, err
	}
	defer closeReplayDB(conn)
	return nextAggregateSequence(conn, journalDir, aggregate)
}

func nextAggregateSequence(conn *sql.DB, journalDir string, aggregate Aggregate) (int, error) {
	tracker, err := projectionTracker(conn, journalDir)
	if err != nil {
		return 0, err
	}
	if tracker != nil {
		if err := tracker.seed(Event{EventSchema: EventSchemaV2, Aggregate: aggregate}); err != nil {
			return 0, err
		}
		return tracker.sequences[aggregate.Type+"/"+aggregate.ID] + 1, nil
	}

	files, err := orderedJournalFiles(journalDir)
	if err != nil {
		return 0, err
	}
	tracker = newAggregateSequenceTracker()
	for _, fileName := range files {
		if err := addAggregateSequencesFromFile(tracker, filepath.Join(journalDir, fileName)); err != nil {
			return 0, err
		}
	}
	return tracker.sequences[aggregate.Type+"/"+aggregate.ID] + 1, nil
}

func addAggregateSequencesFromFile(tracker *aggregateSequenceTracker, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open journal file %q: %w", path, err)
	}
	defer closeReplayFile(file)

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := bytesTrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var stored Event
		if err := json.Unmarshal(line, &stored); err != nil {
			return fmt.Errorf("scan journal file %q: decode Event: %w", path, err)
		}
		if err := tracker.add(stored); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("scan journal file %q: %w", path, err)
	}
	return nil
}
