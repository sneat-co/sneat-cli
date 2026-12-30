package tokensrc

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/sneat-co/sneat-cli/internal/session"
	"github.com/sneat-co/sneat-cli/internal/sneatauth"
	"github.com/strongo/deviceauth"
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
	for name, change := range map[string]func(*session.Session){
		"uid":     func(s *session.Session) { s.UID = "other" },
		"project": func(s *session.Session) { s.Project = "other" },
		"issuer":  func(s *session.Session) { s.Issuer = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			store := &fakeStore{sess: original}
			src := New(t.Context(), BindAccount(store), nil, func() time.Time { return now })
			if _, err := src.Token(); err != nil {
				t.Fatal(err)
			}
			change(&store.sess)
			if tok, err := src.Token(); !errors.Is(err, ErrAccountChanged) || tok != nil {
				t.Fatalf("changed identity should fail before returning a token: %v", err)
			}
		})
	}
}

type refreshFunc func(context.Context, string) (sneatauth.Result, error)

func (f refreshFunc) Refresh(ctx context.Context, token string) (sneatauth.Result, error) {
	return f(ctx, token)
}

type memoryKeyring struct{ value deviceauth.Credential }

func (k *memoryKeyring) Save(value deviceauth.Credential) error {
	k.value = value
	return nil
}

func (k *memoryKeyring) Load() (deviceauth.Credential, error) {
	if k.value.AccessToken == "" {
		return deviceauth.Credential{}, deviceauth.ErrCredentialNotFound
	}
	return k.value, nil
}

func (k *memoryKeyring) Delete() error {
	k.value = deviceauth.Credential{}
	return nil
}

func TestBoundRefreshValidatesReturnedUID(t *testing.T) {
	for _, responseUID := range []string{"first", "different", ""} {
		t.Run("uid="+responseUID, func(t *testing.T) {
			dir := t.TempDir()
			store := session.NewSecureStore(&memoryKeyring{}, filepath.Join(dir, "session.json"), filepath.Join(dir, "metadata.json"))
			original := session.Session{UID: "first", IDToken: "original", ExpiresAt: at(-time.Minute)}
			if err := store.Save(original); err != nil {
				t.Fatal(err)
			}
			ref := &fakeRefresher{res: sneatauth.Result{UID: responseUID, IDToken: "renewed", ExpiresIn: time.Hour}}
			src := New(t.Context(), BindAccount(store), ref, func() time.Time { return now })
			token, err := src.Token()
			want := "original"
			if responseUID == original.UID {
				if err != nil || token == nil || token.AccessToken != "renewed" {
					t.Fatalf("expected renewed token for the same account, got %v", err)
				}
				want = "renewed"
			} else if !errors.Is(err, ErrAccountChanged) || token != nil {
				t.Fatalf("expected reconnect for invalid identity, got %v", err)
			} else {
				ref.res.UID = original.UID
				if token, err := src.Token(); token != nil || !errors.Is(err, ErrAccountChanged) {
					t.Fatalf("the connection should still require a reconnect, got %v", err)
				}
			}
			if saved, err := store.Load(); err != nil || saved.IDToken != want {
				t.Fatalf("unexpected stored session after refresh, got %v", err)
			}
		})
	}
}

func TestBoundRefreshRequiresConditionalSessionWrites(t *testing.T) {
	store := &fakeStore{sess: session.Session{UID: "first", ExpiresAt: at(-time.Minute)}}
	ref := &fakeRefresher{res: sneatauth.Result{UID: "first", IDToken: "renewed", ExpiresIn: time.Hour}}
	src := New(t.Context(), BindAccount(store), ref, func() time.Time { return now })
	if tok, err := src.Token(); tok != nil || err == nil || store.saved != nil {
		t.Fatalf("a store without conditional writes must not return or save refreshed credentials, got %v", err)
	}
}

