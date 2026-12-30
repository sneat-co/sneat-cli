// Package mcpapp hosts the same personal tools as the stdio client behind
// a stateless, per-connection authorization boundary.
package mcpapp

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sneat-co/sneat-cli/internal/mcpapi"
	"github.com/sneat-co/sneat-cli/internal/mcpserver"
	"github.com/sneat-co/sneat-cli/internal/sneatapi"
)

const (
	maxRequestBytes = 64 << 10
	Resource        = "https://mcp.sneat.app/mcp"
	Issuer          = "https://auth.sneat.co/mcp"
	authOrigin      = "https://auth.sneat.co"
	metadata        = "https://mcp.sneat.app/.well-known/oauth-protected-resource/mcp"
	originHeader    = "X-Sneat-OAuth-Origin-Secret"
)

// Space contains only the fields needed for consent and navigation.
type Space = mcpserver.Space

// Config binds the trusted host's identity verifier, database and product
// facades. Invoke only receives internally generated requests. No credential,
// caller header or caller-selected destination is passed to the product.
type Config struct {
	// RegisterDebtus receives live per-Space permissions, titles and a key scoped
	// to this connection. The maps are empty when registering for discovery.
	// Register only tool names recognized by DebtusToolAccess.
	RegisterDebtus func(*mcp.Server, string, map[string]string, []byte, map[string]string)
	OriginSecret   []byte
	Store          Store
	Verify         func(context.Context, string) (string, error)
	Spaces         func(context.Context, string) ([]Space, error)
	// Space optionally overrides CurrentSpace for the host's keyed membership check.
	Space func(context.Context, string, string) (Space, error)
	// SpacesByID reads live membership by key for the requested IDs and returns
	// only active Space memberships. Return an error if any lookup fails.
	SpacesByID    func(context.Context, string, []string) ([]Space, error)
	Contacts      *ContactService
	Calendar      *CalendarService
	Budget        *BudgetService
	SavedEvents   *SavedEventService
	CurrencySetup *CurrencySetupService
	Invoke        func(string, *http.Request) (any, int)
}

// Register exposes explicit routes rather than a catch-all on a shared host.
func (c Config) Register(handle func(string, string, http.HandlerFunc)) {
	for _, p := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-authorization-server/mcp", "/mcp/authorize", "/mcp/connections", "/mcp/sign-in.js"} {
		handle("GET", p, c.ServeHTTP)
	}
	for _, p := range []string{"/mcp", "/mcp/register", "/mcp/token", "/mcp/consent", "/mcp/grants", "/mcp/revoke", "/mcp/disconnect"} {
		handle("POST", p, c.ServeHTTP)
	}
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func reject(w http.ResponseWriter, status int, code string) {
	reply(w, status, map[string]string{"error": code})
}

func (c Config) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "strict-origin")
	path := r.URL.Path
	host := "auth.sneat.co"
	if path == "/mcp" || strings.HasPrefix(path, "/.well-known/oauth-protected-resource") {
		host = "mcp.sneat.app"
	}
	if r.Header.Get("X-Forwarded-Host") != host || len(c.OriginSecret) < 32 || subtle.ConstantTimeCompare(c.OriginSecret, []byte(r.Header.Get(originHeader))) != 1 {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	switch path {
	case "/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp":
		reply(w, 200, map[string]any{"resource": Resource, "resource_name": "Sneat", "authorization_servers": []string{Issuer}, "bearer_methods_supported": []string{"header"}, "scopes_supported": scopes})
	case "/.well-known/oauth-authorization-server/mcp":
		reply(w, 200, map[string]any{"issuer": Issuer, "authorization_endpoint": Issuer + "/authorize", "token_endpoint": Issuer + "/token", "registration_endpoint": Issuer + "/register", "revocation_endpoint": Issuer + "/revoke", "response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"}, "token_endpoint_auth_methods_supported": []string{"none"}, "code_challenge_methods_supported": []string{"S256"}, "authorization_response_iss_parameter_supported": true, "scopes_supported": scopes})
	case "/mcp/register":
		registerClient(w, r)
	case "/mcp/token", "/mcp/revoke":
		c.token(w, r)
	case "/mcp/authorize", "/mcp/connections":
		consentPage(w)
	case "/mcp/sign-in.js":
		signInScript(w)
	case "/mcp/consent", "/mcp/grants", "/mcp/disconnect":
		c.manage(w, r)
	case "/mcp":
		c.serveTools(w, r)
	default:
		http.NotFound(w, r)
	}
}

func bearer(r *http.Request) string {
	kind, value, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(kind, "Bearer") || len(r.Header.Values("Authorization")) != 1 {
		return ""
	}
	return value
}

