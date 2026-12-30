package mcpserver

import (
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCalendarUI(t *testing.T) {
	client, _ := connect(t, Options{API: newFakeAPI()})
	tools, err := client.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		ui, ok := tool.Meta["ui"].(map[string]any)
		want := tool.Name == "events_list" || tool.Name == "event_create"
		if ok != want || ok && ui["resourceUri"] != calendarURI {
			t.Fatalf("unexpected UI for %s", tool.Name)
		}
	}
	res, err := client.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: calendarURI})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Contents) != 1 || res.Contents[0].MIMEType != appMIME || !strings.Contains(res.Contents[0].Text, "ui/update-model-context") {
		t.Fatal("missing MCP App")
	}
}

func TestHostedSpaceProjectionAndEditorResource(t *testing.T) {
	api := newFakeAPI()
	api.spaces = []Space{{ID: "one", Type: "family"}, {ID: "two", Type: "family"}}
	client, _ := connect(t, Options{Hosted: true, API: api, KnownSpaces: []Space{
		{ID: "one", Type: "family", Access: "none", Calendar: "write"},
		{ID: "two", Type: "family", Access: "read", Contacts: "write", Budget: "read"},
	}})
	out, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "spaces_list", Arguments: map[string]any{}})
	if err != nil || out.IsError {
		t.Fatalf("%v %v", out, err)
	}
	scope := out.StructuredContent.(map[string]any)
	if scope["default_space_id"] != "two" {
		t.Fatal(scope)
	}
	m := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "0.0.0"}, nil)
	RegisterEditor(m)
}

func TestSavedDefaultNeedsCurrentGeneralAccess(t *testing.T) {
	api := newFakeAPI()
	api.spaces = []Space{{ID: "one", Type: "family"}, {ID: "two", Type: "personal"}}
	opts := Options{
		Hosted: true, HostedContactsAvailable: true, API: api, DefaultSpaceID: "two",
		KnownSpaces: []Space{{ID: "one", Access: "read"}, {ID: "two", Access: "read"}},
	}
	session, _ := connect(t, opts)
	if text, failed := call(t, session, "spaces_list", nil); failed || !strings.Contains(text, `"default_space_id":"two"`) {
		t.Fatal(text)
	}

	opts.KnownSpaces[1] = Space{ID: "two", Contacts: "read"}
	session, _ = connect(t, opts)
	if text, failed := call(t, session, "spaces_list", nil); failed ||
		strings.Contains(text, `"default_space_id"`) || !strings.Contains(text, `"default_space_unavailable":true`) {
		t.Fatal(text)
	}
}