func TestBoundRefreshDoesNotReplaceNewLoginOrLogout(t *testing.T) {
	for _, action := range []struct {
		name        string
		insecure    bool
		changeUID   bool
		removeLogin bool
	}{
		{name: "switch_keyring_account", changeUID: true},
		{name: "switch_plaintext_account", insecure: true, changeUID: true},
		{name: "sign_in_again"},
		{name: "sign_out_of_keyring", removeLogin: true},
		{name: "sign_out_of_plaintext", insecure: true, removeLogin: true},
	} {
		t.Run(action.name, func(t *testing.T) {
			dir := t.TempDir()
			legacyPath := filepath.Join(dir, "session.json")
			metaPath := filepath.Join(dir, "session-metadata.json")
			keyring := &memoryKeyring{}
			reader := session.NewSecureStore(keyring, legacyPath, metaPath)
			var writer session.SessionStore = session.NewSecureStore(keyring, legacyPath, metaPath)
			if action.insecure {
				writer = session.NewInsecureStore(legacyPath, metaPath)
			}
			old := session.Session{
				UID: "first", Project: "project", IDToken: "first-token",
				RefreshToken: "first-refresh", ExpiresAt: at(-time.Minute),
			}
			if err := writer.Save(old); err != nil {
				t.Fatal(err)
			}
			started := make(chan struct{})
			done := make(chan struct{})
			ref := refreshFunc(func(ctx context.Context, refreshToken string) (sneatauth.Result, error) {
				close(started)
				select {
				case <-ctx.Done():
					return sneatauth.Result{}, ctx.Err()
				case <-done:
					if refreshToken != old.RefreshToken {
						t.Errorf("refresh was not started for the initial session")
					}
					return sneatauth.Result{UID: old.UID, IDToken: "renewed", RefreshToken: "rotated", ExpiresIn: time.Hour}, nil
				}
			})
			current := old
			current.IDToken = "new-login-token"
			current.RefreshToken = "new-login-refresh"
			current.ExpiresAt = at(time.Hour)
			if action.changeUID {
				current.UID = "second"
			}
			src := New(t.Context(), BindAccount(reader), ref, func() time.Time { return now })
			finished := make(chan error, 1)
			go func() {
				token, err := src.Token()
				if token != nil {
					t.Error("returned a token from the replaced or removed session")
				}
				finished <- err
			}()
			select {
			case <-started:
			case err := <-finished:
				t.Fatalf("token request returned before starting its refresh: %v", err)
			}
			var writeErr error
			if action.removeLogin {
				writeErr = writer.Clear()
			} else {
				writeErr = writer.Save(current)
			}
			close(done)
			if err := <-finished; !errors.Is(err, ErrAccountChanged) {
				t.Errorf("expected reconnect after concurrent session change, got %v", err)
			}
			if writeErr != nil {
				t.Fatal(writeErr)
			}
			saved, err := reader.Load()
			if action.removeLogin {
				if !errors.Is(err, session.ErrNoSession) {
					t.Fatalf("logout should leave no session, got %v", err)
				}
			} else if err != nil || saved.UID != current.UID || saved.IDToken != current.IDToken || saved.RefreshToken != current.RefreshToken {
				t.Fatal("the newer sign-in did not survive the refresh")
			}
			if token, err := src.Token(); token != nil || !errors.Is(err, ErrAccountChanged) {
				t.Errorf("the original connection should still require a reconnect, got %v", err)
			}
		})
	}
}

func TestOrdinaryRefreshDoesNotReplaceNewLoginOrLogout(t *testing.T) {
	for _, action := range []string{"sign in", "sign out"} {
		t.Run(action, func(t *testing.T) {
			dir := t.TempDir()
			store := session.NewSecureStore(&memoryKeyring{}, filepath.Join(dir, "session.json"), filepath.Join(dir, "metadata.json"))
			original := session.Session{UID: "first", IDToken: "old-token", ExpiresAt: at(-time.Minute)}
			replacement := session.Session{UID: "second", IDToken: "new-login", ExpiresAt: at(time.Hour)}
			if err := store.Save(original); err != nil {
				t.Fatal(err)
			}
			ref := refreshFunc(func(context.Context, string) (sneatauth.Result, error) {
				if action == "sign out" {
					if err := store.Clear(); err != nil {
						t.Fatal(err)
					}
				} else if err := store.Save(replacement); err != nil {
					t.Fatal(err)
				}
				return sneatauth.Result{UID: original.UID, IDToken: "renewed", ExpiresIn: time.Hour}, nil
			})
			source := New(t.Context(), store, ref, func() time.Time { return now })
			if token, err := source.Token(); token != nil || !errors.Is(err, session.ErrSessionChanged) {
				t.Errorf("stale refresh should fail, got %v", err)
			}
			saved, err := store.Load()
			if action == "sign out" {
				if !errors.Is(err, session.ErrNoSession) {
					t.Fatalf("ordinary refresh restored a signed-out session: %v", err)
				}
			} else if err != nil || saved.UID != replacement.UID || saved.IDToken != replacement.IDToken {
				t.Fatalf("ordinary refresh replaced the new sign-in: %v", err)
			}
		})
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
