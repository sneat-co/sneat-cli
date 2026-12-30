package session

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/strongo/deviceauth"
)

// ErrNoSession is returned by Load when no session file exists.
var ErrNoSession = errors.New("no session; run 'sneat auth login'")

// ErrSessionChanged means an update no longer matches the stored sign-in.
var ErrSessionChanged = errors.New("the stored sign-in changed")

// Session is the persisted authentication state.
type Session struct {
	Project      string    `json:"project"`
	UID          string    `json:"uid"`
	Email        string    `json:"email"`
	IDToken      string    `json:"idToken"`
	RefreshToken string    `json:"refreshToken"`
	ExpiresAt    time.Time `json:"expiresAt"`
	// CurrentSpace is the default space for commands when --space is omitted.
	// It may be a real space id or a pseudo id ("family" / "private").
	CurrentSpace string `json:"currentSpace,omitempty"`
	// The following fields bind a device-auth session to its issuer/client.
	// They are not secrets; the ID and refresh tokens remain the sensitive data.
	Issuer    string   `json:"issuer,omitempty"`
	ClientID  string   `json:"clientId,omitempty"`
	Scopes    []string `json:"scopes,omitempty"`
	TokenType string   `json:"tokenType,omitempty"`
}

// SessionStore is the common storage contract used by commands and deviceauth.
type SessionStore interface {
	Save(Session) error
	Load() (Session, error)
	Clear() error
}

// Store reads/writes a Session as a 0600 JSON file.
type Store struct{ path string }

// NewStore returns a Store backed by the given file path.
func NewStore(path string) *Store { return &Store{path: path} }

// DefaultPath returns <userConfigDir>/sneat/session.json.
func DefaultPath(userConfigDir func() (string, error)) (string, error) {
	dir, err := userConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "sneat", "session.json"), nil
}

// DefaultMetadataPath returns the non-secret metadata companion used by the
// keyring-backed store. It deliberately never contains a bearer or refresh
// token.
func DefaultMetadataPath(userConfigDir func() (string, error)) (string, error) {
	dir, err := userConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "sneat", "session-metadata.json"), nil
}

// jsonMarshalIndentFn is a test seam over json.MarshalIndent (Session always
// marshals successfully today, so an error here is otherwise unreachable).
var jsonMarshalIndentFn = func(v any, prefix, indent string) ([]byte, error) {
	return jsonv2.Marshal(v, jsonv1.DefaultOptionsV1(), jsontext.WithIndentPrefix(prefix), jsontext.WithIndent(indent))
}

// Save writes the session as 0600 JSON, creating the parent dir (0700).
func (s *Store) Save(sess Session) error {
	data, err := jsonMarshalIndentFn(sess, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(s.path, data, 0o600)
}

// Load reads the session, returning ErrNoSession if the file is absent.
func (s *Store) Load() (Session, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return Session{}, ErrNoSession
	}
	if err != nil {
		return Session{}, err
	}
	var sess Session
	if err := jsonv2.Unmarshal(data, &sess, jsonv1.DefaultOptionsV1()); err != nil {
		return Session{}, err
	}
	return sess, nil
}

// removeFileFn is a test seam over os.Remove, shared by every Clear path in
// this package.
var removeFileFn = os.Remove

