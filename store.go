package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/die-mould-shot-count-tracker/internal/tooling"
)

// Store keeps the register in memory and in one plain JSON file. Writes go to a
// temporary file beside it which is then renamed over it, so a crash or a full
// disk leaves the previous good file intact.
type Store struct {
	mu     sync.Mutex
	path   string
	ledger tooling.Ledger
	seen   os.FileInfo // the file as last read or written here; nil when there was none
}

// OpenStore loads the data file, or starts an empty register if there is none.
// A file that is there but cannot be trusted stops the program: starting empty
// would look like a shop with no tools.
func OpenStore(path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	s := &Store{path: absolute, ledger: tooling.Ledger{Version: tooling.Version}}

	raw, err := os.ReadFile(absolute)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the data file: %w", err)
	}
	s.ledger = tooling.Ledger{}
	if err := json.Unmarshal(raw, &s.ledger); err != nil {
		return nil, fmt.Errorf("the data file %s is damaged (%w). Nothing was changed: restore it from your backup, or name another file with -data", absolute, err)
	}
	if err := s.ledger.Check(time.Now()); err != nil {
		return nil, fmt.Errorf("the data file %s cannot be used: %w. Nothing was changed: restore it from your backup, or name another file with -data", absolute, err)
	}
	if s.seen, err = os.Stat(absolute); err != nil {
		return nil, fmt.Errorf("could not read the data file: %w", err)
	}
	return s, nil
}

// Path is where the data file lives.
func (s *Store) Path() string { return s.path }

// Ledger returns the register. Its entries are never changed once appended, so
// the caller may read it without holding the lock.
func (s *Store) Ledger() tooling.Ledger {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ledger
}

// Add appends an entry, on disk first and then in memory.
func (s *Store) Add(in tooling.Input) (tooling.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, entry, err := s.ledger.Add(in, time.Now())
	if err != nil {
		return entry, err
	}
	if err := s.save(next); err != nil {
		return tooling.Entry{}, saveError{err}
	}
	s.ledger = next
	return entry, nil
}

// saveError marks a failure of the disk rather than of the entry.
type saveError struct{ error }

func (s *Store) save(ledger tooling.Ledger) error {
	// A second copy of the program on the same file would otherwise wipe out
	// whatever the first one had saved.
	now, err := os.Stat(s.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("not saved: could not check the data file: %w", err)
	}
	if (now == nil) != (s.seen == nil) || (now != nil && (!now.ModTime().Equal(s.seen.ModTime()) || now.Size() != s.seen.Size())) {
		return fmt.Errorf("not saved: %s was changed by something else since this program opened it. Close any other copy, then restart this one", s.path)
	}

	raw, err := json.MarshalIndent(ledger, "", " ")
	if err != nil {
		return fmt.Errorf("not saved: could not encode the register: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), filepath.Base(s.path)+".tmp-*") // readable by its owner only
	if err != nil {
		return fmt.Errorf("not saved: could not write beside the data file: %w", err)
	}
	defer os.Remove(tmp.Name()) // harmless once the rename has happened
	_, err = tmp.Write(append(raw, '\n'))
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("not saved: could not write the data file: %w", err)
	}
	written, err := os.Stat(tmp.Name())
	if err != nil {
		return fmt.Errorf("not saved: %w", err)
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return fmt.Errorf("not saved: could not replace the data file: %w", err)
	}
	s.seen = written
	return nil
}
