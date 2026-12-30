package mcpapp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/dal-go/record"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Store.Update must read and write a single connection atomically.
type Store interface {
	Create(context.Context, string, Grant) error
	Get(context.Context, string) (Grant, error)
	Update(context.Context, string, func(*Grant) error) error
	List(context.Context, string, string) ([]Connection, error)
}

type Grant struct {
	Contacts                                                          map[string]string `firestore:"Contacts,omitempty"`
	Calendar                                                          map[string]string `firestore:"Calendar,omitempty"`
	Budget                                                            map[string]string `firestore:"Budget,omitempty"`
	Debtus                                                            map[string]string `firestore:"Debtus,omitempty"`
	DefaultSpaceID                                                    string            `firestore:"DefaultSpaceID,omitempty"`
	Owner                                                             string
	Client, Redirect, Scope, Resource                                 string
	Created, Expires, CodeUntil, AccessUntil                          time.Time
	CodeHash, Challenge, AccessHash, RefreshHash, PreviousRefreshHash string
	Revoked                                                           bool
	Spaces                                                            map[string]string
}

func (g Grant) active(now time.Time) bool {
	return g.Owner != "" && !g.Revoked && now.Before(g.Expires) && g.Resource == Resource
}

const (
	readScope  = "sneat:spaces:read"
	writeScope = "sneat:spaces:write"
)

var scopes = []string{readScope, writeScope, "offline_access"}

// These public clients are bound to exact HTTPS callbacks. Registration
// conveys no access. Never derive the consent label from supplied text.
var clients = map[string]struct{ label, redirect string }{
	"sneat-chatgpt": {"ChatGPT", "https://chatgpt.com/connector_platform_oauth_redirect"},
	"sneat-claude":  {"Claude", "https://claude.ai/api/mcp/auth_callback"},
}

