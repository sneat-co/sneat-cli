package session

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/strongo/deviceauth"
)

func TestSecureLoadWaitsForProjectSwitch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.json")
	metaPath := filepath.Join(dir, "metadata.json")
	keyring := &fakeCredentialStore{}
	reader := NewSecureStore(keyring, path, metaPath)
	writer := NewSecureStore(keyring, path, metaPath)
	original := Session{UID: "same-user", Project: "first-project", IDToken: "first-token"}
	replacement := Session{UID: original.UID, Project: "second-project", IDToken: "second-token"}
	if err := writer.Save(original); err != nil {
		t.Fatal(err)
	}

	writing := make(chan struct{})
	exposeNewMetadata := make(chan struct{})
	withSeam(t, &renameFileFn, func(from, to string) error {
		close(writing)
		<-exposeNewMetadata
		return os.Rename(from, to)
	})
	writeDone := make(chan error, 1)
	go func() { writeDone <- writer.Save(replacement) }()
	select {
	case <-writing:
	case err := <-writeDone:
		t.Fatalf("Save ended before publishing metadata: %v", err)
	}

	type result struct {
		value Session
		err   error
	}
	readDone := make(chan result, 1)
	go func() {
		value, err := reader.Load()
		readDone <- result{value, err}
	}()
	select {
	case read := <-readDone:
		close(exposeNewMetadata)
		writeErr := <-writeDone
		t.Fatalf("Load returned before the project write finished: project=%q, read error=%v, write error=%v", read.value.Project, read.err, writeErr)
	case <-time.After(100 * time.Millisecond):
		close(exposeNewMetadata)
	}
	if err := <-writeDone; err != nil {
		t.Fatal(err)
	}
	read := <-readDone
	if read.err != nil || read.value.Project != replacement.Project || read.value.IDToken != replacement.IDToken {
		t.Fatalf("Load did not return the completed project switch: project=%q, err=%v", read.value.Project, read.err)
	}
}

func TestSecureLoadRechecksWhenFirstWriterCreatesLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.json")
	metaPath := filepath.Join(dir, "metadata.json")
	keyring := &credentialStoreWithLoad{}
	keyring.credential = deviceauth.Credential{AccountID: "same-user", AccessToken: "first-token"}
	store := NewSecureStore(keyring, path, metaPath)
	// Simulate older installations, which wrote metadata without a lock.
	if _, err := store.saveMetadata(metadata{Project: "first-project"}); err != nil {
		t.Fatal(err)
	}
	keyring.load = func() (deviceauth.Credential, error) {
		keyring.load = keyring.fakeCredentialStore.Load
		if err := store.Save(Session{UID: "same-user", Project: "second-project", IDToken: "second-token"}); err != nil {
			return deviceauth.Credential{}, err
		}
		return keyring.credential, nil
	}
	current, err := store.Load()
	if err != nil || current.Project != "second-project" || current.IDToken != "second-token" {
		t.Fatalf("Load mixed records from before and after the first write: project=%q, err=%v", current.Project, err)
	}
}

func TestSecureSaveKeepsProjectAndCredentialsTogetherOnWriteError(t *testing.T) {
	for _, step := range []string{"before rename", "after rename"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			store := NewSecureStore(&fakeCredentialStore{}, filepath.Join(dir, "session.json"), filepath.Join(dir, "metadata.json"))
			original := Session{UID: "same-user", Project: "first-project", IDToken: "first-token"}
			replacement := Session{UID: original.UID, Project: "second-project", IDToken: "second-token"}
			if err := store.Save(original); err != nil {
				t.Fatal(err)
			}
			writeErr := errors.New("metadata write failed")
			want := original
			if step == "before rename" {
				withSeam(t, &renameFileFn, func(string, string) error { return writeErr })
			} else {
				withSeam(t, &syncDirFn, func(*os.File) error { return writeErr })
				want = replacement
			}
			if err := store.Save(replacement); !errors.Is(err, writeErr) {
				t.Fatalf("expected metadata error, got %v", err)
			}
			got, err := store.Load()
			if err != nil || got.Project != want.Project || got.IDToken != want.IDToken {
				t.Fatalf("Load returned inconsistent project or credentials after failed save: project=%q, err=%v", got.Project, err)
			}
		})
	}
}
