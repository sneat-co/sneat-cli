package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
	"github.com/strongo/deviceauth"
)

// lockSession coordinates sign-in, sign-out and refresh between CLI processes.
// Keep the empty file in place so every process locks the same file.
func lockSession(legacyPath string) (*flock.Flock, error) {
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o700); err != nil {
		return nil, err
	}
	return openSessionLock(legacyPath, os.O_CREATE|os.O_RDWR)
}

func openSessionLock(legacyPath string, flags int) (*flock.Flock, error) {
	lock := flock.New(legacyPath+".lock", flock.SetFlag(flags), flock.SetPermissions(0o600))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := lock.TryLockContext(ctx, 10*time.Millisecond); err != nil {
		return nil, err
	}
	return lock, nil
}

// RefreshStore persists renewed credentials only for the sign-in that was
// used to obtain them. The current storage mode and Space are preserved.
type RefreshStore interface {
	SaveRefreshIfCurrent(original, renewed Session) error
}

// SaveRefresh validates the renewed account for a store that supports
// conditional writes. Simple stores used by local callers may implement Save.
func SaveRefresh(store interface{ Save(Session) error }, original, renewed Session, uid string) error {
	if guarded, ok := store.(RefreshStore); ok {
		if uid == "" || uid != original.UID {
			return ErrSessionChanged
		}
		return guarded.SaveRefreshIfCurrent(original, renewed)
	}
	return store.Save(renewed)
}

// ClearIfCurrent removes the selected sign-in using an atomic comparison when
// the store supports it.
func ClearIfCurrent(store SessionStore, original Session) error {
	if guarded, ok := store.(interface{ ClearIfCurrent(Session) error }); ok {
		return guarded.ClearIfCurrent(original)
	}
	return store.Clear()
}

// SetCurrentSpaceIfCurrent updates the Space selected for the supplied sign-in.
func SetCurrentSpaceIfCurrent(store SessionStore, original Session, space string) error {
	if guarded, ok := store.(interface{ SetCurrentSpaceIfCurrent(Session, string) error }); ok {
		return guarded.SetCurrentSpaceIfCurrent(original, space)
	}
	original.CurrentSpace = space
	return store.Save(original)
}

func (s *SecureStore) SaveRefreshIfCurrent(original, renewed Session) error {
	return updateSessionIfCurrent(s.legacy.path, original, s.loadCurrent, func(current Session, insecure bool) error {
		current = renewCredentials(current, renewed)
		if insecure {
			return s.legacy.Save(current)
		}
		return s.save(current)
	})
}

func (s *SecureStore) ClearIfCurrent(original Session) error {
	return updateSessionIfCurrent(s.legacy.path, original, s.loadCurrent, func(_ Session, insecure bool) error {
		return s.clear(insecure)
	})
}

func (s *SecureStore) SetCurrentSpaceIfCurrent(original Session, space string) error {
	return updateSessionIfCurrent(s.legacy.path, original, s.loadCurrent, func(current Session, insecure bool) error {
		current.CurrentSpace = space
		if insecure {
			return s.legacy.Save(current)
		}
		_, err := s.saveMetadata(metadata{Project: current.Project, CurrentSpace: space})
		return err
	})
}

func (s *InsecureStore) SaveRefreshIfCurrent(original, renewed Session) error {
	return updateSessionIfCurrent(s.legacy.path, original, s.loadCurrent, func(current Session, _ bool) error {
		return s.legacy.Save(renewCredentials(current, renewed))
	})
}

func (s *InsecureStore) ClearIfCurrent(original Session) error {
	return updateSessionIfCurrent(s.legacy.path, original, s.loadCurrent, func(Session, bool) error {
		return s.clear()
	})
}

func (s *InsecureStore) loadCurrent() (Session, bool, error) {
	meta, err := loadMetadata(s.metadataPath)
	if err != nil {
		return Session{}, false, err
	}
	if !meta.Insecure {
		return Session{}, false, ErrSessionChanged
	}
	current, err := s.legacy.Load()
	return current, true, err
}

func updateSessionIfCurrent(path string, original Session, load func() (Session, bool, error), update func(Session, bool) error) error {
	lock, err := lockSession(path)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Unlock() }()
	current, insecure, err := load()
	switch {
	case errors.Is(err, ErrNoSession), errors.Is(err, deviceauth.ErrCredentialNotFound):
		return ErrSessionChanged
	case err != nil:
		return err
	case !sameSignIn(current, original):
		return ErrSessionChanged
	}
	return update(current, insecure)
}

func renewCredentials(current, renewed Session) Session {
	current.IDToken = renewed.IDToken
	current.RefreshToken = renewed.RefreshToken
	current.ExpiresAt = renewed.ExpiresAt
	current.TokenType = renewed.TokenType
	return current
}

func sameSignIn(a, b Session) bool {
	return a.UID == b.UID && a.Project == b.Project && a.Issuer == b.Issuer && a.ClientID == b.ClientID &&
		a.IDToken == b.IDToken && a.RefreshToken == b.RefreshToken && a.ExpiresAt.Equal(b.ExpiresAt)
}
