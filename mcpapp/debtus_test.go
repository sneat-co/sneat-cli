package mcpapp

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type grantCounter struct {
	Store
	reads int
}

func (s *grantCounter) Get(ctx context.Context, id string) (Grant, error) {
	s.reads++
	return s.Store.Get(ctx, id)
}

func redeem(t *testing.T, c Config, in request) string {
	t.Helper()
	redirect := field(t, requestTo(t, c, "/mcp/consent", "browser", in, 200), "redirect")
	u, err := url.Parse(redirect)
	if err != nil {
		t.Fatal(err)
	}
	params := url.Values{
		"client_id": {clientID}, "redirect_uri": {clients[clientID].redirect}, "code": {u.Query().Get("code")},
		"code_verifier": {strings.Repeat("x", 50)}, "resource": {Resource}, "grant_type": {"authorization_code"},
	}
	return field(t, requestTo(t, c, "/mcp/token", "", params, 200), "access_token")
}

func TestDebtusIsSeparateAndOffByDefault(t *testing.T) {
	c := fixture()
	in := request{Query: query().Encode(), Debtus: map[string]string{"one": "write"}}
	requestTo(t, c, "/mcp/consent", "browser", in, 403)

	var registered int
	var previous []byte
	var exposedAccess, exposedTitles map[string]string
	c.RegisterDebtus = func(server *mcp.Server, owner string, access map[string]string, key []byte, titles map[string]string) {
		t.Helper()
		if owner != "user" || len(key) != 32 || bytes.Equal(key, c.OriginSecret) {
			t.Fatal("incorrect identity or signing key")
		}
		if previous != nil && !bytes.Equal(previous, key) {
			t.Fatal("review key changed within one connection")
		}
		previous = key
		registered++
		exposedAccess, exposedTitles = access, titles
		mcp.AddTool(server, &mcp.Tool{Name: "debtus_review"}, func(_ context.Context, _ *mcp.CallToolRequest, in struct {
			SpaceID string `json:"space_id"`
		}) (*mcp.CallToolResult, any, error) {
			if access[in.SpaceID] != "write" {
				return nil, nil, fmt.Errorf("Debtus write access required")
			}
			return nil, map[string]string{"title": titles[in.SpaceID]}, nil
		})
	}
	old := field(t, requestTo(t, c, "/mcp/token", "", consent(t, c), 200), "access_token")
	requestTo(t, c, "/mcp", old, rpc("spaces_list", "{}"), 200)
	if registered != 0 {
		t.Fatal("legacy consent expanded")
	}

	q := query()
	q.Set("scope", readScope)
	denied := in
	denied.Query = q.Encode()
	requestTo(t, c, "/mcp/consent", "browser", denied, 403)
	both := in
	both.Spaces = map[string]string{"one": "read"}
	requestTo(t, c, "/mcp/consent", "browser", both, 200)
	both = in
	both.Debtus = map[string]string{"unknown": "read"}
	requestTo(t, c, "/mcp/consent", "browser", both, 403)
	access := redeem(t, c, in)
	got := requestTo(t, c, "/mcp", access, rpc("spaces_list", "{}"), 200)
	if !strings.Contains(got, `"debtus":"write"`) || !strings.Contains(got, `"access":"none"`) {
		t.Fatal(got)
	}
	if len(exposedAccess) != 0 || len(exposedTitles) != 0 {
		t.Fatal("Space discovery supplied write access to an extension")
	}
	c.Invoke = func(string, *http.Request) (any, int) { panic("debt-only grant accessed general data") }
	requestTo(t, c, "/mcp", access, rpc("lists_list", `{"space_id":"one"}`), 200)
	got = requestTo(t, c, "/mcp", access, rpc("debtus_review", `{"space_id":"one"}`), 200)
	if !strings.Contains(got, `"title":"Home"`) || !reflect.DeepEqual(exposedAccess, map[string]string{"one": "write"}) ||
		!reflect.DeepEqual(exposedTitles, map[string]string{"one": "Home"}) {
		t.Fatalf("incorrect live extension scope: %s %v %v", got, exposedAccess, exposedTitles)
	}
	got = requestTo(t, c, "/mcp", access, rpc("debtus_review", `{"space_id":"two"}`), 200)
	if !strings.Contains(got, `"isError":true`) || len(exposedAccess) != 0 {
		t.Fatal("Debtus inherited permission to another Space")
	}
	got = requestTo(t, c, "/mcp", access, rpc("debtus_review", "{}"), 200)
	if !strings.Contains(got, `"isError":true`) || len(exposedAccess) != 0 {
		t.Fatal("Debtus was called without an authorized Space hint")
	}
	c.Space = func(context.Context, string, string) (Space, error) { return Space{}, errInvalid }
	got = requestTo(t, c, "/mcp", access, rpc("debtus_review", `{"space_id":"one"}`), 200)
	if !strings.Contains(got, `"isError":true`) || len(exposedAccess) != 0 {
		t.Fatal("stale membership authorized a Debtus review")
	}
	if got = requestTo(t, c, "/mcp/grants", "browser", request{}, 200); !strings.Contains(got, `"debtus":{"one":"write"}`) {
		t.Fatalf("connection projection omitted Debtus consent: %s", got)
	}
	c.Spaces = func(context.Context, string) ([]Space, error) {
		spaces := []Space{{ID: "one"}}
		for i := range 100 {
			spaces = append(spaces, Space{ID: strconv.Itoa(i)})
		}
		return spaces, nil
	}
	in.Spaces = map[string]string{}
	for i := range 100 {
		in.Spaces[strconv.Itoa(i)] = "read"
	}
	requestTo(t, c, "/mcp/consent", "browser", in, 400)
}

