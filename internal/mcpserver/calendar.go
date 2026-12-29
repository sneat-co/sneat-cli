package mcpserver

import (
	"context"
	_ "embed"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Changing the resource URI invalidates cached views in hosts.
const calendarURI = "ui://sneat/calendar-1.html"
const appMIME = "text/html;profile=mcp-app"

//go:embed calendar.html
var calendarView string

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
	m.AddResource(&mcp.Resource{URI: calendarURI, Name: "Sneat calendar", MIMEType: appMIME}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
			URI: calendarURI, MIMEType: appMIME, Text: calendarView,
			Meta: mcp.Meta{"ui": map[string]any{
				"prefersBorder": true,
				"csp":           map[string]any{"connectDomains": []string{}, "resourceDomains": []string{}},
			}, "openai/widgetCSP": map[string]any{"connect_domains": []string{}, "resource_domains": []string{}, "redirect_domains": []string{"https://sneat.app"}}},
		}}}, nil
	})
}
