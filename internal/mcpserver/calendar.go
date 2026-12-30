package mcpserver

import (
	"context"
	_ "embed"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Changing the resource URI invalidates cached views in hosts.
const calendarURI = "ui://sneat/calendar-2.html"

// EditorURI presents contact search, contact profiles and happening details.
const EditorURI = "ui://sneat/editor-1.html"
const appMIME = "text/html;profile=mcp-app"

//go:embed calendar.html
var calendarView string

//go:embed editor.html
var editorView string

//go:embed editor.js
var editorScript string

//go:embed editor.css
var editorStyle string

func viewMetadata(name string) mcp.Meta {
	if name != "event_create" && name != "events_list" {
		return nil
	}
	return mcp.Meta{
		"ui":                    map[string]any{"resourceUri": calendarURI},
		"openai/outputTemplate": calendarURI,
	}
}

func registerCalendar(m *mcp.Server) {
	registerView(m, calendarURI, "Sneat calendar", calendarView)
}

func RegisterEditor(m *mcp.Server) {
	registerView(m, EditorURI, "Sneat editor", editorView)
}

func registerView(m *mcp.Server, uri, name, template string) {
	view := strings.NewReplacer("/* editorStyles */", editorStyle, "/* editorScript */", editorScript).Replace(template)
	m.AddResource(&mcp.Resource{URI: uri, Name: name, MIMEType: appMIME}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
			URI: uri, MIMEType: appMIME, Text: view,
			Meta: mcp.Meta{"ui": map[string]any{
				"prefersBorder": true,
				"csp":           map[string]any{"connectDomains": []string{}, "resourceDomains": []string{}},
			}, "openai/widgetCSP": map[string]any{"connect_domains": []string{}, "resource_domains": []string{}, "redirect_domains": []string{"https://sneat.app"}}},
		}}}, nil
	})
}
