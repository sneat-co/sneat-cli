// Package mcplocal keeps the two files that the MCP server needs on this
// computer: whether the person has turned the connection on, and how often each
// tool was used.
package mcplocal

import (
	"context"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

const (
	switchFile = "mcp.json"
	usageFile  = "mcp-usage.json"
	lockFile   = "mcp-usage.lock"

	// lockWithin is how long a count waits for another server. After that the
	// count is lost, so that the tool is not held up.
	lockWithin = time.Second
	lockRetry  = 10 * time.Millisecond
)

// Store is the folder that holds the files.
type Store struct{ dir string }

// New returns a Store in dir, which is created when something is saved.
func New(dir string) *Store { return &Store{dir: dir} }

// UsagePath is the file that holds the usage counts.
func (s *Store) UsagePath() string { return filepath.Join(s.dir, usageFile) }

type switchState struct {
	On bool `json:"on"`
}

// On reports whether the connection is on. It is off at first, and it counts as
// off if the file cannot be read.
func (s *Store) On() (bool, error) {
	var state switchState
	err := s.load(switchFile, &state)
	return state.On && err == nil, err
}

// Turn turns the connection on or off. Running servers notice it with their
// next call.
func (s *Store) Turn(on bool) error { return s.save(switchFile, switchState{On: on}) }

// Tool holds the counts of one tool on one day.
type Tool struct {
	OK int `json:"ok"`
	// Failed counts the failures by kind.
	Failed map[string]int `json:"failed,omitempty"`
}

// Usage maps a day (YYYY-MM-DD) and the name of a tool to its counts.
type Usage map[string]map[string]Tool

// Usage reads the counts.
func (s *Store) Usage() (Usage, error) {
	usage := make(Usage)
	err := s.load(usageFile, &usage)
	return usage, err
}

// Count adds one use of a tool. failed is the kind of failure, or "" for a
// success. If the file is damaged, it is left as it is.
func (s *Store) Count(day time.Time, tool, failed string) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(s.dir, lockFile), flock.SetPermissions(0o600))
	ctx, cancel := context.WithTimeout(context.Background(), lockWithin)
	defer cancel()
	if _, err := lock.TryLockContext(ctx, lockRetry); err != nil {
		return fmt.Errorf("another server holds the usage file: %w", err)
	}
	defer func() { _ = lock.Unlock() }()

	usage, err := s.Usage()
	if err != nil {
		return err
	}
	date := day.Format(time.DateOnly)
	if usage[date] == nil {
		usage[date] = make(map[string]Tool)
	}
	counts := usage[date][tool]
	if failed == "" {
		counts.OK++
	} else {
		if counts.Failed == nil {
			counts.Failed = make(map[string]int)
		}
		counts.Failed[failed]++
	}
	usage[date][tool] = counts
	return s.save(usageFile, usage)
}

// load reads a file into v. A missing file leaves v as it is.
func (s *Store) load(name string, v any) error {
	data, err := os.ReadFile(filepath.Join(s.dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = jsonv2.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s is damaged: %w", filepath.Join(s.dir, name), err)
	}
	return nil
}

// writeFile is a seam: tests cannot fill a disk.
var writeFile = func(f *os.File, data []byte) error {
	_, err := f.Write(data)
	return err
}

// save replaces a file at once, so that a reader never sees half of it.
func (s *Store) save(name string, v any) error {
	data, err := jsonv2.Marshal(v, jsontext.WithIndent("  "), jsonv2.Deterministic(true))
	if err != nil {
		return err
	}
	if err = os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(s.dir, name+"-*") // created with mode 0600
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	if err = errors.Join(writeFile(temp, append(data, '\n')), temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), filepath.Join(s.dir, name))
}
