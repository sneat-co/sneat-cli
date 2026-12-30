package mcpapp

import (
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/sneat-co/sneat-cli/internal/mcpserver"
)

//go:embed consent.html
var consentHTML string

func consentPage(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; script-src 'sha256-"+scriptHash+"' https://www.gstatic.com https://apis.google.com; style-src 'unsafe-inline'; frame-src 'self' https://accounts.google.com; connect-src 'self' https://identitytoolkit.googleapis.com https://securetoken.googleapis.com https://www.googleapis.com; img-src 'self' data:")
	_, _ = w.Write([]byte(consentHTML))
}

// Connection is the safe projection returned to its owner.
type Connection struct {
	Debtus  map[string]string `json:"debtus,omitempty"`
	ID      string            `json:"id"`
	Client  string            `json:"client"`
	Expires time.Time         `json:"expires"`
	Created time.Time         `json:"created"`
	Spaces  map[string]string `json:"spaces"`
	Pending bool              `json:"pending"`
	Revoked bool              `json:"revoked"`
}

type request struct {
	Debtus map[string]string
	Query  string
	ID     string
	Cursor string
	Spaces map[string]string
}

func (c Config) manage(w http.ResponseWriter, r *http.Request) {
	var in request
	if r.Header.Get("Origin") != authOrigin || bearer(r) == "" || json.NewDecoder(r.Body).Decode(&in) != nil {
		reject(w, 403, "invalid_request")
		return
	}
	ctx := r.Context()
	uid, err := c.Verify(ctx, bearer(r))
	if err != nil || uid == "" {
		reject(w, 401, "sign_in_again")
		return
	}
	if r.URL.Path == "/mcp/disconnect" {
		if !validID.MatchString(in.ID) {
			reject(w, 400, "invalid_id")
			return
		}
		err = c.Store.Update(ctx, in.ID, func(g *Grant) error {
			if g.Owner != uid {
				return errInvalid
			}
			g.Revoked = true
			return nil
		})
		if unavailableGrant(err) {
			reject(w, 503, "temporarily_unavailable")
			return
		}
		if err != nil {
			reject(w, 400, "disconnect_failed")
			return
		}
		reply(w, 200, map[string]bool{"disconnected": true})
		return
	}
	spaces, err := c.Spaces(ctx, uid)
	if err != nil && (r.URL.Path != "/mcp/grants" || in.Query != "") {
		reject(w, 503, "temporarily_unavailable")
		return
	}
	if spaces == nil || err != nil {
		spaces = []Space{}
	}
	if r.URL.Path == "/mcp/grants" && in.Query == "" {
		if in.Cursor != "" && !validID.MatchString(in.Cursor) {
			reject(w, 400, "invalid_cursor")
			return
		}
		page, err := c.Store.List(ctx, uid, in.Cursor)
		if err != nil {
			reject(w, 503, "temporarily_unavailable")
			return
		}
		reply(w, 200, map[string]any{"connections": page, "spaces": spaces})
		return
	}
	v, err := authorization(in.Query)
	if err != nil {
		reject(w, 400, "invalid_authorization_request")
		return
	}
	offline := slices.Contains(strings.Fields(v.Get("scope")), "offline_access")
	write := slices.Contains(strings.Fields(v.Get("scope")), writeScope)
	if r.URL.Path == "/mcp/grants" {
		deny := url.Values{"error": {"access_denied"}, "state": {v.Get("state")}, "iss": {Issuer}}
		spaces, _ = mcpserver.PrioritizeSpaces(spaces)
		reply(w, 200, map[string]any{"cancel": v.Get("redirect_uri") + "?" + deny.Encode(), "client": clients[v.Get("client_id")].label, "spaces": spaces, "write": write, "offline": offline, "debtus": c.RegisterDebtus != nil})
		return
	}
	if len(in.Spaces)+len(in.Debtus) < 1 || len(in.Spaces) > 100 || len(in.Debtus) > 100 {
		reject(w, 400, "select_one_to_100_spaces")
		return
	}
	member := map[string]bool{}
	for _, s := range spaces {
		member[s.ID] = true
	}
	for id, level := range in.Spaces {
		if !member[id] || (level != "read" && (level != "write" || !write)) {
			reject(w, 403, "invalid_space_access")
			return
		}
	}
	count := len(in.Spaces)
	for id, level := range in.Debtus {
		if c.RegisterDebtus == nil || !member[id] || (level != "read" && (level != "write" || !write)) {
			reject(w, 403, "invalid_debtus_access")
			return
		}
		if in.Spaces[id] == "" {
			count++
		}
	}
	if count > 100 {
		reject(w, 400, "select_one_to_100_spaces")
		return
	}
	now := time.Now().UTC()
	id := rand.Text()
	code, hash := issue("c", id)
	g := Grant{Debtus: in.Debtus, Owner: uid, Client: v.Get("client_id"), Redirect: v.Get("redirect_uri"), Scope: v.Get("scope"), Resource: Resource, Spaces: in.Spaces, Created: now, Expires: now.Add(30 * 24 * time.Hour), CodeUntil: now.Add(5 * time.Minute), CodeHash: hash, Challenge: v.Get("code_challenge")}
	if !offline {
		g.Expires = now.Add(15 * time.Minute)
	}
	if c.Store.Create(ctx, id, g) != nil {
		reject(w, 503, "temporarily_unavailable")
		return
	}
	out := url.Values{"code": {code}, "state": {v.Get("state")}, "iss": {Issuer}}
	reply(w, 200, map[string]string{"redirect": g.Redirect + "?" + out.Encode()})
}

var scriptHash = func() string {
	_, script, _ := strings.Cut(consentHTML, `<script type="module">`)
	script, _, _ = strings.Cut(script, "</script>")
	hash := sha256.Sum256([]byte(script))
	return base64.StdEncoding.EncodeToString(hash[:])
}()
