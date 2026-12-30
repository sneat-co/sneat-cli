package deviceflow

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/sneat-co/sneat-cli/internal/session"
	"github.com/sneat-co/sneat-cli/internal/sneatauth"
)

func TestLogoutLeavesAConcurrentLoginIntact(t *testing.T) {
	for _, step := range []string{"before revocation", "during revocation", "during refresh"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			store := session.NewInsecureStore(filepath.Join(dir, "session.json"), filepath.Join(dir, "metadata.json"))
			replacement := session.Session{UID: "second-user", IDToken: "second-user-token"}
			replaceLogin := func() {
				t.Helper()
				if err := store.Save(replacement); err != nil {
					t.Error(err)
				}
			}
			revoked := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				revoked <- r.FormValue("token")
				if step == "during revocation" {
					replaceLogin()
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer server.Close()
			original := session.Session{
				UID: "first-user", IDToken: "first-user-token", RefreshToken: "original-refresh",
				Issuer: server.URL, ClientID: ClientID, ExpiresAt: time.Now().Add(time.Hour),
			}
			if step == "during refresh" {
				original.ExpiresAt = time.Now().Add(-time.Hour)
			}
			if err := store.Save(original); err != nil {
				t.Fatal(err)
			}
			flow, err := New(Options{
				Issuer: server.URL, HTTPClient: server.Client(), Store: store,
				Exchange: exchangeFunc(func(context.Context, string) (sneatauth.Result, error) {
					t.Fatal("logout attempted a login")
					return sneatauth.Result{}, nil
				}),
				Refresh: refreshFunc(func(context.Context, string) (sneatauth.Result, error) {
					replaceLogin()
					return sneatauth.Result{UID: original.UID, IDToken: "renewed", ExpiresIn: time.Hour}, nil
				}),
			})
			if err != nil {
				t.Fatal(err)
			}
			if step == "before revocation" {
				replaceLogin()
			}
			if err := flow.Logout(t.Context(), original); !errors.Is(err, session.ErrSessionChanged) {
				t.Fatalf("expected the newer sign-in to stop local logout: %v", err)
			}
			var revokeToken string
			select {
			case revokeToken = <-revoked:
			default:
			}
			if step == "during refresh" {
				if revokeToken != "" {
					t.Fatal("logout revoked credentials after discovering the sign-in had changed")
				}
			} else if revokeToken != original.IDToken {
				t.Fatal("logout revoked credentials from a different sign-in")
			}
			current, err := store.Load()
			if err != nil || current.UID != replacement.UID || current.IDToken != replacement.IDToken {
				t.Fatalf("newer sign-in was overwritten or deleted: %v", err)
			}
		})
	}
}
