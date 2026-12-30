package tokensrc

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/sneat-cli/internal/session"
	"github.com/sneat-co/sneat-cli/internal/sneatauth"
	"golang.org/x/oauth2"
)

type fakeStore struct {
	sess    session.Session
	saved   *session.Session
	err     error
	saveErr error
}

func (f *fakeStore) Load() (session.Session, error) { return f.sess, f.err }
func (f *fakeStore) Save(s session.Session) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	f.saved = &s
	return nil
}

type fakeRefresher struct {
	res    sneatauth.Result
	err    error
	called bool
}

func (f *fakeRefresher) Refresh(context.Context, string) (sneatauth.Result, error) {
	f.called = true
	return f.res, f.err
}

var now = time.Unix(10000, 0)

func at(offset time.Duration) time.Time { return now.Add(offset) }

func TestToken_FreshReturnedWithoutRefresh(t *testing.T) {
	store := &fakeStore{sess: session.Session{IDToken: "idt", ExpiresAt: at(time.Hour)}}
	ref := &fakeRefresher{}
	src := New(context.Background(), store, ref, func() time.Time { return now })

	tok, err := src.Token()
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if tok.AccessToken != "idt" {
		t.Fatalf("token = %q", tok.AccessToken)
	}
	if ref.called {
		t.Fatalf("refresh should not be called for a fresh token")
	}
}

func TestToken_RefreshesWhenNearExpiry(t *testing.T) {
	store := &fakeStore{sess: session.Session{IDToken: "old", RefreshToken: "rft", ExpiresAt: at(30 * time.Second)}}
	ref := &fakeRefresher{res: sneatauth.Result{IDToken: "new", RefreshToken: "rft2", ExpiresIn: time.Hour}}
	src := New(context.Background(), store, ref, func() time.Time { return now })

	tok, err := src.Token()
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if !ref.called {
		t.Fatalf("expected refresh")
	}
	if tok.AccessToken != "new" {
		t.Fatalf("token = %q, want new", tok.AccessToken)
	}
	if store.saved == nil || store.saved.IDToken != "new" || store.saved.RefreshToken != "rft2" {
		t.Fatalf("refreshed session not saved: %+v", store.saved)
	}
	if !store.saved.ExpiresAt.Equal(at(time.Hour)) {
		t.Fatalf("expiresAt = %v", store.saved.ExpiresAt)
	}
}

func TestToken_LoadError(t *testing.T) {
	src := New(context.Background(), &fakeStore{err: session.ErrNoSession}, &fakeRefresher{}, func() time.Time { return now })
	if _, err := src.Token(); !errors.Is(err, session.ErrNoSession) {
		t.Fatalf("err = %v, want ErrNoSession", err)
	}
}

func TestBindAccountKeepsCurrentCredentialsForTheFirstIdentity(t *testing.T) {
	store := &fakeStore{err: session.ErrNoSession}
	src := New(context.Background(), BindAccount(store), nil, func() time.Time { return now })
	if _, err := src.Token(); !errors.Is(err, session.ErrNoSession) {
		t.Fatalf("initial signed-out load: %v", err)
	}
	store.err = nil
	if _, err := src.Token(); !errors.Is(err, session.ErrNoSession) {
		t.Fatalf("missing account identity: %v", err)
	}
	store.sess = session.Session{UID: "user", Project: "project", Issuer: "issuer", IDToken: "first-token", ExpiresAt: at(time.Hour)}
	for _, value := range []string{"first-token", "renewed-token"} {
		store.sess.IDToken = value
		if tok, err := src.Token(); err != nil || tok.AccessToken != value {
			t.Fatalf("same account should continue with its current token: %v", err)
		}
	}
	original := store.sess
	for _, field := range []*string{&store.sess.UID, &store.sess.Project, &store.sess.Issuer} {
		*field = "changed"
		if tok, err := src.Token(); !errors.Is(err, ErrAccountChanged) || tok != nil {
			t.Fatalf("changed identity should fail before returning a token: %v", err)
		}
		store.sess = original
	}
}

func TestToken_RefreshError(t *testing.T) {
	store := &fakeStore{sess: session.Session{ExpiresAt: at(-time.Hour)}}
	ref := &fakeRefresher{err: errors.New("boom")}
	src := New(context.Background(), store, ref, func() time.Time { return now })
	if _, err := src.Token(); err == nil {
		t.Fatalf("expected refresh error")
	}
}

func TestToken_SaveErrorAfterRefresh(t *testing.T) {
	store := &fakeStore{sess: session.Session{ExpiresAt: at(-time.Hour)}, saveErr: errors.New("save boom")}
	ref := &fakeRefresher{res: sneatauth.Result{IDToken: "new", ExpiresIn: time.Hour}}
	src := New(context.Background(), store, ref, func() time.Time { return now })
	if _, err := src.Token(); err == nil || err.Error() != "save boom" {
		t.Fatalf("err = %v, want save boom", err)
	}
}

type tokenFunc func() (*oauth2.Token, error)

func (f tokenFunc) Token() (*oauth2.Token, error) { return f() }

// TestShared checks that calls at the same time do not reach the source at the
// same time. The race detector finds it if they do.
func TestShared(t *testing.T) {
	n := 0
	shared := NewShared(tokenFunc(func() (*oauth2.Token, error) {
		n++
		return &oauth2.Token{AccessToken: "t"}, nil
	}))
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if tok, err := shared.Token(); err != nil || tok.AccessToken != "t" {
				t.Error(tok, err)
			}
		})
	}
	wg.Wait()
	if n != 10 {
		t.Errorf("asked %d times", n)
	}
}

// hangingRefresher never gets an answer.
type hangingRefresher struct{ asked chan struct{} }

func (r hangingRefresher) Refresh(ctx context.Context, _ string) (sneatauth.Result, error) {
	r.asked <- struct{}{}
	<-ctx.Done()
	return sneatauth.Result{}, ctx.Err()
}

// While one call waits for the token service, others can still give up, and
// the first one can as well.
func TestShared_Cancel(t *testing.T) {
	hanging := hangingRefresher{make(chan struct{}, 2)}
	store := &fakeStore{sess: session.Session{RefreshToken: "rft", ExpiresAt: at(-time.Hour)}}
	shared := NewShared(New(context.Background(), store, hanging, func() time.Time { return now }))

	first, stopFirst := context.WithCancel(t.Context())
	firstEnded := make(chan error, 1)
	go func() { _, err := shared.TokenContext(first); firstEnded <- err }()
	<-hanging.asked

	second, stopSecond := context.WithCancel(t.Context())
	stopSecond()
	if _, err := shared.TokenContext(second); !errors.Is(err, context.Canceled) {
		t.Errorf("the waiting call: %v", err)
	}
	stopFirst()
	err := <-firstEnded
	if _, ok := errors.AsType[*RefreshError](err); !ok || !errors.Is(err, context.Canceled) || err.Error() != context.Canceled.Error() {
		t.Errorf("the refreshing call: %#v", err)
	}
	// The way is free again.
	if _, err = shared.TokenContext(second); err == nil {
		t.Error("no error")
	}
}
