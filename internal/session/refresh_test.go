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

func TestConditionalSpaceSelectionAndLogout(t *testing.T) {
	for _, mode := range []string{"keyring", "plaintext"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			legacyPath := filepath.Join(dir, "session.json")
			metaPath := filepath.Join(dir, "metadata.json")
			secure := NewSecureStore(&fakeCredentialStore{}, legacyPath, metaPath)
			var store SessionStore = secure
			if mode == "plaintext" {
				store = NewInsecureStore(legacyPath, metaPath)
			}
			original := Session{UID: "first", IDToken: "first-token", CurrentSpace: "private"}
			if err := store.Save(original); err != nil {
				t.Fatal(err)
			}
			if err := SetCurrentSpaceIfCurrent(secure, original, "family"); err != nil {
				t.Fatal(err)
			}
			renewed := Session{UID: original.UID, IDToken: "renewed-token"}
			if err := SaveRefresh(store, original, renewed, "wrong-user"); !errors.Is(err, ErrSessionChanged) {
				t.Fatalf("unexpected identity was not rejected: %v", err)
			}
			if err := SaveRefresh(store, original, renewed, original.UID); err != nil {
				t.Fatal(err)
			}
			got, err := store.Load()
			if err != nil || got.CurrentSpace != "family" || got.IDToken != renewed.IDToken || got.UID != original.UID {
				t.Fatalf("conditional updates did not preserve the current user or Space: %v", err)
			}
			replacement := Session{UID: "second", IDToken: "second-token", CurrentSpace: "second-space"}
			if err := store.Save(replacement); err != nil {
				t.Fatal(err)
			}
			if err := SetCurrentSpaceIfCurrent(secure, got, "stale-space"); !errors.Is(err, ErrSessionChanged) {
				t.Fatalf("stale Space selection did not fail: %v", err)
			}
			if err := ClearIfCurrent(store, got); !errors.Is(err, ErrSessionChanged) {
				t.Fatalf("stale logout did not fail: %v", err)
			}
			current, err := store.Load()
			if err != nil || current.CurrentSpace != replacement.CurrentSpace || current.IDToken != replacement.IDToken || current.UID != replacement.UID {
				t.Fatalf("stale updates modified a newer sign-in: %v", err)
			}
			if err := ClearIfCurrent(store, current); err != nil {
				t.Fatal(err)
			}
			if err := SetCurrentSpaceIfCurrent(secure, current, "stale-space"); !errors.Is(err, ErrSessionChanged) {
				t.Fatalf("Space selection restored a signed-out session: %v", err)
			}
		})
	}
}

func TestPlaintextConditionalUpdatesHonorTheCurrentStorageMode(t *testing.T) {
	dir := t.TempDir()
	legacyPath := filepath.Join(dir, "session.json")
	metaPath := filepath.Join(dir, "metadata.json")
	plaintext := NewInsecureStore(legacyPath, metaPath)
	secure := NewSecureStore(&fakeCredentialStore{}, legacyPath, metaPath)
	original := Session{UID: "first", IDToken: "plaintext-token"}
	if err := plaintext.Save(original); err != nil {
		t.Fatal(err)
	}
	replacement := Session{UID: "second", IDToken: "keyring-token"}
	if err := secure.Save(replacement); err != nil {
		t.Fatal(err)
	}
	if err := plaintext.ClearIfCurrent(original); !errors.Is(err, ErrSessionChanged) {
		t.Fatalf("stale plaintext logout should fail: %v", err)
	}
	if err := plaintext.SaveRefreshIfCurrent(original, Session{IDToken: "renewed"}); !errors.Is(err, ErrSessionChanged) {
		t.Fatalf("stale plaintext refresh should fail: %v", err)
	}
	current, err := secure.Load()
	if err != nil || current.UID != replacement.UID || current.IDToken != replacement.IDToken {
		t.Fatalf("plaintext updates modified a newer keyring sign-in: %v", err)
	}
	if err := os.WriteFile(metaPath, []byte("malformed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := plaintext.ClearIfCurrent(original); err == nil || errors.Is(err, ErrSessionChanged) {
		t.Fatalf("unreadable metadata: %v", err)
	}
}

func TestSessionUpdatesSupportSimpleStores(t *testing.T) {
	store := &memoryStoreForDeviceAuth{value: Session{UID: "first", IDToken: "original"}, has: true}
	if err := SaveRefresh(store, store.value, Session{UID: "first", IDToken: "renewed"}, "first"); err != nil {
		t.Fatal(err)
	}
	if err := SetCurrentSpaceIfCurrent(store, store.value, "family"); err != nil {
		t.Fatal(err)
	}
	if store.value.IDToken != "renewed" || store.value.CurrentSpace != "family" {
		t.Fatal("simple store did not receive the updates")
	}
	if err := ClearIfCurrent(store, store.value); err != nil || store.has {
		t.Fatalf("simple store was not cleared: %v", err)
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
