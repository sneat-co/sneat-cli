package deviceflow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/sneat-cli/internal/session"
	"github.com/sneat-co/sneat-cli/internal/sneatauth"
)

type exchangeFunc func(context.Context, string) (sneatauth.Result, error)

func (f exchangeFunc) SignInWithCustomToken(ctx context.Context, token string) (sneatauth.Result, error) {
	return f(ctx, token)
}

type refreshFunc func(context.Context, string) (sneatauth.Result, error)

func (f refreshFunc) Refresh(ctx context.Context, token string) (sneatauth.Result, error) {
	return f(ctx, token)
}

type memoryStore struct {
	value session.Session
	has   bool
}

func (s *memoryStore) Save(value session.Session) error { s.value, s.has = value, true; return nil }
func (s *memoryStore) Load() (session.Session, error) {
	if !s.has {
		return session.Session{}, session.ErrNoSession
	}
	return s.value, nil
}
func (s *memoryStore) Clear() error { s.value, s.has = session.Session{}, false; return nil }

func TestRun_ExchangesAndValidatesAudience(t *testing.T) {
	var gotFirebaseToken string
	store := &memoryStore{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth/device/code":
			if got := r.FormValue("client_id"); got != ClientID {
				t.Errorf("client_id = %q", got)
			}
			if got := r.FormValue("scope"); got != strings.Join(Scopes, " ") {
				t.Errorf("scope = %q", got)
			}
			_, _ = io.WriteString(w, `{"device_code":"device","user_code":"ABCD-EFGH","verification_uri":"https://verify.example/device","expires_in":300,"interval":1}`)
		case "/oauth/token":
			_, _ = io.WriteString(w, `{"access_token":"custom-token","token_type":"urn:ietf:params:oauth:token-type:firebase-custom-token","expires_in":300}`)
		case "/oauth/userinfo":
			if got := r.Header.Get("Authorization"); got != "Bearer firebase-id" {
				t.Errorf("Authorization = %q", got)
			}
			_, _ = io.WriteString(w, `{"sub":"user-1","aud":"sneat-cli","scope":"openid profile sneat:spaces:read sneat:spaces:write"}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer server.Close()

	flow, err := New(Options{
		Issuer:      server.URL,
		HTTPClient:  server.Client(),
		OpenBrowser: func(string) error { return nil },
		Exchange: exchangeFunc(func(_ context.Context, token string) (sneatauth.Result, error) {
			gotFirebaseToken = token
			return sneatauth.Result{IDToken: "firebase-id", RefreshToken: "firebase-refresh", ExpiresIn: time.Hour}, nil
		}),
		Store: store, Project: "sneat-eur3-1",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	var output, errorOutput bytes.Buffer
	result, err := flow.Run(context.Background(), &output, &errorOutput)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if gotFirebaseToken != "custom-token" || result.RefreshToken != "firebase-refresh" {
		t.Fatalf("unexpected exchange result: token=%q result=%+v", gotFirebaseToken, result)
	}
	if result.UID != "user-1" || store.value.UID != "user-1" || store.value.Email != "" {
		t.Fatal("expected the verified subject to identify the session without a cached email")
	}
	if strings.Contains(output.String(), "custom-token") || strings.Contains(errorOutput.String(), "custom-token") {
		t.Fatalf("custom token leaked to output")
	}
}

func TestRun_BrowserFailureIsManualFallback(t *testing.T) {
	server := newDeviceServer(t, ClientID)
	defer server.Close()
	flow, err := New(Options{
		Issuer:      server.URL,
		HTTPClient:  server.Client(),
		OpenBrowser: func(string) error { return errors.New("no browser") },
		Exchange: exchangeFunc(func(context.Context, string) (sneatauth.Result, error) {
			return sneatauth.Result{IDToken: "firebase-id", UID: "user-1"}, nil
		}),
		Store: &memoryStore{}, Project: "sneat-eur3-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	var output, errorOutput bytes.Buffer
	if _, err := flow.Run(context.Background(), &output, &errorOutput); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(output.String(), "ABCD-EFGH") || !strings.Contains(errorOutput.String(), "Continue with the URL above") {
		t.Fatalf("manual fallback was not printed: out=%q err=%q", output.String(), errorOutput.String())
	}
}

func TestRun_RejectsWrongAudience(t *testing.T) {
	server := newDeviceServer(t, "datatug-cli")
	defer server.Close()
	flow, err := New(Options{Issuer: server.URL, HTTPClient: server.Client(), Exchange: exchangeFunc(func(context.Context, string) (sneatauth.Result, error) {
		return sneatauth.Result{IDToken: "firebase-id", UID: "user-1"}, nil
	}), Store: &memoryStore{}, Project: "sneat-eur3-1"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = flow.Run(context.Background(), io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "audience") {
		t.Fatalf("Run error = %v, want audience rejection", err)
	}
}

func TestRun_SecondLoginRetainsScopedCredential(t *testing.T) {
	store := &memoryStore{}
	server := newDeviceServer(t, ClientID)
	defer server.Close()
	flow, err := New(Options{Issuer: server.URL, HTTPClient: server.Client(), Exchange: exchangeFunc(func(context.Context, string) (sneatauth.Result, error) {
		return sneatauth.Result{IDToken: "firebase-id", RefreshToken: "refresh", UID: "user-1", ExpiresIn: time.Hour}, nil
	}), Store: store, Project: "sneat-eur3-1"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := flow.Run(context.Background(), io.Discard, io.Discard); err != nil {
			t.Fatalf("login %d failed: %v", i+1, err)
		}
	}
	if store.value.ClientID != ClientID || len(store.value.Scopes) != len(Scopes) {
		t.Fatalf("stored binding lost: %+v", store.value)
	}
}

func TestLogout_RemoteFailureRetainsSelectedSession(t *testing.T) {
	store := &memoryStore{}
	var revoke bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth/device/code":
			_, _ = io.WriteString(w, `{"device_code":"device","user_code":"ABCD-EFGH","verification_uri":"https://verify.example/device","expires_in":300,"interval":1}`)
		case "/oauth/token":
			_, _ = io.WriteString(w, `{"access_token":"custom-token","token_type":"urn:ietf:params:oauth:token-type:firebase-custom-token","expires_in":300}`)
		case "/oauth/userinfo":
			_, _ = io.WriteString(w, `{"sub":"user-1","aud":"sneat-cli","scope":"openid profile sneat:spaces:read sneat:spaces:write"}`)
		case "/oauth/revoke":
			revoke = true
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	flow, err := New(Options{Issuer: server.URL, HTTPClient: server.Client(), Exchange: exchangeFunc(func(context.Context, string) (sneatauth.Result, error) {
		return sneatauth.Result{IDToken: "firebase-id", RefreshToken: "refresh", UID: "user-1", ExpiresIn: time.Hour}, nil
	}), Store: store, Project: "sneat-eur3-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := flow.Run(context.Background(), io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := flow.Logout(context.Background(), store.value); err == nil || !revoke {
		t.Fatalf("Logout error=%v revoke=%v", err, revoke)
	}
	if !store.has {
		t.Fatal("remote revoke failure deleted the local session")
	}
}

func TestLogout_RefreshesExpiredSessionBeforeRevocation(t *testing.T) {
	store := &memoryStore{}
	var revoked string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth/device/code":
			_, _ = io.WriteString(w, `{"device_code":"device","user_code":"ABCD-EFGH","verification_uri":"https://verify.example/device","expires_in":300,"interval":1}`)
		case "/oauth/token":
			_, _ = io.WriteString(w, `{"access_token":"custom-token","token_type":"urn:ietf:params:oauth:token-type:firebase-custom-token","expires_in":300}`)
		case "/oauth/userinfo":
			_, _ = io.WriteString(w, `{"sub":"user-1","aud":"sneat-cli","scope":"openid profile sneat:spaces:read sneat:spaces:write"}`)
		case "/oauth/revoke":
			revoked = r.FormValue("token")
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer server.Close()
	flow, err := New(Options{Issuer: server.URL, HTTPClient: server.Client(), Exchange: exchangeFunc(func(context.Context, string) (sneatauth.Result, error) {
		return sneatauth.Result{IDToken: "old-id", RefreshToken: "old-refresh", UID: "user-1", ExpiresIn: time.Hour}, nil
	}), Refresh: refreshFunc(func(_ context.Context, token string) (sneatauth.Result, error) {
		if token != "old-refresh" {
			t.Errorf("refresh token = %q", token)
		}
		return sneatauth.Result{IDToken: "refreshed-id", RefreshToken: "rotated-refresh", ExpiresIn: time.Hour}, nil
	}), Store: store, Project: "sneat-eur3-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := flow.Run(context.Background(), io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	store.value.ExpiresAt = time.Now().Add(-time.Minute)
	if err := flow.Logout(context.Background(), store.value); err != nil {
		t.Fatal(err)
	}
	if revoked != "refreshed-id" || store.has {
		t.Fatalf("revoked=%q local session retained=%v", revoked, store.has)
	}
}

func TestLogout_RefreshFailureRetainsSelectedSession(t *testing.T) {
	store := &memoryStore{}
	server := newDeviceServer(t, ClientID)
	defer server.Close()
	flow, err := New(Options{Issuer: server.URL, HTTPClient: server.Client(), Exchange: exchangeFunc(func(context.Context, string) (sneatauth.Result, error) {
		return sneatauth.Result{IDToken: "old-id", RefreshToken: "old-refresh", UID: "user-1", ExpiresIn: time.Hour}, nil
	}), Refresh: refreshFunc(func(context.Context, string) (sneatauth.Result, error) {
		return sneatauth.Result{}, errors.New("refresh failed")
	}), Store: store, Project: "sneat-eur3-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := flow.Run(context.Background(), io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	store.value.ExpiresAt = time.Now().Add(-time.Minute)
	if err := flow.Logout(context.Background(), store.value); err == nil || !strings.Contains(err.Error(), "refresh failed") {
		t.Fatalf("logout error=%v", err)
	}
	if !store.has {
		t.Fatal("refresh failure deleted the local session")
	}
}

func TestRun_ReplacementRevocationWarning(t *testing.T) {
	store := &memoryStore{}
	var logins int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth/device/code":
			_, _ = io.WriteString(w, `{"device_code":"device","user_code":"ABCD-EFGH","verification_uri":"https://verify.example/device","expires_in":300,"interval":1}`)
		case "/oauth/token":
			logins++
			_, _ = io.WriteString(w, `{"access_token":"custom-token","token_type":"urn:ietf:params:oauth:token-type:firebase-custom-token","expires_in":300}`)
		case "/oauth/userinfo":
			_, _ = io.WriteString(w, `{"sub":"user-1","aud":"sneat-cli","scope":"openid profile sneat:spaces:read sneat:spaces:write"}`)
		case "/oauth/revoke":
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	flow, err := New(Options{Issuer: server.URL, HTTPClient: server.Client(), Exchange: exchangeFunc(func(context.Context, string) (sneatauth.Result, error) {
		return sneatauth.Result{IDToken: fmt.Sprintf("firebase-id-%d", logins), RefreshToken: "refresh", UID: "user-1", ExpiresIn: time.Hour}, nil
	}), Store: store, Project: "sneat-eur3-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := flow.Run(context.Background(), io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	result, err := flow.Run(context.Background(), io.Discard, io.Discard)
	if err != nil || len(result.Warnings) != 1 {
		t.Fatalf("replacement result=%+v err=%v", result, err)
	}
}

func TestDeviceInfo(t *testing.T) {
	info := DeviceInfo("  1.2.3  ")
	if info.ClientVersion != "1.2.3" {
		t.Fatalf("ClientVersion = %q", info.ClientVersion)
	}
	if info.OS == "" || info.Arch == "" {
		t.Fatalf("OS/Arch not populated: %+v", info)
	}
}

func TestNew_MissingExchange(t *testing.T) {
	if _, err := New(Options{Store: &memoryStore{}}); err == nil || !strings.Contains(err.Error(), "custom-token exchanger") {
		t.Fatalf("err = %v", err)
	}
}

func TestNew_MissingStore(t *testing.T) {
	if _, err := New(Options{Exchange: exchangeFunc(func(context.Context, string) (sneatauth.Result, error) { return sneatauth.Result{}, nil })}); err == nil ||
		!strings.Contains(err.Error(), "credential store is required") {
		t.Fatalf("err = %v", err)
	}
}

func TestNew_InvalidIssuer(t *testing.T) {
	_, err := New(Options{
		Issuer:   "not a url",
		Exchange: exchangeFunc(func(context.Context, string) (sneatauth.Result, error) { return sneatauth.Result{}, nil }),
		Store:    &memoryStore{},
	})
	if err == nil {
		t.Fatalf("expected error for invalid issuer")
	}
}

func TestNew_DefaultsIssuerAndHTTPClient(t *testing.T) {
	flow, err := New(Options{
		Exchange: exchangeFunc(func(context.Context, string) (sneatauth.Result, error) { return sneatauth.Result{}, nil }),
		Store:    &memoryStore{},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if flow.options.Issuer != DefaultIssuer {
		t.Fatalf("Issuer = %q, want %q", flow.options.Issuer, DefaultIssuer)
	}
	if flow.options.HTTPClient != http.DefaultClient {
		t.Fatalf("HTTPClient not defaulted")
	}
}

func TestRun_WrongTokenType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth/device/code":
			_, _ = io.WriteString(w, `{"device_code":"device","user_code":"ABCD-EFGH","verification_uri":"https://verify.example/device","expires_in":300,"interval":1}`)
		case "/oauth/token":
			_, _ = io.WriteString(w, `{"access_token":"custom-token","token_type":"Bearer","expires_in":300}`)
		case "/oauth/revoke":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer server.Close()
	flow, err := New(Options{Issuer: server.URL, HTTPClient: server.Client(), Exchange: exchangeFunc(func(context.Context, string) (sneatauth.Result, error) {
		return sneatauth.Result{IDToken: "firebase-id", UID: "user-1"}, nil
	}), Store: &memoryStore{}, Project: "sneat-eur3-1"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = flow.Run(context.Background(), io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "unexpected token type") {
		t.Fatalf("Run error = %v, want unexpected token type", err)
	}
}

func TestRun_ExchangeError(t *testing.T) {
	server := newDeviceServer(t, ClientID)
	defer server.Close()
	flow, err := New(Options{Issuer: server.URL, HTTPClient: server.Client(), Exchange: exchangeFunc(func(context.Context, string) (sneatauth.Result, error) {
		return sneatauth.Result{}, errors.New("exchange failed")
	}), Store: &memoryStore{}, Project: "sneat-eur3-1"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = flow.Run(context.Background(), io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "exchange failed") {
		t.Fatalf("Run error = %v, want exchange failed", err)
	}
}

func TestLogout_NotConfigured(t *testing.T) {
	var nilFlow *Flow
	if err := nilFlow.Logout(context.Background(), session.Session{}); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("err = %v, want not configured", err)
	}
	if err := (&Flow{}).Logout(context.Background(), session.Session{}); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("err = %v, want not configured", err)
	}
}

func TestLogout_NoSession(t *testing.T) {
	server := newDeviceServer(t, ClientID)
	defer server.Close()
	flow, err := New(Options{Issuer: server.URL, HTTPClient: server.Client(), Exchange: exchangeFunc(func(context.Context, string) (sneatauth.Result, error) {
		return sneatauth.Result{}, nil
	}), Store: &memoryStore{}, Project: "sneat-eur3-1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := flow.Logout(context.Background(), session.Session{}); err == nil {
		t.Fatalf("expected error logging out with no stored session")
	}
}

func TestLogout_ExpiredWithoutRefresher(t *testing.T) {
	store := &memoryStore{}
	server := newDeviceServer(t, ClientID)
	defer server.Close()
	flow, err := New(Options{Issuer: server.URL, HTTPClient: server.Client(), Exchange: exchangeFunc(func(context.Context, string) (sneatauth.Result, error) {
		return sneatauth.Result{IDToken: "firebase-id", RefreshToken: "refresh", UID: "user-1", ExpiresIn: time.Hour}, nil
	}), Store: store, Project: "sneat-eur3-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := flow.Run(context.Background(), io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	store.value.ExpiresAt = time.Now().Add(-time.Minute)
	if err := flow.Logout(context.Background(), store.value); err == nil || !strings.Contains(err.Error(), "Firebase session refresher is required") {
		t.Fatalf("err = %v, want refresher required", err)
	}
}

// failOnceStore fails its N-th Save call (1-indexed), used to force the
// "save refreshed Firebase session before logout" error branch, which needs
// the first Save (in Run) to succeed but a later one (in Logout) to fail.
type failOnceStore struct {
	inner  session.SessionStore
	failOn int
	calls  int
}

func (s *failOnceStore) Save(value session.Session) error {
	s.calls++
	if s.calls == s.failOn {
		return errors.New("save boom")
	}
	return s.inner.Save(value)
}
func (s *failOnceStore) Load() (session.Session, error) { return s.inner.Load() }
func (s *failOnceStore) Clear() error                   { return s.inner.Clear() }

func TestLogout_SaveRefreshedSessionFails(t *testing.T) {
	store := &failOnceStore{inner: &memoryStore{}, failOn: 2}
	server := newDeviceServer(t, ClientID)
	defer server.Close()
	flow, err := New(Options{Issuer: server.URL, HTTPClient: server.Client(), Exchange: exchangeFunc(func(context.Context, string) (sneatauth.Result, error) {
		return sneatauth.Result{IDToken: "old-id", RefreshToken: "old-refresh", UID: "user-1", ExpiresIn: time.Hour}, nil
	}), Refresh: refreshFunc(func(context.Context, string) (sneatauth.Result, error) {
		return sneatauth.Result{IDToken: "new-id", RefreshToken: "new-refresh", ExpiresIn: time.Hour}, nil
	}), Store: store, Project: "sneat-eur3-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := flow.Run(context.Background(), io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	store.inner.(*memoryStore).value.ExpiresAt = time.Now().Add(-time.Minute)
	if err := flow.Logout(context.Background(), store.inner.(*memoryStore).value); err == nil || !strings.Contains(err.Error(), "save refreshed Firebase session before logout") {
		t.Fatalf("err = %v, want save-refreshed-session error", err)
	}
}

func newDeviceServer(t *testing.T, audience string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth/device/code":
			_, _ = io.WriteString(w, `{"device_code":"device","user_code":"ABCD-EFGH","verification_uri":"https://verify.example/device","expires_in":300,"interval":1}`)
		case "/oauth/token":
			_, _ = io.WriteString(w, `{"access_token":"custom-token","token_type":"urn:ietf:params:oauth:token-type:firebase-custom-token","expires_in":300}`)
		case "/oauth/userinfo":
			_, _ = io.WriteString(w, `{"sub":"user-1","aud":"`+audience+`","scope":"openid profile sneat:spaces:read sneat:spaces:write"}`)
		case "/oauth/revoke":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
}