// Clear removes the session file; absence is not an error.
func (s *Store) Clear() error {
	err := removeFileFn(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// statFile is a test seam over os.Stat.
var statFile = os.Stat

// SecureStore keeps Firebase tokens in an operating-system keyring via
// deviceauth. The legacy file is consulted only to migrate an existing local
// session; it is not removed until a later explicit logout.
type SecureStore struct {
	credentials     deviceauth.Store
	loadCredentials func() (deviceauth.Store, error)
	credentialsMu   sync.Mutex
	legacy          *Store
	metadataPath    string
}

// NewSecureStore constructs a keyring-backed SessionStore. credentials must
// use an issuer-and-client-specific keyring account supplied by the caller.
func NewSecureStore(credentials deviceauth.Store, legacyPath, metadataPath string) *SecureStore {
	return &SecureStore{
		credentials:  credentials,
		legacy:       NewStore(legacyPath),
		metadataPath: metadataPath,
	}
}

// NewLazySecureStore delays keyring initialization. This lets an explicitly
// requested insecure store work on headless machines where no keyring exists.
func NewLazySecureStore(load func() (deviceauth.Store, error), legacyPath, metadataPath string) *SecureStore {
	return &SecureStore{loadCredentials: load, legacy: NewStore(legacyPath), metadataPath: metadataPath}
}

func (s *SecureStore) credentialStore() (deviceauth.Store, error) {
	s.credentialsMu.Lock()
	defer s.credentialsMu.Unlock()
	if s.credentials != nil {
		return s.credentials, nil
	}
	if s.loadCredentials == nil {
		return nil, errors.New("secure session store has no credential store")
	}
	credentials, err := s.loadCredentials()
	if err != nil {
		return nil, err
	}
	if credentials == nil {
		return nil, errors.New("secure session store has no credential store")
	}
	s.credentials = credentials
	return credentials, nil
}

type metadata struct {
	Project      string `json:"project"`
	CurrentSpace string `json:"currentSpace,omitempty"`
	Insecure     bool   `json:"insecureStorage,omitempty"`
}

// Save writes tokens to the keyring before updating non-secret metadata.
func (s *SecureStore) Save(sess Session) error {
	lock, err := lockSession(s.legacy.path)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Unlock() }()
	return s.save(sess)
}

func (s *SecureStore) save(sess Session) error {
	credentials, err := s.credentialStore()
	if err != nil {
		return err
	}
	previous, previousErr := credentials.Load()
	if previousErr != nil && !errors.Is(previousErr, deviceauth.ErrCredentialNotFound) {
		return previousErr
	}
	credential := deviceauth.Credential{
		AccessToken:  sess.IDToken,
		RefreshToken: sess.RefreshToken,
		Expiry:       sess.ExpiresAt,
		AccountID:    sess.UID,
		AccountName:  sess.Email,
		Issuer:       sess.Issuer,
		ClientID:     sess.ClientID,
		Scopes:       append([]string(nil), sess.Scopes...),
		TokenType:    sess.TokenType,
	}
	if err := credentials.Save(credential); err != nil {
		return err
	}
	replaced, err := s.saveMetadata(metadata{Project: sess.Project, CurrentSpace: sess.CurrentSpace})
	// Once the new metadata is visible, keep its matching credentials even if
	// a later durability check fails.
	if err != nil && !replaced {
		if previousErr == nil {
			_ = credentials.Save(previous)
		} else {
			_ = credentials.Delete()
		}
	}
	return err
}

// Load returns the selected session and migrates a legacy 0600 session if needed.
func (s *SecureStore) Load() (Session, error) {
	lock, lockErr := openSessionLock(s.legacy.path, os.O_RDWR)
	if errors.Is(lockErr, os.ErrNotExist) {
		current, _, err := s.loadCurrent()
		flags := os.O_RDWR
		if errors.Is(err, deviceauth.ErrCredentialNotFound) {
			// Only migration needs to create a lock on the read path.
			if _, err = s.legacy.Load(); err == nil {
				flags |= os.O_CREATE
			}
		}
		// If a writer created the persistent lock after the first open, read
		// again under it. A snapshot taken before any writer is coherent.
		lock, lockErr = openSessionLock(s.legacy.path, flags)
		if flags == os.O_RDWR && errors.Is(lockErr, os.ErrNotExist) {
			return current, err
		}
	}
	if lockErr != nil {
		return Session{}, lockErr
	}
	defer func() { _ = lock.Unlock() }()
	current, _, err := s.loadCurrent()
	if !errors.Is(err, deviceauth.ErrCredentialNotFound) {
		return current, err
	}
	legacy, err := s.legacy.Load()
	if err != nil {
		return Session{}, err
	}
	if err := s.save(legacy); err != nil {
		return Session{}, fmt.Errorf("migrate legacy session to keyring: %w", err)
	}
	if err := s.legacy.Clear(); err != nil {
		return Session{}, fmt.Errorf("remove migrated legacy session: %w", err)
	}
	return legacy, nil
}

func (s *SecureStore) loadCurrent() (Session, bool, error) {
	meta, err := loadMetadata(s.metadataPath)
	if err != nil {
		return Session{}, false, err
	}
	if meta.Insecure {
		current, err := s.legacy.Load()
		return current, true, err
	}
	credentials, err := s.credentialStore()
	if err != nil {
		return Session{}, false, err
	}
	credential, err := credentials.Load()
	if err != nil {
		return Session{}, false, err
	}
	return Session{
		Project:      meta.Project,
		UID:          credential.AccountID,
		Email:        credential.AccountName,
		IDToken:      credential.AccessToken,
		RefreshToken: credential.RefreshToken,
		ExpiresAt:    credential.Expiry,
		CurrentSpace: meta.CurrentSpace,
		Issuer:       credential.Issuer,
		ClientID:     credential.ClientID,
		Scopes:       append([]string(nil), credential.Scopes...),
		TokenType:    credential.TokenType,
	}, false, nil
}

// InsecureStore is an explicit headless fallback. It records the selection in
// non-secret metadata so subsequent token sources consistently use the same
// 0600 store until a normal secure login replaces it.
type InsecureStore struct {
	legacy       *Store
	metadataPath string
}

func NewInsecureStore(legacyPath, metadataPath string) *InsecureStore {
	return &InsecureStore{legacy: NewStore(legacyPath), metadataPath: metadataPath}
}

func (s *InsecureStore) Save(value Session) error {
	lock, err := lockSession(s.legacy.path)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Unlock() }()
	if err := s.legacy.Save(value); err != nil {
		return err
	}
	data, err := jsonMarshalFn(metadata{Project: value.Project, CurrentSpace: value.CurrentSpace, Insecure: true})
	if err != nil {
		return err
	}
	return atomicWriteFile(s.metadataPath, data, 0o600)
}

