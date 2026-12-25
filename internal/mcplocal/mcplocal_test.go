package mcplocal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/flock"
)

var day = time.Date(2027, 1, 10, 9, 0, 0, 0, time.UTC)

func TestSwitch(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sneat")
	s, running := New(dir), New(dir)
	is := func(want bool) {
		t.Helper()
		if on, err := running.On(); on != want || err != nil {
			t.Fatalf("On() = %v, %v, want %v", on, err, want)
		}
	}
	is(false) // off at first
	for _, on := range []bool{true, false, true} {
		if err := s.Turn(on); err != nil {
			t.Fatal(err)
		}
		is(on)
	}
	if err := os.WriteFile(filepath.Join(dir, switchFile), []byte(`{"on":true`), 0o600); err != nil {
		t.Fatal(err)
	}
	if on, err := s.On(); on || err == nil {
		t.Fatalf("a damaged file counts as on: %v, %v", on, err)
	}
}

func TestCount(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "sneat"))
	if usage, err := s.Usage(); err != nil || len(usage) != 0 {
		t.Fatal(usage, err)
	}
	for _, c := range []struct {
		day          time.Time
		tool, failed string
	}{
		{day, "list_get", ""}, {day, "list_get", ""}, {day, "list_get", "off"}, {day, "list_get", "off"},
		{day, "asset_get", "not_found"}, {day.AddDate(0, 0, 1), "list_get", ""},
	} {
		if err := s.Count(c.day, c.tool, c.failed); err != nil {
			t.Fatal(err)
		}
	}
	want := Usage{
		"2027-01-10": {"list_get": {OK: 2, Failed: map[string]int{"off": 2}}, "asset_get": {Failed: map[string]int{"not_found": 1}}},
		"2027-01-11": {"list_get": {OK: 1}},
	}
	if got, err := s.Usage(); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Usage() = %v, %v", got, err)
	}
}

func TestFilesArePrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sneat")
	s := New(dir)
	if err := s.Count(day, "list_get", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Turn(true); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
		if info, err := entry.Info(); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v", entry.Name(), info.Mode())
		}
	}
	// No temporary file is left behind.
	if want := []string{usageFile, lockFile, switchFile}; !reflect.DeepEqual(names, want) {
		t.Errorf("files are %v", names)
	}
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Errorf("the folder has mode %v", info.Mode())
	}
}

// Two servers count at the same time, and no count is lost.
func TestCount_TwoServers(t *testing.T) {
	dir := t.TempDir()
	const each = 40
	var wg sync.WaitGroup
	for range 2 {
		s := New(dir)
		wg.Go(func() {
			for range each {
				if err := s.Count(day, "list_get", ""); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if usage, err := New(dir).Usage(); err != nil || usage["2027-01-10"]["list_get"].OK != 2*each {
		t.Fatal(usage, err)
	}
}

func TestCount_LockHeld(t *testing.T) {
	dir := t.TempDir()
	lock := flock.New(filepath.Join(dir, lockFile))
	if err := lock.Lock(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Unlock() }()
	started := time.Now()
	if err := New(dir).Count(day, "list_get", ""); err == nil || time.Since(started) > 5*time.Second {
		t.Fatal(err, time.Since(started))
	}
}

func TestCount_DamagedFileIsKept(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, usageFile)
	if err := os.WriteFile(path, []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := New(dir).Count(day, "list_get", ""); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "half" {
		t.Fatalf("the file is now %q", data)
	}
}

func TestNoFolder(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(filepath.Join(file, "sneat"))
	if err := s.Count(day, "list_get", ""); err == nil {
		t.Error("Count reports no error")
	}
	if err := s.Turn(true); err == nil {
		t.Error("Turn reports no error")
	}
	if _, err := s.Usage(); err == nil {
		t.Error("Usage reports no error")
	}
}

func TestSave_Errors(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if err := s.save(usageFile, func() {}); err == nil {
		t.Error("no error for a value without a JSON form")
	}
	if err := s.save("no/such/folder", 1); err == nil {
		t.Error("no error without a folder")
	}
	write := writeFile
	t.Cleanup(func() { writeFile = write })
	writeFile = func(*os.File, []byte) error { return os.ErrClosed }
	if err := s.save(usageFile, 1); err == nil {
		t.Error("no error for a full disk")
	}
}

func TestUsagePath(t *testing.T) {
	s := New(t.TempDir())
	if err := s.Count(day, "list_get", ""); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(s.UsagePath())
	if err != nil || !json.Valid(data) {
		t.Fatal(string(data), err)
	}
}