func registerClient(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Redirects []string `json:"redirect_uris"`
		Method    string   `json:"token_endpoint_auth_method"`
	}
	if json.NewDecoder(r.Body).Decode(&in) == nil && len(in.Redirects) == 1 && (in.Method == "" || in.Method == "none") {
		for id, client := range clients {
			if client.redirect == in.Redirects[0] {
				reply(w, 201, map[string]any{"client_id": id, "client_name": client.label, "redirect_uris": in.Redirects, "token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}})
				return
			}
		}
	}
	reject(w, 400, "invalid_client_metadata")
}

var (
	errInvalid      = errors.New("invalid request")
	validID         = regexp.MustCompile("^[A-Z2-7]{26}$")
	verifier        = regexp.MustCompile("^[a-zA-Z0-9._~-]{43,128}$")
	challengeFormat = regexp.MustCompile("^[a-zA-Z0-9_-]{43}$")
)

func unique(v url.Values) bool {
	for _, values := range v {
		if len(values) != 1 {
			return false
		}
	}
	return true
}

func authorization(raw string) (url.Values, error) {
	v, err := url.ParseQuery(raw)
	client, ok := clients[v.Get("client_id")]
	if err != nil || !unique(v) || !ok || v.Get("redirect_uri") != client.redirect || v.Get("resource") != Resource ||
		v.Get("response_type") != "code" || v.Get("code_challenge_method") != "S256" || !challengeFormat.MatchString(v.Get("code_challenge")) ||
		v.Get("state") == "" || len(v.Get("state")) > 2048 {
		return nil, errInvalid
	}
	if v.Get("scope") == "" {
		v.Set("scope", readScope)
	}
	wanted := strings.Fields(v.Get("scope"))
	for _, s := range wanted {
		if !slices.Contains(scopes, s) {
			return nil, errInvalid
		}
	}
	if !slices.Contains(wanted, readScope) {
		return nil, errInvalid
	}
	return v, nil
}

func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func matches(raw, hash string) bool {
	return subtle.ConstantTimeCompare([]byte(digest(raw)), []byte(hash)) == 1
}

func issue(kind, id string) (string, string) {
	secret := rand.Text() + rand.Text()
	return kind + "." + id + "." + secret, digest(secret)
}

func splitToken(raw, kind string) (string, string) {
	k, rest, _ := strings.Cut(raw, ".")
	id, proof, _ := strings.Cut(rest, ".")
	if kind != k || !validID.MatchString(id) || len(proof) != 52 {
		return "", ""
	}
	return id, proof
}

func unavailableGrant(err error) bool {
	return err != nil && !errors.Is(err, errInvalid) && !record.IsNotFound(err)
}

func sameScopes(a, b string) bool {
	x, y := strings.Fields(a), strings.Fields(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

func (c Config) token(w http.ResponseWriter, r *http.Request) {
	if r.ParseForm() != nil || !unique(r.PostForm) {
		reject(w, 400, "invalid_request")
		return
	}
	v := r.PostForm
	if r.URL.Path == "/mcp/revoke" {
		if err := c.revoke(r.Context(), v); unavailableGrant(err) {
			reject(w, 503, "temporarily_unavailable")
			return
		}
		w.WriteHeader(200)
		return
	}
	kind := "c"
	raw := v.Get("code")
	if v.Get("grant_type") == "refresh_token" {
		kind, raw = "r", v.Get("refresh_token")
	} else if v.Get("grant_type") != "authorization_code" {
		reject(w, 400, "unsupported_grant_type")
		return
	}
	id, proof := splitToken(raw, kind)
	if id == "" || (kind == "c" || v.Has("resource")) && v.Get("resource") != Resource {
		reject(w, 400, "invalid_grant")
		return
	}
	access, accessHash := issue("a", id)
	refresh, refreshHash := issue("r", id)
	var scope string
	var lifetime int
	err := c.Store.Update(r.Context(), id, func(g *Grant) error {
		lifetime = 0
		now := time.Now().UTC()
		if !g.active(now) || g.Client != v.Get("client_id") || v.Get("scope") != "" && !sameScopes(v.Get("scope"), g.Scope) {
			return errInvalid
		}
		if kind == "c" {
			pkce := v.Get("code_verifier")
			if !matches(proof, g.CodeHash) || g.Redirect != v.Get("redirect_uri") || !verifier.MatchString(pkce) || !matches(pkce, g.Challenge) {
				return errInvalid
			}
			if g.AccessHash != "" {
				g.Revoked = true
				return nil
			}
			if !now.Before(g.CodeUntil) {
				return errInvalid
			}
		} else if matches(proof, g.PreviousRefreshHash) {
			g.Revoked = true
			return nil
		} else if !matches(proof, g.RefreshHash) {
			return errInvalid
		}
		lifetime = min(900, int(g.Expires.Sub(now).Seconds()))
		g.AccessUntil = now.Add(time.Duration(lifetime) * time.Second)
		g.AccessHash, scope = accessHash, g.Scope
		if slices.Contains(strings.Fields(scope), "offline_access") {
			g.PreviousRefreshHash, g.RefreshHash = g.RefreshHash, refreshHash
		}
		return nil
	})
	if unavailableGrant(err) {
		reject(w, 503, "temporarily_unavailable")
		return
	}
	if err != nil || lifetime == 0 {
		reject(w, 400, "invalid_grant")
		return
	}
	out := map[string]any{"token_type": "Bearer", "access_token": access, "expires_in": lifetime, "scope": scope, "resource": Resource}
	if slices.Contains(strings.Fields(scope), "offline_access") {
		out["refresh_token"] = refresh
	}
	reply(w, 200, out)
}

func (c Config) revoke(ctx context.Context, v url.Values) error {
	raw := v.Get("token")
	for _, kind := range []string{"a", "r"} {
		id, proof := splitToken(raw, kind)
		if id == "" {
			continue
		}
		return c.Store.Update(ctx, id, func(g *Grant) error {
			if g.Client != v.Get("client_id") || ((kind != "a" || !matches(proof, g.AccessHash)) && (kind != "r" || !matches(proof, g.RefreshHash))) {
				return errInvalid
			}
			g.Revoked = true
			return nil
		})
	}
	return nil
}
