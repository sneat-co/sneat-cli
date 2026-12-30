package mcpserver

import (
	"reflect"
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
		if want && (!reflect.DeepEqual(ui["visibility"], []any{"model", "app"}) || tool.Meta["openai/widgetAccessible"] != true) {
			t.Fatalf("calendar UI cannot call %s: %v", tool.Name, tool.Meta)
		}
	}
	res, err := client.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: calendarURI})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Contents) != 1 || res.Contents[0].MIMEType != appMIME || !strings.Contains(res.Contents[0].Text, "ui/update-model-context") || !strings.Contains(res.Contents[0].Text, "function saveDraft(") {
		t.Fatal("missing MCP App")
	}
}

func TestHostedCalendarSpaceAndValidation(t *testing.T) {
	client, _ := connect(t, Options{Hosted: true, HostedSavedEventAvailable: true, API: newFakeAPI(), KnownSpaces: []Space{
		{ID: "f1", Type: "family", Title: "Sample Space", Access: "write"},
	}})
	for _, text := range []string{
		"Do not call event_create again",
		"Who’s this for, and is there an expected cost? Pick people and add the total in the card.",
		"ask only about missing fields whose event-specific saved_event_setup flags are true",
		"Chat answers do not save details",
	} {
		if got := client.InitializeResult(); !strings.Contains(got.Instructions, text) {
			t.Fatalf("expected saved-event guidance %q", text)
		}
	}
	checkSpace := func(name string, input map[string]any) {
		t.Helper()
		res, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: input})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %v", name, res, err)
		}
		if got := res.StructuredContent.(map[string]any); got["space_title"] != "Sample Space" || got["access"] != "write" {
			t.Fatalf("%s: unexpected Space projection %v", name, got)
		}
	}
	checkSpace("events_list", good("events_list", nil))
	const id = "16426df6-a23d-4166-8a91-a573abdc355a"
	checkSpace("event_create", good("event_create", args{"operation_id": id}))
	res, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "event_create", Arguments: good("event_create", args{"operation_id": id, "title": " "})})
	if err != nil || !res.IsError || res.Meta["sneat_event_create_error"] != string(KindInvalid) {
		t.Fatalf("unexpected event creation error: %v %v", res, err)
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
