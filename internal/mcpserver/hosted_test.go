package mcpserver

import (
	"maps"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestHostedRetryAcrossReplicas(t *testing.T) {
	const id = "16426df6-a23d-4166-8a91-a573abdc355a"
	api := newFakeAPI()
	for range 2 {
		c, _ := connect(t, Options{API: api, Hosted: true, KnownSpaces: api.spaces})
		for _, name := range []string{"list_items_add", "list_items_set_done", "event_create", "asset_save"} {
			in := maps.Clone(goodCalls[name])
			for _, bad := range []string{"", "wrong"} {
				if bad != "" {
					in["operation_id"] = bad
				}
				r, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: in})
				if err == nil && !r.IsError {
					t.Fatal("missing or malformed operation ID accepted")
				}
			}
			in["operation_id"] = id
			if text, failed := call(t, c, name, in); failed {
				t.Fatal(text)
			}
		}
	}
	if len(api.requestIDs) != 8 {
		t.Fatal(api.requestIDs)
	}
	for _, got := range api.requestIDs {
		if got != id {
			t.Fatal("operation ID changed")
		}
	}
}
