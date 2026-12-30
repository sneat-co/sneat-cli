package mcpapp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

const clientID = "sneat-chatgpt"
const fakeOrigin = "01234567890123456789012345678901"

func fixture() Config {
	return Config{OriginSecret: []byte(fakeOrigin), Store: GrantStore{DB: sneatcoretesting.NewMemoryDB()},
		Verify: func(_ context.Context, s string) (string, error) {
			if s == "browser" {
				return "user", nil
			}
			return "", errInvalid
		},
		Spaces: func(context.Context, string) ([]Space, error) {
			return []Space{{ID: "one", Title: "Home", Type: "family"}, {ID: "two", Title: "Private", Type: "group"}}, nil
		},
		Space: func(_ context.Context, _, id string) (Space, error) {
			if id == "one" {
				return Space{ID: id, Title: "Home", Type: "family"}, nil
			}
			return Space{}, errInvalid
		},
		Invoke: func(uid string, r *http.Request) (any, int) {
			if uid != "user" || r.Header.Get("Authorization") != "" {
				panic("identity boundary")
			}
			return map[string]any{"lists": []any{}}, 200
		}}
}

func requestTo(t *testing.T, c http.Handler, path, token string, body any, code int) string {
	t.Helper()
	content := "application/json"
	method := "POST"
	var data string
	switch b := body.(type) {
	case url.Values:
		content = "application/x-www-form-urlencoded"
		data = b.Encode()
	case string:
		data = b
	case nil:
		method = "GET"
	default:
		raw, _ := json.Marshal(b)
		data = string(raw)
	}
	host := "auth.sneat.co"
	if path == "/mcp" || strings.Contains(path, "protected-resource") {
		host = "mcp.sneat.app"
	}
	r := httptest.NewRequest(method, "https://"+host+path, strings.NewReader(data))
	r.Header.Set("X-Forwarded-Host", host)
	r.Header.Set(originHeader, fakeOrigin)
	r.Header.Set("Content-Type", content)
	r.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if token == "browser" || token == "other" {
		r.Header.Set("Origin", authOrigin)
	}
	w := httptest.NewRecorder()
	c.ServeHTTP(w, r)
	if w.Code != code {
		t.Fatalf("%s: got %d want %d: %.300s", path, w.Code, code, w.Body.String())
	}
	if path == "/mcp" && code == 401 && w.Header().Get("WWW-Authenticate") != authChallenge {
		t.Fatal("missing MCP authorization challenge")
	}
	return w.Body.String()
}

func query() url.Values {
	return url.Values{"client_id": {clientID}, "redirect_uri": {clients[clientID].redirect}, "resource": {Resource}, "response_type": {"code"}, "state": {"opaque"}, "code_challenge": {digest(strings.Repeat("x", 50))}, "code_challenge_method": {"S256"}, "scope": {strings.Join(scopes, " ")}}
}
func field(t *testing.T, raw, key string) string {
	t.Helper()
	var out map[string]any
	if json.Unmarshal([]byte(raw), &out) != nil || out[key] == nil {
		t.Fatalf("missing %s", key)
	}
	return out[key].(string)
}

func consent(t *testing.T, c Config) url.Values {
	t.Helper()
	return grantFor(t, c, query(), "read")
}
func grantFor(t *testing.T, c Config, q url.Values, level string) url.Values {
	in := request{Query: q.Encode(), Spaces: map[string]string{"one": level}}
	ask := requestTo(t, c, "/mcp/grants", "browser", in, 200)
	if field(t, ask, "client") != "ChatGPT" {
		t.Fatal("wrong client")
	}
	got := requestTo(t, c, "/mcp/consent", "browser", in, 200)
	u, err := url.Parse(field(t, got, "redirect"))
	if err != nil || u.Query().Get("iss") != Issuer || u.Query().Get("state") != "opaque" {
		t.Fatal("redirect")
	}
	return url.Values{"client_id": {clientID}, "redirect_uri": {clients[clientID].redirect}, "code": {u.Query().Get("code")}, "code_verifier": {strings.Repeat("x", 50)}, "resource": {Resource}, "grant_type": {"authorization_code"}}
}
func rpc(name string, arguments string) string {
	return `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"` + name + `","arguments":` + arguments + `}}`
}

