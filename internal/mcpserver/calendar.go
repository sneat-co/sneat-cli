package mcpserver

import (
	"context"
	_ "embed"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Changing the resource URI invalidates cached views in hosts.
const calendarURI = "ui://sneat/calendar-13.html"

// CalendarURI lets hosted app-only tools link to the saved-event card.
const CalendarURI = calendarURI

// EditorURI presents contact search, contact profiles and happening details.
const EditorURI = "ui://sneat/editor-2.html"
const appMIME = "text/html;profile=mcp-app"

//go:embed calendar.html
var calendarView string

//go:embed calendar-compose.js
var calendarCompose string

//go:embed calendar-upcoming.js
var calendarUpcoming string

//go:embed calendar-saved-event.js
var calendarSavedEvent string

// CurrencyCountries builds the native country picker from the browser's locale
// data. The host resolves currency separately and checks the chosen code.
//
//go:embed currency-countries.js
var CurrencyCountries string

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
		"ui": map[string]any{
			"resourceUri": calendarURI,
			"visibility":  []string{"model", "app"},
		},
		"openai/outputTemplate":   calendarURI,
		"openai/widgetAccessible": true,
	}
}

func registerCalendar(m *mcp.Server) {
	view := strings.NewReplacer("/* calendarCompose */", calendarCompose, "/* calendarUpcoming */", calendarUpcoming,
		"/* calendarSavedEvent */", calendarSavedEvent, "/* currencyCountries */", CurrencyCountries).Replace(calendarView)
	registerView(m, calendarURI, "Sneat calendar", view)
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
