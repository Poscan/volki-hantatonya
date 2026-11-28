package runhistory

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"surgut-transit/internal/service/assessment"
)

const (
	// DefaultDir can be overridden in the app configuration.
	DefaultDir = "data/demo-runs"
	extension  = ".jsonl"
)

type Store struct {
	dir string
}

func Open(dir string) (*Store, error) {
	if dir == "" {
		dir = DefaultDir
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// Save publishes immutable runs through an atomic link that also prevents
// overwriting an existing ID if two processes share the same directory.
func (s *Store) Save(run assessment.Run) error {
	if !validID(run.ID) {
		return fmt.Errorf("invalid run ID %q", run.ID)
	}
	if run.CompletedAt.IsZero() || run.TripCount == 0 || run.TripCount != len(run.Trips) {
		return fmt.Errorf("invalid completed run %q", run.ID)
	}
	tmp, err := os.CreateTemp(s.dir, ".run-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	defer func() { _ = tmp.Close() }()

	enc := json.NewEncoder(tmp)
	if err := enc.Encode(run.RunSummary); err != nil {
		return err
	}
	ids := make(map[string]bool, len(run.Trips))
	for _, trip := range run.Trips {
		if trip.Plan.ID == "" || ids[trip.Plan.ID] || trip.Comparison == nil {
			return fmt.Errorf("invalid completed trip %q in run %q", trip.Plan.ID, run.ID)
		}
		ids[trip.Plan.ID] = true
		if err := enc.Encode(trip); err != nil {
			return err
		}
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	return os.Link(tmp.Name(), s.path(run.ID))
}

func (s *Store) Get(id string) (assessment.Run, error) {
	if !validID(id) {
		return assessment.Run{}, fs.ErrNotExist
	}
	file, err := os.Open(s.path(id))
	if err != nil {
		return assessment.Run{}, err
	}
	defer func() { _ = file.Close() }()
	dec := json.NewDecoder(file)
	summary, err := readSummary(dec, id)
	if err != nil {
		return assessment.Run{}, err
	}

	run := assessment.Run{RunSummary: summary}
	for range summary.TripCount {
		var trip assessment.RunTrip
		if err := dec.Decode(&trip); err != nil {
			return assessment.Run{}, err
		}
		if trip.Comparison == nil {
			return assessment.Run{}, fmt.Errorf("missing comparison for trip %q in run %q", trip.Plan.ID, id)
		}
		run.Trips = append(run.Trips, trip)
	}
	if err := dec.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return assessment.Run{}, fmt.Errorf("unexpected data after %d trips in run %q", summary.TripCount, id)
	}
	return run, nil
}

// TripSamples reads only the requested trip's GPS from a completed run.
func (s *Store) TripSamples(runID, tripID string) ([]assessment.Sample, error) {
	if !validID(runID) {
		return nil, fs.ErrNotExist
	}
	file, err := os.Open(s.path(runID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	dec := json.NewDecoder(file)
	summary, err := readSummary(dec, runID)
	if err != nil {
		return nil, err
	}
	for range summary.TripCount {
		var entry struct {
			Plan struct {
				ID string `json:"id"`
			} `json:"plan"`
			Samples json.RawMessage `json:"samples"`
		}
		if err := dec.Decode(&entry); err != nil {
			return nil, err
		}
		if entry.Plan.ID == tripID {
			var samples []assessment.Sample
			err := json.Unmarshal(entry.Samples, &samples)
			return samples, err
		}
	}
	return nil, fs.ErrNotExist
}

func (s *Store) List() ([]assessment.RunSummary, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	runs := make([]assessment.RunSummary, 0, len(entries))
	for _, entry := range entries {
		id, found := strings.CutSuffix(entry.Name(), extension)
		if !found || !entry.Type().IsRegular() || !validID(id) {
			continue
		}
		file, err := os.Open(s.path(id))
		if err != nil {
			return nil, err
		}
		summary, err := readSummary(json.NewDecoder(file), id)
		_ = file.Close()
		if err != nil {
			return nil, err
		}
		runs = append(runs, summary)
	}
	slices.SortFunc(runs, func(a, b assessment.RunSummary) int {
		if order := b.CompletedAt.Compare(a.CompletedAt); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return runs, nil
}

func readSummary(dec *json.Decoder, id string) (assessment.RunSummary, error) {
	var summary assessment.RunSummary
	if err := dec.Decode(&summary); err != nil {
		return summary, err
	}
	if summary.ID != id || summary.TripCount <= 0 || summary.CompletedAt.IsZero() {
		return summary, fmt.Errorf("invalid metadata for run %q", id)
	}
	return summary, nil
}

func (s *Store) path(id string) string {
	return filepath.Join(s.dir, id+extension)
}

func validID(id string) bool {
	// Restrict file and download names to the alphabet used by rand.Text.
	return len(id) >= 26 && len(id) <= 128 && strings.IndexFunc(id, func(c rune) bool {
		return (c < 'A' || c > 'Z') && (c < '2' || c > '7')
	}) < 0
}
