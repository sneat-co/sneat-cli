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
	"github.com/sneat-co/sneat-cli/internal/spacetype"
)

//go:embed consent.html
var consentHTML string

//go:embed signin/sign-in.js
var signInJS string

var signInIntegrity = "sha256-" + scriptDigest(signInJS)
var renderedConsent = strings.NewReplacer("__SNEAT_SIGN_IN_INTEGRITY__", signInIntegrity,
	"/* currencyCountries */", mcpserver.CurrencyCountries).Replace(consentHTML)

func consentPage(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; script-src 'sha256-"+scriptHash+"' '"+signInIntegrity+"' https://www.gstatic.com https://apis.google.com; style-src 'unsafe-inline'; frame-src 'self' https://accounts.google.com; connect-src 'self' https://identitytoolkit.googleapis.com https://securetoken.googleapis.com https://www.googleapis.com; img-src 'self' data:")
	_, _ = w.Write([]byte(renderedConsent))
}

func signInScript(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	_, _ = w.Write([]byte(signInJS))
}

// Connection is the safe projection returned to its owner.
type Connection struct {
	Contacts       map[string]string `json:"contacts,omitempty"`
	Calendar       map[string]string `json:"calendar,omitempty"`
	Budget         map[string]string `json:"budget,omitempty"`
	Debtus         map[string]string `json:"debtus,omitempty"`
	DefaultSpaceID string            `json:"default_space_id,omitempty"`
	ID             string            `json:"id"`
	Client         string            `json:"client"`
	Expires        time.Time         `json:"expires"`
	Created        time.Time         `json:"created"`
	Spaces         map[string]string `json:"spaces"`
	Pending        bool              `json:"pending"`
	Revoked        bool              `json:"revoked"`
}

type request struct {
	Contacts       map[string]string
	Calendar       map[string]string
	Budget         map[string]string
	Debtus         map[string]string
	Query          string
	ID             string
	Cursor         string
	Spaces         map[string]string
	DefaultSpaceID string                `json:"default_space_id,omitempty"`
	CurrencySetup  *currencySetupRequest `json:"currency_setup,omitempty"`
}

func (c Config) manage(w http.ResponseWriter, r *http.Request) {
	var in request
	if r.Header.Get("Origin") != authOrigin || bearer(r) == "" || json.NewDecoder(r.Body).Decode(&in) != nil {
		reject(w, 403, "invalid_request")
		return
	}
	if in.CurrencySetup != nil {
		c.manageCurrencySetup(w, r, in)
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
		reply(w, 200, map[string]any{
			"cancel": v.Get("redirect_uri") + "?" + deny.Encode(), "client": clients[v.Get("client_id")].label,
			"spaces": spaces, "suggested_general_access": suggestedGeneralAccess(spaces, write),
			"write": write, "offline": offline, "debtus": c.RegisterDebtus != nil,
			"contacts": c.contactsReady(), "calendar": write && c.calendarReady(),
			"saved_event_setup": write && c.savedEventsReady(), "budget": c.budgetReady(),
			"currency_setup": c.currencySetupReady(),
		})
		return
	}
	if code := c.validateConsent(spaces, in, write); code != "" {
		status := http.StatusForbidden
		if code == "select_one_to_100_spaces" {
			status = http.StatusBadRequest
		}
		reject(w, status, code)
		return
	}
	now := time.Now().UTC()
	id := rand.Text()
	code, hash := issue("c", id)
	g := Grant{
		Contacts: in.Contacts, Calendar: in.Calendar, Budget: in.Budget, Debtus: in.Debtus, Spaces: in.Spaces,
		DefaultSpaceID: in.DefaultSpaceID, Owner: uid, Client: v.Get("client_id"), Redirect: v.Get("redirect_uri"),
		Scope: v.Get("scope"), Resource: Resource, Created: now, Expires: now.Add(30 * 24 * time.Hour),
		CodeUntil: now.Add(5 * time.Minute), CodeHash: hash, Challenge: v.Get("code_challenge"),
	}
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

const maxGrantedSpaces = 100

// Suggestions are shown on new consent only. The approval request must carry
// the actual selections, which are validated against current membership again.
func suggestedGeneralAccess(spaces []Space, write bool) map[string]string {
	byType := make(map[string][]string, 2)
	for _, s := range spaces {
		switch kind := spacetype.Canonical(s.Type); kind {
		case spacetype.Family, spacetype.Personal:
			byType[kind] = append(byType[kind], s.ID)
		}
	}
	level := "read"
	if write {
		level = "write"
	}
	suggested := make(map[string]string, 2)
	for _, ids := range byType {
		if len(ids) == 1 {
			suggested[ids[0]] = level
		}
	}
	return suggested
}

func (c Config) validateConsent(spaces []Space, in request, write bool) string {
	members := make(map[string]bool, len(spaces))
	families := make(map[string]bool)
	for _, s := range spaces {
		members[s.ID] = true
		if spacetype.Canonical(s.Type) == spacetype.Family {
			families[s.ID] = true
		}
	}
	if c.savedEventsReady() && !c.calendarReady() {
		for id := range in.Calendar {
			if !families[id] || in.Spaces[id] != "write" {
				return "invalid_calendar_access"
			}
		}
	}
	selected := map[string]bool{}
	for _, capability := range []struct {
		choices     map[string]string
		errorCode   string
		read, write bool
	}{
		{in.Spaces, "invalid_space_access", true, write},
		{in.Debtus, "invalid_debtus_access", c.RegisterDebtus != nil, write && c.RegisterDebtus != nil},
		{in.Contacts, "invalid_contacts_access", c.contactsReady(), write && c.contactsReady()},
		{in.Calendar, "invalid_calendar_access", false, write && c.calendarPermissionReady()},
		{in.Budget, "invalid_budget_access", c.budgetReady(), false},
	} {
		if len(capability.choices) > maxGrantedSpaces {
			return "select_one_to_100_spaces"
		}
		for id, level := range capability.choices {
			if !members[id] || !allowsAccess(level, capability.read, capability.write) {
				return capability.errorCode
			}
			selected[id] = true
		}
	}
	if len(selected) == 0 || len(selected) > maxGrantedSpaces {
		return "select_one_to_100_spaces"
	}
	if in.DefaultSpaceID != "" && !allowsAccess(in.Spaces[in.DefaultSpaceID], true, write) {
		return "invalid_default_space"
	}
	return ""
}

func allowsAccess(level string, read, write bool) bool {
	return level == "read" && read || level == "write" && write
}

var scriptHash = func() string {
	_, script, _ := strings.Cut(renderedConsent, `<script type="module">`)
	script, _, _ = strings.Cut(script, "</script>")
	return scriptDigest(script)
}()

func scriptDigest(source string) string {
	hash := sha256.Sum256([]byte(source))
	return base64.StdEncoding.EncodeToString(hash[:])
}