func TestConnection(t *testing.T) {
	c := fixture()
	grant := consent(t, c)
	for k, v := range map[string]string{"client_id": "wrong", "resource": "https://other.invalid", "code_verifier": strings.Repeat("y", 50), "redirect_uri": "https://other.invalid", "scope": "other", "grant_type": "implicit"} {
		saved := grant.Get(k)
		grant.Set(k, v)
		requestTo(t, c, "/mcp/token", "", grant, 400)
		if saved == "" {
			grant.Del(k)
		} else {
			grant.Set(k, saved)
		}
	}
	pending := requestTo(t, c, "/mcp/grants", "browser", request{}, 200)
	if !strings.Contains(pending, `"pending":true`) {
		t.Fatal("unfinished connection shown as active")
	}
	tokens := requestTo(t, c, "/mcp/token", "", grant, 200)
	access := field(t, tokens, "access_token")
	id, _ := splitToken(access, "a")
	check := func(raw, want string) {
		t.Helper()
		if !strings.Contains(raw, want) {
			t.Fatalf("want %s in %.350s", want, raw)
		}
	}
	spaces := rpc("spaces_list", "{}")
	check(requestTo(t, c, "/mcp", "", spaces, 401), "mcp/www_authenticate")
	check(requestTo(t, c, "/mcp", access, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, 200), "securitySchemes")
	got := requestTo(t, c, "/mcp", access, spaces, 200)
	check(got, "Home")
	if strings.Contains(got, "Private") {
		t.Fatal("unselected space leaked")
	}
	check(requestTo(t, c, "/mcp", access, rpc("lists_list", `{"space_id":"one"}`), 200), "lists")
	check(requestTo(t, c, "/mcp", access, rpc("lists_list", `{"space_id":"two"}`), 200), `"isError":true`)
	c.Invoke = func(string, *http.Request) (any, int) { panic("read only grant sent a write") }
	check(requestTo(t, c, "/mcp", access, rpc("list_items_add", `{"space_id":"one","list_id":"buy!groceries","items":[{"title":"milk"}],"operation_id":"16426df6-a23d-4166-8a91-a573abdc355a"}`), 200), `"isError":true`)
	list := requestTo(t, c, "/mcp/grants", "browser", request{}, 200)
	check(list, id)
	check(list, `"pending":false`)
	if strings.Contains(list, "Hash") {
		t.Fatal("private fields returned")
	}
	requestTo(t, c, "/mcp/grants", "browser", request{Cursor: id}, 200)
	refresh := url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID}, "resource": {Resource}, "refresh_token": {field(t, tokens, "refresh_token")}}
	next := requestTo(t, c, "/mcp/token", "", refresh, 200)
	requestTo(t, c, "/mcp", access, spaces, 401)
	access = field(t, next, "access_token")
	requestTo(t, c, "/mcp", access, spaces, 200)
	c.Space = func(context.Context, string, string) (Space, error) { return Space{}, errInvalid }
	if strings.Contains(requestTo(t, c, "/mcp", access, spaces, 200), "Home") {
		t.Fatal("membership not checked")
	}
	requestTo(t, c, "/mcp/disconnect", "browser", request{ID: id}, 200)
	requestTo(t, c, "/mcp", access, spaces, 401)
}

func TestDiscoveryAndRefusals(t *testing.T) {
	c := fixture()
	c.Register(func(method, path string, _ http.HandlerFunc) {
		if method == "GET" {
			requestTo(t, c, path, "", nil, 200)
		}
	})
	requestTo(t, c, "/mcp", "bad", "{}", 401)
	requestTo(t, c, "/mcp", "browser", "{}", 403)
	requestTo(t, c, "/mcp/register", "", map[string]any{"redirect_uris": []string{clients[clientID].redirect}}, 201)
	requestTo(t, c, "/mcp/register", "", `{"redirect_uris":["https://invalid.example"]}`, 400)
	requestTo(t, c, "/mcp/grants", "", request{}, 403)
	requestTo(t, c, "/mcp/grants", "other", request{}, 401)
	requestTo(t, c, "/mcp/grants", "browser", request{Cursor: "!"}, 400)
	requestTo(t, c, "/mcp/consent", "browser", request{Query: "bad"}, 400)
	requestTo(t, c, "/mcp/consent", "browser", request{Query: query().Encode()}, 400)
	q := query()
	q.Del("scope")
	in := request{Query: q.Encode(), Spaces: map[string]string{"one": "write"}}
	requestTo(t, c, "/mcp/consent", "browser", in, 403)
	q.Set("scope", "bad")
	if _, err := authorization(q.Encode()); err == nil {
		t.Fatal("bad scope")
	}
	q.Set("scope", writeScope)
	if _, err := authorization(q.Encode()); err == nil {
		t.Fatal("without read")
	}
	requestTo(t, c, "/mcp/token", "", url.Values{"client_id": {"A", "B"}}, 400)
	requestTo(t, c, "/mcp/disconnect", "browser", request{ID: rand.Text()}, 400)
	requestTo(t, c, "/unknown", "", nil, 404)
	c.OriginSecret = nil
	requestTo(t, c, "/mcp", "", nil, 404)
}

