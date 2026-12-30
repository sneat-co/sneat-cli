package mcpapp

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestHostedSpaceGitHubStatus(t *testing.T) {
	c := fixture()
	c.Spaces = func(context.Context, string) ([]Space, error) {
		return []Space{
			{ID: "fam", Title: "Home", Type: "family"},
			{ID: "pers", Title: "Me", Type: "personal"},
			{ID: "debt_only", Title: "Loans", Type: "group"},
			{ID: "unshared", Title: "Secret", Type: "group"},
		}, nil
	}
	c.Space = func(_ context.Context, _, id string) (Space, error) {
		for _, s := range []Space{
			{ID: "fam", Title: "Home", Type: "family"},
			{ID: "pers", Title: "Me", Type: "personal"},
			{ID: "debt_only", Title: "Loans", Type: "group"},
			{ID: "unshared", Title: "Secret", Type: "group"},
		} {
			if s.ID == id {
				return s, nil
			}
		}
		return Space{}, errInvalid
	}
	c.RegisterDebtus = func(*mcp.Server, string, map[string]string, []byte, map[string]string) {}

	var calls []string
	var statusResp any
	statusCode := 200
	c.Invoke = func(uid string, r *http.Request) (any, int) {
		if uid != "user" || r.Header.Get("Authorization") != "" {
			t.Fatalf("identity boundary broken: uid=%q", uid)
		}
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		if r.URL.Path == "/v0/listus/lists" {
			return map[string]any{"lists": []any{}}, 200
		}
		return statusResp, statusCode
	}

	access := redeem(t, c, request{
		Query:  query().Encode(),
		Spaces: map[string]string{"fam": "read", "pers": "write"},
		Debtus: map[string]string{"debt_only": "read"},
	})

	// Family and Personal Space links, plus only GET /v0/ovdb/repo_saving is called.
	for _, tc := range []struct {
		name     string
		spaceID  string
		resp     map[string]any
		wantURL  string
		wantText []string
	}{
		{
			name:    "family off admin",
			spaceID: "fam",
			resp:    map[string]any{"state": "off", "canManage": true, "waiting": false},
			wantURL: "https://sneat.app/space/family/fam/settings/data-storage",
			wantText: []string{
				"Not connected",
				"You can open setup_url",
			},
		},
		{
			name:    "family off member",
			spaceID: "fam",
			resp:    map[string]any{"state": "off", "canManage": false, "waiting": false},
			wantURL: "https://sneat.app/space/family/fam/settings/data-storage",
			wantText: []string{
				"Not connected",
				"An admin of the Space can",
			},
		},
		{
			name:    "personal on",
			spaceID: "pers",
			resp: map[string]any{
				"state":         "on",
				"canManage":     true,
				"repository":    map[string]any{"fullName": "alice/personal", "url": "https://github.com/alice/personal"},
				"lastSavedAt":   "2027-01-10T09:30:00Z",
				"lastCommitURL": "https://github.com/alice/personal/commit/123",
				"waiting":       false,
			},
			wantURL: "https://sneat.app/space/personal/pers/settings/data-storage",
			wantText: []string{
				"Saving automatically",
				"alice/personal",
				"2027-01-10T09:30:00Z",
				"https://github.com/alice/personal/commit/123",
			},
		},
		{
			name:    "family stopped no_access member",
			spaceID: "fam",
			resp:    map[string]any{"state": "stopped", "canManage": false, "waiting": true, "reason": "no_access"},
			wantURL: "https://sneat.app/space/family/fam/settings/data-storage",
			wantText: []string{
				"Saving stopped",
				"no longer has write access",
				"An admin of the Space",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls = nil
			statusResp, statusCode = tc.resp, 200
			raw := requestTo(t, c, "/mcp", access, rpc("space_github_status", `{"space_id":"`+tc.spaceID+`"}`), 200)
			if strings.Contains(raw, `"isError":true`) {
				t.Fatalf("unexpected error: %s", raw)
			}
			if !reflect.DeepEqual(calls, []string{"GET /v0/ovdb/repo_saving?spaceID=" + tc.spaceID}) {
				t.Fatalf("unexpected product calls: %v", calls)
			}
			if !strings.Contains(raw, tc.wantURL) {
				t.Errorf("missing setup_url %q in %s", tc.wantURL, raw)
			}
			for _, want := range tc.wantText {
				if !strings.Contains(raw, want) {
					t.Errorf("missing %q in %s", want, raw)
				}
			}
		})
	}

	// Missing hosted general permission: unshared space and debt-only space must not invoke backend.
	for _, id := range []string{"unshared", "debt_only"} {
		calls = nil
		raw := requestTo(t, c, "/mcp", access, rpc("space_github_status", `{"space_id":"`+id+`"}`), 200)
		if !strings.Contains(raw, `"isError":true`) || len(calls) != 0 {
			t.Fatalf("space %s without general read reached backend or succeeded: calls=%v raw=%s", id, calls, raw)
		}
	}

	// Backend 403 forbidden.
	calls = nil
	statusResp, statusCode = map[string]string{"error": "forbidden"}, 403
	raw := requestTo(t, c, "/mcp", access, rpc("space_github_status", `{"space_id":"fam"}`), 200)
	if !strings.Contains(raw, `"isError":true`) || !strings.Contains(raw, "no such Space, or this person has no access") {
		t.Fatalf("403 not handled: %s", raw)
	}

	// Older server 404: reports not available yet, and other tools keep working.
	calls = nil
	statusResp, statusCode = nil, 404
	raw = requestTo(t, c, "/mcp", access, rpc("space_github_status", `{"space_id":"fam"}`), 200)
	if !strings.Contains(raw, `"isError":true`) || !strings.Contains(raw, "Saving to GitHub is not available yet") {
		t.Fatalf("404 not handled: %s", raw)
	}
	other := requestTo(t, c, "/mcp", access, rpc("lists_list", `{"space_id":"fam"}`), 200)
	if strings.Contains(other, `"isError":true`) || !strings.Contains(other, `"lists"`) {
		t.Fatalf("lists_list failed after 404: %s", other)
	}

	// Hosted tool discovery exposes space_github_status as read-only OAuth scope.
	listed := requestTo(t, c, "/mcp", access, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, 200)
	var envelope struct {
		Result struct {
			Tools []struct {
				Name string         `json:"name"`
				Meta map[string]any `json:"_meta"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(listed), &envelope); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range envelope.Result.Tools {
		if tool.Name == "space_github_status" {
			found = true
			rawMeta, _ := json.Marshal(tool.Meta)
			if !strings.Contains(string(rawMeta), readScope) || strings.Contains(string(rawMeta), writeScope) {
				t.Errorf("unexpected scopes for space_github_status: %s", rawMeta)
			}
		}
	}
	if !found {
		t.Fatal("space_github_status missing from hosted tools/list")
	}
}
