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

// SaveRefreshIfCurrent writes renewed credentials only while the original
// sign-in is still current. Non-authentication fields and storage mode come
// from the current session, so renewal cannot overwrite their updates.
func (s *SecureStore) SaveRefreshIfCurrent(original, renewed Session) error {
	lock, err := lockSession(s.legacy.path)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Unlock() }()
	current, insecure, err := s.loadCurrent()
	switch {
	case errors.Is(err, ErrNoSession), errors.Is(err, deviceauth.ErrCredentialNotFound):
		return ErrSessionChanged
	case err != nil:
		return err
	case !sameSignIn(current, original):
		return ErrSessionChanged
	}
	current.IDToken = renewed.IDToken
	current.RefreshToken = renewed.RefreshToken
	current.ExpiresAt = renewed.ExpiresAt
	if insecure {
		return s.legacy.Save(current)
	}
	return s.save(current)
}

func sameSignIn(a, b Session) bool {
	return a.UID == b.UID && a.Project == b.Project && a.Issuer == b.Issuer && a.ClientID == b.ClientID &&
		a.IDToken == b.IDToken && a.RefreshToken == b.RefreshToken && a.ExpiresAt.Equal(b.ExpiresAt)
}