func (s *InsecureStore) Load() (Session, error) { return s.legacy.Load() }

func (s *InsecureStore) Clear() error {
	lock, err := lockSession(s.legacy.path)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Unlock() }()
	return s.clear()
}

func (s *InsecureStore) clear() error {
	if err := s.legacy.Clear(); err != nil {
		return err
	}
	err := removeFileFn(s.metadataPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Clear removes keyring, migration copy, and non-secret metadata. Local data
// remains intact if the keyring delete itself fails.
func (s *SecureStore) Clear() error {
	lock, err := lockSession(s.legacy.path)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Unlock() }()
	meta, err := loadMetadata(s.metadataPath)
	if err != nil {
		return err
	}
	return s.clear(meta.Insecure)
}

func (s *SecureStore) clear(insecure bool) error {
	if insecure {
		return s.clearPlaintextSession()
	}
	credentials, err := s.credentialStore()
	if err != nil {
		return err
	}
	if err := credentials.Delete(); err != nil {
		return err
	}
	return s.clearPlaintextSession()
}

func (s *SecureStore) clearPlaintextSession() error {
	if err := s.legacy.Clear(); err != nil {
		return err
	}
	err := removeFileFn(s.metadataPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// DeviceAuthStore adapts the normal session location into deviceauth's
// credential contract. A device login therefore persists its Firebase session
// once, through the same secure or explicit insecure store used by every CLI
// command.
type DeviceAuthStore struct {
	store   SessionStore
	project string
}

func NewDeviceAuthStore(store SessionStore, project string) *DeviceAuthStore {
	return &DeviceAuthStore{store: store, project: project}
}

func (s *DeviceAuthStore) Save(credential deviceauth.Credential) error {
	if s == nil || s.store == nil {
		return errors.New("device auth session store is required")
	}
	current, err := s.store.Load()
	if err != nil && !errors.Is(err, ErrNoSession) {
		return err
	}
	return s.store.Save(Session{
		Project:      s.project,
		UID:          credential.AccountID,
		Email:        credential.AccountName,
		IDToken:      credential.AccessToken,
		RefreshToken: credential.RefreshToken,
		ExpiresAt:    credential.Expiry,
		CurrentSpace: current.CurrentSpace,
		Issuer:       credential.Issuer,
		ClientID:     credential.ClientID,
		Scopes:       append([]string(nil), credential.Scopes...),
		TokenType:    credential.TokenType,
	})
}

func (s *DeviceAuthStore) Load() (deviceauth.Credential, error) {
	if s == nil || s.store == nil {
		return deviceauth.Credential{}, errors.New("device auth session store is required")
	}
	value, err := s.store.Load()
	if errors.Is(err, ErrNoSession) {
		return deviceauth.Credential{}, deviceauth.ErrCredentialNotFound
	}
	if err != nil {
		return deviceauth.Credential{}, err
	}
	// A password/login migration has no OAuth issuer binding. Treat it as no
	// device credential so it cannot block an interactive replacement.
	if value.Issuer == "" || value.ClientID == "" {
		return deviceauth.Credential{}, deviceauth.ErrCredentialNotFound
	}
	return deviceauth.Credential{
		AccessToken: value.IDToken, RefreshToken: value.RefreshToken, Expiry: value.ExpiresAt,
		AccountID: value.UID, AccountName: value.Email, Issuer: value.Issuer,
		ClientID: value.ClientID, Scopes: append([]string(nil), value.Scopes...), TokenType: value.TokenType,
	}, nil
}

func (s *DeviceAuthStore) Delete() error {
	if s == nil || s.store == nil {
		return errors.New("device auth session store is required")
	}
	return s.store.Clear()
}

// jsonMarshalFn is a test seam over json.Marshal, shared by InsecureStore.Save
// and saveMetadata (both marshal the always-marshalable metadata struct, so
// an error here is otherwise unreachable).
var jsonMarshalFn = func(v any) ([]byte, error) {
	return jsonv2.Marshal(v, jsonv1.DefaultOptionsV1())
}

func (s *SecureStore) saveMetadata(meta metadata) (replaced bool, err error) {
	if s.metadataPath == "" {
		return false, errors.New("secure session metadata path is required")
	}
	data, err := jsonMarshalFn(meta)
	if err != nil {
		return false, err
	}
	return atomicReplaceFile(s.metadataPath, data, 0o600)
}

// The following package-level vars are test seams over the individual OS
// calls made by atomicWriteFile. Each defaults to the real stdlib behavior;
// tests swap one at a time to force an otherwise hard-to-reach error branch,
// then restore it with t.Cleanup. Production behavior is unchanged.
var (
	mkdirAllFn   = os.MkdirAll
	createTempFn = os.CreateTemp
	chmodFileFn  = func(f *os.File, mode os.FileMode) error { return f.Chmod(mode) }
	writeFileFn  = func(f *os.File, data []byte) (int, error) { return f.Write(data) }
	syncFileFn   = func(f *os.File) error { return f.Sync() }
	closeFileFn  = func(f *os.File) error { return f.Close() }
	renameFileFn = os.Rename
	chmodPathFn  = os.Chmod
	openDirFn    = os.Open
	syncDirFn    = func(f *os.File) error { return f.Sync() }
	closeDirFn   = func(f *os.File) error { return f.Close() }
)

func atomicWriteFile(path string, data []byte, mode os.FileMode) error {
	_, err := atomicReplaceFile(path, data, mode)
	return err
}

// atomicReplaceFile reports whether the new file is visible even if a later
// filesystem operation fails.
func atomicReplaceFile(path string, data []byte, mode os.FileMode) (replaced bool, err error) {
	parent := filepath.Dir(path)
	if err := mkdirAllFn(parent, 0o700); err != nil {
		return false, err
	}
	temp, err := createTempFn(parent, ".session-*")
	if err != nil {
		return false, err
	}
	tempPath := temp.Name()
	defer func() { _ = os.Remove(tempPath) }()
	if err := chmodFileFn(temp, mode); err != nil {
		_ = temp.Close()
		return false, err
	}
	if _, err := writeFileFn(temp, data); err != nil {
		_ = temp.Close()
		return false, err
	}
	if err := syncFileFn(temp); err != nil {
		_ = temp.Close()
		return false, err
	}
	if err := closeFileFn(temp); err != nil {
		return false, err
	}
	if err := renameFileFn(tempPath, path); err != nil {
		return false, err
	}
	if err := chmodPathFn(path, mode); err != nil {
		return true, err
	}
	dir, err := openDirFn(parent)
	if err != nil {
		return true, err
	}
	if err := syncDirFn(dir); err != nil {
		_ = dir.Close()
		return true, err
	}
	return true, closeDirFn(dir)
}

func loadMetadata(path string) (metadata, error) {
	if path == "" {
		return metadata{}, errors.New("secure session metadata path is required")
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return metadata{}, nil
	}
	if err != nil {
		return metadata{}, err
	}
	var meta metadata
	if err := jsonv2.Unmarshal(data, &meta, jsonv1.DefaultOptionsV1()); err != nil {
		return metadata{}, err
	}
	return meta, nil
}