func TestHostedSpaceReadsAreLimitedToTheRequestedGrant(t *testing.T) {
	c := fixture()
	var consentReads int
	c.Spaces = func(context.Context, string) ([]Space, error) {
		consentReads++
		spaces := []Space{{ID: "one", Type: "family"}, {ID: "two", Type: "personal"}}
		for i := range 1000 {
			spaces = append(spaces, Space{ID: "unrelated_" + strconv.Itoa(i), Type: "group"})
		}
		return spaces, nil
	}
	var calls []string
	c.Space = func(_ context.Context, owner, id string) (Space, error) {
		if owner != "user" {
			t.Fatal("incorrect actor")
		}
		calls = append(calls, id)
		if id == "one" {
			return Space{ID: id, Type: "family", Title: "Home"}, nil
		}
		if id != "two" {
			t.Fatalf("unrelated membership lookup for %s", id)
		}
		return Space{ID: id, Type: "personal"}, nil
	}
	var titles map[string]string
	c.RegisterDebtus = func(_ *mcp.Server, _ string, _ map[string]string, _ []byte, currentTitles map[string]string) {
		titles = currentTitles
	}
	counter := &grantCounter{Store: c.Store}
	c.Store = counter
	in := request{Query: query().Encode(), Spaces: map[string]string{"one": "write"}, Debtus: map[string]string{"two": "read"}}
	access := redeem(t, c, in)
	counter.reads = 0

	for _, body := range []string{
		`{"jsonrpc":"2.0","id":9,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":9,"method":"resources/list"}`,
		rpc("debtus_balance", `{"space_id":"one"}`),
		rpc("debtus_confirm", `{"space_id":"two"}`),
		rpc("lists_list", `{"space_id":"two"}`),
		rpc("unknown_tool", `{"space_id":"one"}`),
	} {
		requestTo(t, c, "/mcp", access, body, 200)
	}
	if len(calls) != 0 || consentReads != 1 || counter.reads != 6 {
		t.Fatalf("unexpected reads before an authorized tool: spaces=%v consent=%d grants=%d", calls, consentReads, counter.reads)
	}
	requestTo(t, c, "/mcp", access, rpc("debtus_balance", `{"space_id":"two"}`), 200)
	if !reflect.DeepEqual(calls, []string{"two"}) || !reflect.DeepEqual(titles, map[string]string{"two": "personal"}) ||
		counter.reads != 7 {
		t.Fatalf("incorrect direct-cost or title fallback: %v %v grant reads=%d", calls, titles, counter.reads)
	}
	requestTo(t, c, "/mcp", access, rpc("lists_list", `{"space_id":"one"}`), 200)
	got := requestTo(t, c, "/mcp", access, rpc("spaces_list", "{}"), 200)
	if !reflect.DeepEqual(calls, []string{"two", "one", "one", "two"}) || consentReads != 1 || counter.reads != 9 ||
		!strings.Contains(got, `"default_space_id":"one"`) || strings.Contains(got, "unrelated") {
		t.Fatalf("incorrect membership scope, Family default or grant reads: %v %s", calls, got)
	}
}
