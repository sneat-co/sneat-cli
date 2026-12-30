package session

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/strongo/deviceauth"
)

func TestSaveRefreshIfCurrentKeepsLatestSpaceAndStorageMode(t *testing.T) {
	for _, mode := range []string{"keyring", "plaintext"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			legacyPath := filepath.Join(dir, "session.json")
			metaPath := filepath.Join(dir, "metadata.json")
			keyring := &fakeCredentialStore{}
			store := NewSecureStore(keyring, legacyPath, metaPath)
			var writer SessionStore = store
			if mode == "plaintext" {
				writer = NewInsecureStore(legacyPath, metaPath)
			}
			original := Session{
				UID: "user", Project: "project", Issuer: "issuer", ClientID: "cli",
				IDToken: "original", RefreshToken: "refresh", CurrentSpace: "private",
				ExpiresAt: time.Unix(1000, 0),
			}
			if err := writer.Save(original); err != nil {
				t.Fatal(err)
			}
			updated := original
			updated.CurrentSpace = "family"
			if err := writer.Save(updated); err != nil {
				t.Fatal(err)
			}
			renewed := Session{IDToken: "renewed", RefreshToken: "rotated", ExpiresAt: time.Unix(2000, 0)}
			if err := store.SaveRefreshIfCurrent(original, renewed); err != nil {
				t.Fatal(err)
			}
			if err := store.SaveRefreshIfCurrent(original, Session{IDToken: "stale"}); !errors.Is(err, ErrSessionChanged) {
				t.Fatalf("the old credentials should no longer match: %v", err)
			}
			got, err := store.Load()
			if err != nil {
				t.Fatal(err)
			}
			if got.UID != original.UID || got.Project != original.Project || got.Issuer != original.Issuer || got.ClientID != original.ClientID ||
				got.IDToken != renewed.IDToken || got.RefreshToken != renewed.RefreshToken || !got.ExpiresAt.Equal(renewed.ExpiresAt) ||
				got.CurrentSpace != updated.CurrentSpace {
				t.Fatal("refresh did not preserve the current account and Space while replacing its credentials")
			}
			if mode == "plaintext" && keyring.credential.AccessToken != "" {
				t.Fatal("refresh moved the plaintext session to the keyring")
			}
		})
	}
}

func TestSaveRefreshIfCurrentRejectsMissingOrUnreadableSession(t *testing.T) {
	dir := t.TempDir()
	legacyPath := filepath.Join(dir, "session.json")
	metaPath := filepath.Join(dir, "metadata.json")
	keyring := &fakeCredentialStore{loadErr: deviceauth.ErrCredentialNotFound}
	store := NewSecureStore(keyring, legacyPath, metaPath)
	original := Session{UID: "user", IDToken: "original"}
	renewed := Session{IDToken: "renewed"}
	if err := store.SaveRefreshIfCurrent(original, renewed); !errors.Is(err, ErrSessionChanged) {
		t.Fatalf("missing keyring session: %v", err)
	}
	if _, err := store.saveMetadata(metadata{Insecure: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveRefreshIfCurrent(original, renewed); !errors.Is(err, ErrSessionChanged) {
		t.Fatalf("missing plaintext session: %v", err)
	}
	if err := os.WriteFile(metaPath, []byte("malformed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveRefreshIfCurrent(original, renewed); err == nil || errors.Is(err, ErrSessionChanged) {
		t.Fatalf("unreadable metadata: %v", err)
	}
}

func TestSessionMutationsFailWhenLockIsUnavailable(t *testing.T) {
	dir := t.TempDir()
	legacyPath := filepath.Join(dir, "session.json")
	metaPath := filepath.Join(dir, "metadata.json")
	legacy := NewStore(legacyPath)
	if err := legacy.Save(Session{UID: "original"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(legacyPath+".lock", 0o700); err != nil {
		t.Fatal(err)
	}
	keyring := &fakeCredentialStore{loadErr: deviceauth.ErrCredentialNotFound}
	secure := NewSecureStore(keyring, legacyPath, metaPath)
	plaintext := NewInsecureStore(legacyPath, metaPath)
	for name, mutate := range map[string]func() error{
		"secure save":    func() error { return secure.Save(Session{}) },
		"secure clear":   secure.Clear,
		"insecure save":  func() error { return plaintext.Save(Session{}) },
		"insecure clear": plaintext.Clear,
		"migration":      func() error { _, err := secure.Load(); return err },
		"refresh":        func() error { return secure.SaveRefreshIfCurrent(Session{}, Session{}) },
	} {
		t.Run(name, func(t *testing.T) {
			if err := mutate(); err == nil {
				t.Fatal("session mutation succeeded without acquiring its lock")
			}
		})
	}
	if saved, err := legacy.Load(); err != nil || saved.UID != "original" {
		t.Fatal("an unlocked operation changed the session")
	}
	if _, err := lockSession(filepath.Join(legacyPath, "session.json")); err == nil {
		t.Fatal("lock was created under a non-directory")
	}
}

type credentialStoreWithLoad struct {
	fakeCredentialStore
	load func() (deviceauth.Credential, error)
}

func (s *credentialStoreWithLoad) Load() (deviceauth.Credential, error) { return s.load() }

func TestLegacyMigrationRechecksSessionAfterLocking(t *testing.T) {
	for _, action := range []string{"login", "logout"} {
		t.Run(action, func(t *testing.T) {
			dir := t.TempDir()
			legacyPath := filepath.Join(dir, "session.json")
			legacy := NewStore(legacyPath)
			if err := legacy.Save(Session{UID: "original"}); err != nil {
				t.Fatal(err)
			}
			keyring := &credentialStoreWithLoad{}
			keyring.load = func() (deviceauth.Credential, error) {
				keyring.load = func() (deviceauth.Credential, error) {
					if action == "login" {
						return deviceauth.Credential{AccountID: "new-login"}, nil
					}
					if err := legacy.Clear(); err != nil {
						t.Fatal(err)
					}
					return deviceauth.Credential{}, deviceauth.ErrCredentialNotFound
				}
				return deviceauth.Credential{}, deviceauth.ErrCredentialNotFound
			}
			store := NewSecureStore(keyring, legacyPath, filepath.Join(dir, "metadata.json"))
			current, err := store.Load()
			if action == "login" {
				if err != nil || current.UID != "new-login" {
					t.Fatalf("old plaintext credentials replaced the new login: %v", err)
				}
			} else if !errors.Is(err, ErrNoSession) {
				t.Fatalf("old plaintext credentials were recovered after logout: %v", err)
			}
		})
	}
}