func TestRevoke(t *testing.T) {
	c := fixture()
	tokens := requestTo(t, c, "/mcp/token", "", consent(t, c), 200)
	access := field(t, tokens, "access_token")
	v := url.Values{"client_id": {"other"}, "token": {access}}
	requestTo(t, c, "/mcp/revoke", "", v, 200)
	requestTo(t, c, "/mcp", access, rpc("spaces_list", "{}"), 200)
	v.Set("client_id", clientID)
	requestTo(t, c, "/mcp/revoke", "", v, 200)
	requestTo(t, c, "/mcp", access, rpc("spaces_list", "{}"), 401)
	if (Grant{Owner: "a", Resource: Resource, Expires: time.Now()}).active(time.Now()) {
		t.Fatal("expired")
	}
}

func (unavailable) Get(context.Context, record.Record) error { return context.DeadlineExceeded }

type unavailable struct{ dal.DB }

func (unavailable) ExecuteQueryToRecordsReader(context.Context, dal.Query) (dal.RecordsReader, error) {
	return nil, errInvalid
}
func (unavailable) RunReadwriteTransaction(context.Context, dal.RWTxWorker, ...dal.TransactionOption) error {
	return context.DeadlineExceeded
}

func TestUnavailable(t *testing.T) {
	c := fixture()
	ctx := t.Context()
	token := field(t, requestTo(t, c, "/mcp/token", "", consent(t, c), 200), "access_token")
	id, _ := splitToken(token, "a")
	owner := c.Verify
	c.Verify = func(context.Context, string) (string, error) { return "stranger", nil }
	requestTo(t, c, "/mcp/disconnect", "browser", request{ID: id}, 400)
	c.Verify = owner
	spaces := c.Spaces
	c.Spaces = func(context.Context, string) ([]Space, error) { return nil, errInvalid }
	requestTo(t, c, "/mcp/grants", "browser", request{}, 200)
	if got := requestTo(t, c, "/mcp/grants", "browser", request{}, 200); !strings.Contains(got, `"spaces":[]`) || !strings.Contains(got, id) {
		t.Fatal("owner cannot disconnect during membership outage")
	}
	requestTo(t, c, "/mcp/grants", "browser", request{Query: query().Encode()}, 503)
	c.Space = func(context.Context, string, string) (Space, error) {
		return Space{}, errors.New("membership unavailable")
	}
	requestTo(t, c, "/mcp", token, rpc("spaces_list", "{}"), 503)
	c.Spaces = spaces
	requestTo(t, c, "/mcp/revoke", "", url.Values{"token": {"malformed"}}, 200)
	v := consent(t, c)
	c.Store = GrantStore{DB: unavailable{}}
	requestTo(t, c, "/mcp/disconnect", "browser", request{ID: "bad"}, 400)
	requestTo(t, c, "/mcp/disconnect", "browser", request{ID: id}, 503)
	requestTo(t, c, "/mcp/token", "", v, 503)
	requestTo(t, c, "/mcp", token, rpc("spaces_list", "{}"), 503)
	requestTo(t, c, "/mcp/revoke", "", url.Values{"token": {token}}, 503)
	requestTo(t, c, "/mcp/grants", "browser", request{}, 503)
	requestTo(t, c, "/mcp/consent", "browser", request{Query: query().Encode(), Spaces: map[string]string{"one": "write"}}, 503)
	if _, err := c.Store.List(ctx, "user", "%"); err == nil {
		t.Fatal("invalid cursor")
	}
	if _, err := project("user", []record.Record{row(id, &Grant{Owner: "stranger"})}); err == nil {
		t.Fatal("leaked owner")
	}
	if bearer(httptest.NewRequest("GET", "/", nil)) != "" {
		t.Fatal("unexpected bearer")
	}
	tr := localTransport{permitted: map[string]string{"s": "write"}, invoke: func(string, *http.Request) (any, int) { return make(chan int), 200 }}
	if tr.allowed(httptest.NewRequest("GET", "/unknown", nil)) {
		t.Fatal("unknown route")
	}
	if _, err := tr.RoundTrip(httptest.NewRequest("GET", "/v0/listus/list?spaceID=s", nil)); err == nil {
		t.Fatal("invalid response")
	}
}

