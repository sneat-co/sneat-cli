package sneatauth

import (
	"bytes"
	"context"
	jsonv1 "encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Client calls the Firebase Auth REST API (Identity Toolkit + Secure Token).
type Client struct {
	http            *http.Client
	apiKey          string
	identityBase    string
	secureTokenBase string
}

// Options configures a Client. When AuthEmulatorHost is set the REST bases are
// rewritten to the local Auth emulator.
type Options struct {
	APIKey           string
	AuthEmulatorHost string
	HTTPClient       *http.Client
}

// New builds a Client for prod or the Auth emulator.
func New(o Options) *Client {
	identity := "https://identitytoolkit.googleapis.com/v1"
	secure := "https://securetoken.googleapis.com/v1"
	if o.AuthEmulatorHost != "" {
		identity = "http://" + o.AuthEmulatorHost + "/identitytoolkit.googleapis.com/v1"
		secure = "http://" + o.AuthEmulatorHost + "/securetoken.googleapis.com/v1"
	}
	return newWithBases(identity, secure, o.APIKey, o.HTTPClient)
}

func newWithBases(identityBase, secureTokenBase, apiKey string, hc *http.Client) *Client {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Client{http: hc, apiKey: apiKey, identityBase: identityBase, secureTokenBase: secureTokenBase}
}

// Result is a normalized Firebase auth response.
type Result struct {
	IDToken      string
	RefreshToken string
	UID          string
	Email        string
	ExpiresIn    time.Duration
	// Warnings are completed-login conditions that need attention but do not
	// invalidate the Firebase session (for example a replaced OAuth grant that
	// could not be revoked remotely).
	Warnings []error
}

// LookupEmail returns the profile email only for the expected Firebase user.
func (c *Client) LookupEmail(ctx context.Context, idToken, uid string) (string, error) {
	body, _ := jsonv2.Marshal(map[string]string{"idToken": idToken}, jsonv1.DefaultOptionsV1())
	endpoint := c.identityBase + "/accounts:lookup?key=" + url.QueryEscape(c.apiKey)
	var out struct {
		Users []struct {
			UID   string `json:"localId"`
			Email string `json:"email"`
		} `json:"users"`
	}
	if err := c.doJSON(ctx, endpoint, "application/json", bytes.NewReader(body), &out); err != nil {
		return "", err
	}
	if uid == "" || len(out.Users) != 1 || out.Users[0].UID != uid {
		return "", fmt.Errorf("firebase auth: unexpected account lookup result")
	}
	return out.Users[0].Email, nil
}

// SignInWithPassword signs a user in with email + password.
func (c *Client) SignInWithPassword(ctx context.Context, email, password string) (Result, error) {
	body, _ := jsonv2.Marshal(map[string]any{"email": email, "password": password, "returnSecureToken": true}, jsonv1.DefaultOptionsV1())
	u := c.identityBase + "/accounts:signInWithPassword?key=" + url.QueryEscape(c.apiKey)
	var out struct {
		IDToken      string `json:"idToken"`
		RefreshToken string `json:"refreshToken"`
		LocalID      string `json:"localId"`
		Email        string `json:"email"`
		ExpiresIn    string `json:"expiresIn"`
	}
	if err := c.doJSON(ctx, u, "application/json", bytes.NewReader(body), &out); err != nil {
		return Result{}, err
	}
	return Result{
		IDToken: out.IDToken, RefreshToken: out.RefreshToken, UID: out.LocalID,
		Email: out.Email, ExpiresIn: parseSeconds(out.ExpiresIn),
	}, nil
}

// SignInWithCustomToken exchanges a short-lived Firebase custom token for the
// normal ID and refresh tokens used by the CLI. The custom token is supplied by
// auth.sneat.co after a browser-approved device authorization and is never
// persisted locally.
func (c *Client) SignInWithCustomToken(ctx context.Context, token string) (Result, error) {
	body, _ := jsonv2.Marshal(map[string]any{"token": token, "returnSecureToken": true}, jsonv1.DefaultOptionsV1())
	u := c.identityBase + "/accounts:signInWithCustomToken?key=" + url.QueryEscape(c.apiKey)
	var out struct {
		IDToken      string `json:"idToken"`
		RefreshToken string `json:"refreshToken"`
		LocalID      string `json:"localId"`
		Email        string `json:"email"`
		ExpiresIn    string `json:"expiresIn"`
	}
	if err := c.doJSON(ctx, u, "application/json", bytes.NewReader(body), &out); err != nil {
		return Result{}, err
	}
	return Result{
		IDToken: out.IDToken, RefreshToken: out.RefreshToken, UID: out.LocalID,
		Email: out.Email, ExpiresIn: parseSeconds(out.ExpiresIn),
	}, nil
}

// Refresh exchanges a refresh token for a fresh ID token.
func (c *Client) Refresh(ctx context.Context, refreshToken string) (Result, error) {
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}}
	u := c.secureTokenBase + "/token?key=" + url.QueryEscape(c.apiKey)
	var out struct {
		IDToken      string `json:"id_token"`
		RefreshToken string `json:"refresh_token"`
		UserID       string `json:"user_id"`
		ExpiresIn    string `json:"expires_in"`
	}
	if err := c.doJSON(ctx, u, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), &out); err != nil {
		return Result{}, err
	}
	return Result{
		IDToken: out.IDToken, RefreshToken: out.RefreshToken, UID: out.UserID,
		ExpiresIn: parseSeconds(out.ExpiresIn),
	}, nil
}

func (c *Client) doJSON(ctx context.Context, endpoint, contentType string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = jsonv2.Unmarshal(data, &e, jsonv1.DefaultOptionsV1())
		if e.Error.Message != "" {
			return &StatusError{StatusCode: resp.StatusCode, Message: e.Error.Message}
		}
		return &StatusError{StatusCode: resp.StatusCode}
	}
	return jsonv2.Unmarshal(data, out, jsonv1.DefaultOptionsV1())
}

// StatusError is returned when Firebase answers with a status other than 2xx.
type StatusError struct {
	StatusCode int
	// Message starts with Firebase's error code, such as TOKEN_EXPIRED. It is
	// empty if the answer has none, for example one from a proxy.
	Message string
}

func (e *StatusError) Error() string {
	if e.Message != "" {
		return "firebase auth: " + e.Message
	}
	return fmt.Sprintf("firebase auth: http %d", e.StatusCode)
}

// signInEnded are the error codes that say that a refresh token is no good.
// https://firebase.google.com/docs/reference/rest/auth#section-refresh-token
var signInEnded = []string{
	"TOKEN_EXPIRED", "USER_DISABLED", "USER_NOT_FOUND", "INVALID_REFRESH_TOKEN", "MISSING_REFRESH_TOKEN",
}

// SignInEnded reports whether Firebase refused the sign-in itself. After any
// other error, such as an outage or a limit, the same sign-in can still work.
func (e *StatusError) SignInEnded() bool {
	if e.StatusCode != http.StatusBadRequest && e.StatusCode != http.StatusUnauthorized {
		return false
	}
	code, _, _ := strings.Cut(e.Message, " ")
	return slices.Contains(signInEnded, code)
}

func parseSeconds(s string) time.Duration {
	n, _ := strconv.Atoi(s)
	return time.Duration(n) * time.Second
}
