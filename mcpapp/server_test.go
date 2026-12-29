package mcpapp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/dalgo/adapters/dalgo2memory"
	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
)

const clientID = "sneat-chatgpt"
const fakeOrigin = "01234567890123456789012345678901"

func fixture() Config {
	return Config{OriginSecret: []byte(fakeOrigin), Store: GrantStore{DB: dalgo2memory.New(dalgo2memory.FirestoreProfile())},
		Verify: func(_ context.Context, s string) (string, error) {
			if s == "browser" {
				return "user", nil
			}
			return "", errInvalid
		},
		Spaces: func(context.Context, string) ([]Space, error) {
			return []Space{{ID: "one", Title: "Home", Type: "family"}, {ID: "two", Title: "Private", Type: "group"}}, nil
		},
		Invoke: func(uid string, r *http.Request) (any, int) {
			if uid != "user" || r.Header.Get("Authorization") != "" {
				panic("identity boundary")
			}
			return map[string]any{"lists": []any{}}, 200
		}}
}

func requestTo(t *testing.T, c Config, path, token string, body any, code int) string {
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
	q := query()
	in := request{Query: q.Encode(), Spaces: map[string]string{"one": "read"}}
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
	tokens := requestTo(t, c, "/mcp/token", "", grant, 200)
	requestTo(t, c, "/mcp/token", "", grant, 400)
	access := field(t, tokens, "access_token")
	id, _ := splitToken(access, "a")
	check := func(raw, want string) {
		t.Helper()
		if !strings.Contains(raw, want) {
			t.Fatalf("want %s in %.350s", want, raw)
		}
	}
	spaces := rpc("spaces_list", "{}")
	check(requestTo(t, c, "/mcp", "", spaces, 200), "mcp/www_authenticate")
	check(requestTo(t, c, "/mcp", "", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, 200), "securitySchemes")
	got := requestTo(t, c, "/mcp", access, spaces, 200)
	check(got, "Home")
	if strings.Contains(got, "Private") {
		t.Fatal("unselected space leaked")
	}
	check(requestTo(t, c, "/mcp", access, rpc("lists_list", `{"space_id":"one"}`), 200), "lists")
	check(requestTo(t, c, "/mcp", access, rpc("lists_list", `{"space_id":"two"}`), 200), `"isError":true`)
	check(requestTo(t, c, "/mcp", access, rpc("list_items_add", `{"space_id":"one","list_id":"buy!groceries","items":[{"title":"milk"}],"operation_id":"16426df6-a23d-4166-8a91-a573abdc355a"}`), 200), `"isError":true`)
	list := requestTo(t, c, "/mcp/grants", "browser", request{}, 200)
	check(list, id)
	if strings.Contains(list, "Hash") {
		t.Fatal("private fields returned")
	}
	requestTo(t, c, "/mcp/grants", "browser", request{Cursor: id}, 200)
	refresh := url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID}, "resource": {Resource}, "refresh_token": {field(t, tokens, "refresh_token")}}
	next := requestTo(t, c, "/mcp/token", "", refresh, 200)
	requestTo(t, c, "/mcp/token", "", refresh, 400)
	requestTo(t, c, "/mcp", access, spaces, 401)
	access = field(t, next, "access_token")
	requestTo(t, c, "/mcp", access, spaces, 200)
	c.Spaces = func(context.Context, string) ([]Space, error) { return nil, nil }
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
	requestTo(t, c, "/mcp/grants", "browser", request{}, 503)
	requestTo(t, c, "/mcp", token, rpc("spaces_list", "{}"), 503)
	c.Spaces = spaces
	requestTo(t, c, "/mcp/revoke", "", url.Values{"token": {"malformed"}}, 200)
	c.Store = GrantStore{DB: unavailable{}}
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