func TestReplay(t *testing.T) {
	c := fixture()
	v := consent(t, c)
	issued := requestTo(t, c, "/mcp/token", "", v, 200)
	requestTo(t, c, "/mcp/token", "", v, 400)
	requestTo(t, c, "/mcp", field(t, issued, "access_token"), rpc("spaces_list", "{}"), 401)
	issued = requestTo(t, c, "/mcp/token", "", consent(t, c), 200)
	refresh := url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {field(t, issued, "refresh_token")}}
	next := requestTo(t, c, "/mcp/token", "", refresh, 200)
	access := field(t, next, "access_token")
	id, _ := splitToken(access, "a")
	forged, _ := issue("r", id)
	old := refresh.Get("refresh_token")
	refresh.Set("refresh_token", forged)
	requestTo(t, c, "/mcp/token", "", refresh, 400)
	requestTo(t, c, "/mcp", access, rpc("spaces_list", "{}"), 200)
	refresh.Set("refresh_token", old)
	requestTo(t, c, "/mcp/token", "", refresh, 400)
	requestTo(t, c, "/mcp", access, rpc("spaces_list", "{}"), 401)
	expired := consent(t, c)
	id, _ = splitToken(expired.Get("code"), "c")
	if err := c.Store.Update(t.Context(), id, func(g *Grant) error { g.CodeUntil = time.Time{}; return nil }); err != nil {
		t.Fatal(err)
	}
	requestTo(t, c, "/mcp/token", "", expired, 400)
}

func TestHostedWrites(t *testing.T) {
	c := fixture()
	q := query()
	q.Set("scope", readScope+" "+writeScope)
	v := grantFor(t, c, q, "write")
	v.Set("scope", writeScope+" "+readScope)
	response := requestTo(t, c, "/mcp/token", "", v, 200)
	if strings.Contains(response, "refresh_token") {
		t.Fatal("unexpected offline access")
	}
	access := field(t, response, "access_token")
	for i, op := range []struct{ name, path, input, answer string }{
		{"list_items_add", "listus/list_items_create", `"list_id":"buy!groceries","items":[{"title":"milk"}]`, `{"items":[{"id":"a","title":"milk"}]}`},
		{"list_items_set_done", "listus/list_items_set_is_done", `"list_id":"buy!groceries","item_ids":["a"],"done":true`, `{"items":[{"id":"a","title":"milk","isDone":true}]}`},
		{"event_create", "happenings/create_happening", `"title":"Trip","start":"2027-01-15T10:00","end":"2027-01-15T11:00","time_zone":"Europe/Dublin"`, `{"id":"event","dbo":{"title":"Trip","slots":{"s1":{"start":{"date":"2027-01-15","time":"10:00"},"end":{"time":"11:00"},"timeZone":"Europe/Dublin"}}}}`},
		{"asset_save", "assetus/create_asset", `"name":"Car","category":"vehicles"`, `{"id":"car","asset":{"name":"Car"},"revision":"r1"}`},
		{"asset_save", "assetus/patch_asset", `"asset_id":"car","revision":"r1","notes":"changed"`, `{"id":"car","asset":{"name":"Car","notes":"changed"},"revision":"r2"}`},
	} {
		id := "f5283069-4247-49b0-809c-5f94f73125c" + string(rune('0'+i))
		calls := 0
		c.Invoke = func(owner string, r *http.Request) (any, int) {
			var in struct{ SpaceID, RequestID string }
			if owner != "user" || r.Method != "POST" || r.URL.Path != "/v0/"+op.path || json.NewDecoder(r.Body).Decode(&in) != nil || in.SpaceID != "one" || in.RequestID != id {
				panic("incorrect hosted write")
			}
			calls++
			return json.RawMessage(op.answer), 200
		}
		got := requestTo(t, c, "/mcp", access, rpc(op.name, `{"space_id":"one","operation_id":"`+id+`",`+op.input+`}`), 200)
		if calls != 1 || !strings.Contains(got, "structuredContent") || strings.Contains(got, `"isError":true`) {
			t.Fatalf("%s: %d calls, %.300s", op.path, calls, got)
		}
	}
}

func TestConsentOrder(t *testing.T) {
	c := fixture()
	c.Spaces = func(context.Context, string) ([]Space, error) {
		return []Space{{ID: "g", Type: "group", Title: "Family"}, {ID: "p", Type: "personal"}, {ID: "f", Type: "family"}}, nil
	}
	raw := requestTo(t, c, "/mcp/grants", "browser", request{Query: query().Encode()}, 200)
	var body struct {
		Spaces []Space `json:"spaces"`
	}
	if json.Unmarshal([]byte(raw), &body) != nil || len(body.Spaces) != 3 || body.Spaces[0].ID != "f" || body.Spaces[1].ID != "p" || body.Spaces[2].ID != "g" {
		t.Fatal(raw)
	}
}