func (c Config) serveTools(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); origin != "" && origin != "https://mcp.sneat.app" {
		reject(w, 403, "invalid_origin")
		return
	}
	id, proof := splitToken(bearer(r), "a")
	if id == "" {
		challenge(w, r)
		return
	}
	grant, err := c.Store.Get(r.Context(), id)
	if unavailableGrant(err) {
		reject(w, 503, "temporarily_unavailable")
		return
	}
	if err != nil || !grant.active(time.Now()) || !matches(proof, grant.AccessHash) || !time.Now().Before(grant.AccessUntil) {
		challenge(w, r)
		return
	}
	in, err := toolCall(r)
	if err != nil {
		status := http.StatusBadRequest
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			status = http.StatusRequestEntityTooLarge
		}
		reject(w, status, "invalid_request_body")
		return
	}
	permissions := c.permissions(grant)
	selected, err := c.selectSpaces(r.Context(), grant.Owner, permissions, in)
	if err != nil {
		reject(w, 503, "temporarily_unavailable")
		return
	}
	transport := &localTransport{owner: grant.Owner, invoke: c.Invoke, spaces: selected, permitted: map[string]string{}}
	debts, titles := map[string]string{}, map[string]string{}
	for _, space := range selected {
		if level := permissions.general[space.ID]; level != "" {
			transport.permitted[space.ID] = level
		}
		if in.Name == "events_list" && space.Calendar == "write" {
			transport.calendarSpace = space.ID
		}
		if DebtusToolAccess(in.Name) != "" && space.Debtus != "" {
			debts[space.ID] = space.Debtus
			title := strings.TrimSpace(space.Title)
			if title == "" {
				title = space.Type
			}
			titles[space.ID] = title
		}
	}
	client := sneatapi.New("https://sneat.invalid/v0/", nil, &http.Client{Transport: transport})
	server := mcpserver.New(mcpserver.Options{
		API: mcpapi.New(client), Version: "1.0.0", Hosted: true, KnownSpaces: selected,
		DefaultSpaceID: grant.DefaultSpaceID, HostedContactsAvailable: c.contactsReady(),
		HostedSavedEventAvailable: len(permissions.savedEvents) != 0,
		SignInHelp:                "Reconnect Sneat App from the assistant's settings.",
	})
	if len(permissions.debtus) != 0 {
		// The product gets a write-capable map only for this call's live Space.
		// Keep discovery available with empty maps and no membership reads.
		c.RegisterDebtus(server, grant.Owner, debts, c.connectionKey("sneat/debtus/review/1/", id), titles)
	}
	c.registerCards(server, grant.Owner, id, permissions, in, selected)
	c.registerSavedEventCards(server, transport, id, proof, grant, permissions, in, selected)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: maxRequestBytes})
	h.ServeHTTP(w, r)
}

func (c Config) connectionKey(purpose, id string) []byte {
	mac := hmac.New(sha256.New, c.OriginSecret)
	mac.Write([]byte(purpose + id))
	return mac.Sum(nil)
}

const authChallenge = `Bearer resource_metadata="` + metadata + `", scope="sneat:spaces:read sneat:spaces:write offline_access", error="invalid_token", error_description="Connect Sneat to continue"`

func challenge(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("WWW-Authenticate", authChallenge)
	var rpc struct {
		Method string
		ID     json.RawMessage
	}
	if json.NewDecoder(r.Body).Decode(&rpc) == nil && rpc.Method == "tools/call" && len(rpc.ID) > 0 {
		reply(w, 401, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "Connect Sneat and choose the Spaces to share."}}, Meta: mcp.Meta{"mcp/www_authenticate": []string{authChallenge}}}})
		return
	}
	reject(w, 401, "invalid_token")
}

// localTransport translates only the envelopes emitted by the shared typed
// client. It never dials a network address. Membership is still checked by the
// product facades when each operation runs.
type localTransport struct {
	owner          string
	invoke         func(string, *http.Request) (any, int)
	spaces         []Space
	permitted      map[string]string
	calendarSpace  string
	createResponse *json.RawMessage
}

func (t *localTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var result any
	status := 200
	if r.Method == "GET" && r.URL.Path == "/v0/spaces/my_spaces" {
		spaces := make([]sneatapi.MySpace, 0, len(t.spaces))
		for _, s := range t.spaces {
			spaces = append(spaces, sneatapi.MySpace{ID: s.ID, Type: s.Type, Title: s.Title, TimeZone: s.TimeZone})
		}
		result = map[string]any{"spaces": spaces}
	} else if t.allowed(r) {
		result, status = t.invoke(t.owner, r)
	} else {
		status = 403
	}
	if status >= 400 {
		result = map[string]string{"error": "operation refused"}
	}
	b, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	if t.createResponse != nil && status >= 200 && status < 300 && r.Method == "POST" && r.URL.Path == "/v0/happenings/create_happening" {
		*t.createResponse = b
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(b)), Header: make(http.Header)}, nil
}

func (t *localTransport) allowed(r *http.Request) bool {
	switch r.Method + " " + r.URL.Path {
	case "GET /v0/happenings/agenda":
		id := r.URL.Query().Get("spaceID")
		access := t.permitted[id]
		return id != "" && (t.calendarSpace == id || access == "read" || access == "write")
	case "GET /v0/listus/lists", "GET /v0/listus/list", "GET /v0/assetus/assets", "GET /v0/assetus/asset", "GET /v0/ovdb/repo_saving":
		access := t.permitted[r.URL.Query().Get("spaceID")]
		return access == "read" || access == "write"
	case "POST /v0/listus/list_items_create", "POST /v0/listus/list_items_set_is_done", "POST /v0/happenings/create_happening", "POST /v0/assetus/create_asset", "POST /v0/assetus/patch_asset":
		var body struct {
			SpaceID string `json:"spaceID"`
		}
		b, err := io.ReadAll(r.Body)
		_ = r.Body.Close()
		r.Body = io.NopCloser(bytes.NewReader(b))
		return err == nil && json.Unmarshal(b, &body) == nil && t.permitted[body.SpaceID] == "write"
	}
	return false
}
