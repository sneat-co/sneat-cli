// Package tokensrc adapts the stored session into an oauth2.TokenSource that
// yields the Firebase ID token and refreshes it when near expiry.
package tokensrc

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/sneat-co/sneat-cli/internal/session"
	"github.com/sneat-co/sneat-cli/internal/sneatauth"
	"golang.org/x/oauth2"
)

// refreshSkew is how far before expiry a refresh is triggered.
const refreshSkew = time.Minute

// SessionStore is the subset of session.Store this package needs.
type SessionStore interface {
	Load() (session.Session, error)
	Save(session.Session) error
}

// ErrAccountChanged means that the store now holds a different sign-in.
var ErrAccountChanged = errors.New("the signed-in account changed")

type accountIdentity struct{ uid, project, issuer string }

type accountStore struct {
	SessionStore
	once     sync.Once
	identity accountIdentity
}

// BindAccount limits a connection to the first account used to obtain a token.
// It verifies the same session the token source will use for the request.
func BindAccount(store SessionStore) SessionStore { return &accountStore{SessionStore: store} }

func (s *accountStore) Load() (session.Session, error) {
	sess, err := s.SessionStore.Load()
	if err != nil {
		return session.Session{}, err
	}
	if sess.UID == "" {
		return session.Session{}, session.ErrNoSession
	}
	identity := accountIdentity{uid: sess.UID, project: sess.Project, issuer: sess.Issuer}
	s.once.Do(func() { s.identity = identity })
	if identity != s.identity {
		return session.Session{}, ErrAccountChanged
	}
	return sess, nil
}

// Refresher exchanges a refresh token for a fresh ID token.
type Refresher interface {
	Refresh(ctx context.Context, refreshToken string) (sneatauth.Result, error)
}

// Source implements oauth2.TokenSource backed by the persisted session.
type Source struct {
	ctx   context.Context
	store SessionStore
	auth  Refresher
	now   func() time.Time
}

// New builds a Source. now defaults to time.Now when nil.
func New(ctx context.Context, store SessionStore, auth Refresher, now func() time.Time) *Source {
	if now == nil {
		now = time.Now
	}
	return &Source{ctx: ctx, store: store, auth: auth, now: now}
}

// RefreshError is returned when the sign-in could not be renewed. It says
// nothing about whether the sign-in is still good.
type RefreshError struct{ Err error }

func (e *RefreshError) Error() string { return e.Err.Error() }

// Unwrap returns the reason.
func (e *RefreshError) Unwrap() error { return e.Err }

// Token returns the current ID token, refreshing it first if near expiry.
func (s *Source) Token() (*oauth2.Token, error) { return s.TokenContext(s.ctx) }

// TokenContext is Token with a context that ends the refresh.
func (s *Source) TokenContext(ctx context.Context) (*oauth2.Token, error) {
	sess, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	if s.now().After(sess.ExpiresAt.Add(-refreshSkew)) {
		res, err := s.auth.Refresh(ctx, sess.RefreshToken)
		if err != nil {
			return nil, &RefreshError{Err: err}
		}
		sess.IDToken = res.IDToken
		if res.RefreshToken != "" {
			sess.RefreshToken = res.RefreshToken
		}
		sess.ExpiresAt = s.now().Add(res.ExpiresIn)
		if err := s.store.Save(sess); err != nil {
			return nil, err
		}
	}
	return &oauth2.Token{AccessToken: sess.IDToken, Expiry: sess.ExpiresAt}, nil
}

// StaticTokenEnv names the environment variable that, when set, replaces the
// session-backed token with a fixed bearer token. It exists for local
// end-to-end tests against a development server (e.g. `dev:<uid>` tokens
// accepted by sneat-go's sneat-local-server); production tokens are never
// passed this way.
const StaticTokenEnv = "SNEAT_API_TOKEN"

// Static is an oauth2.TokenSource that always yields the same bearer token.
type Static struct{ token string }

// NewStatic builds a Static source.
func NewStatic(token string) *Static { return &Static{token: token} }

// Token returns the fixed token.
func (s *Static) Token() (*oauth2.Token, error) {
	return &oauth2.Token{AccessToken: s.token}, nil
}

// FromEnvOrSession returns a Static source when getenv(StaticTokenEnv) is
// non-empty, otherwise the session-backed Source.
func FromEnvOrSession(getenv func(string) string, ctx context.Context, store SessionStore, auth Refresher, now func() time.Time) oauth2.TokenSource {
	if getenv != nil {
		if tok := getenv(StaticTokenEnv); tok != "" {
			return NewStatic(tok)
		}
	}
	return New(ctx, store, auth, now)
}

// contextSource is a source that can stop when a context ends.
type contextSource interface {
	TokenContext(ctx context.Context) (*oauth2.Token, error)
}

// Shared lets several calls use one source at the same time. Only one of them
// refreshes and saves the session. The others wait for it, each only as long as
// its own context allows.
type Shared struct {
	turn   chan struct{} // holds one value while a call uses the source
	source oauth2.TokenSource
}

// NewShared wraps source.
func NewShared(source oauth2.TokenSource) *Shared {
	return &Shared{turn: make(chan struct{}, 1), source: source}
}

// Token returns the token of the wrapped source.
func (s *Shared) Token() (*oauth2.Token, error) { return s.TokenContext(context.Background()) }

// TokenContext returns the token of the wrapped source, or the error of ctx.
func (s *Shared) TokenContext(ctx context.Context) (*oauth2.Token, error) {
	select {
	case s.turn <- struct{}{}:
		defer func() { <-s.turn }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if source, ok := s.source.(contextSource); ok {
		return source.TokenContext(ctx)
	}
	return s.source.Token()
}
