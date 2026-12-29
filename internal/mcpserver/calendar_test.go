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
