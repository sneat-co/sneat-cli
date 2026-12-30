package mcpapp

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestNewConsentSuggestions(t *testing.T) {
	family := Space{ID: "f", Type: "family", Title: "Home"}
	private := Space{ID: "p", Type: "private", Title: "Archive"}
	other := Space{ID: "g", Type: "group", Title: "Family"}
	tests := []struct {
		name   string
		spaces []Space
		write  bool
		want   map[string]string
	}{
		{"both types", []Space{other, private, family}, true, map[string]string{"f": "write", "p": "write"}},
		{"read scope", []Space{other, private, family}, false, map[string]string{"f": "read", "p": "read"}},
		{"ambiguous family", []Space{family, {ID: "f2", Type: "family"}, private}, true, map[string]string{"p": "write"}},
		{"ambiguous personal", []Space{private, {ID: "p2", Type: "personal"}, family}, true, map[string]string{"f": "write"}},
		{"title only", []Space{other, {ID: "p2", Type: "group", Title: "Personal"}}, true, map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := fixture()
			c.Spaces = func(context.Context, string) ([]Space, error) { return tt.spaces, nil }
			q := query()
			if !tt.write {
				q.Set("scope", readScope)
			}
			in := request{Query: q.Encode()}
			raw := requestTo(t, c, "/mcp/grants", "browser", in, 200)
			var page struct {
				Suggestions map[string]string `json:"suggested_general_access"`
			}
			if err := json.Unmarshal([]byte(raw), &page); err != nil || !reflect.DeepEqual(page.Suggestions, tt.want) {
				t.Fatalf("want %v, got %v (%v)", tt.want, page.Suggestions, err)
			}
			if recorded, err := c.Store.List(t.Context(), "user", ""); err != nil || len(recorded) != 0 {
				t.Fatalf("loading suggestions created a grant: %v, %v", recorded, err)
			}
			// A posted consent must still choose what to share.
			requestTo(t, c, "/mcp/consent", "browser", in, 400)
		})
	}
}

func TestDefaultSpaceRequiresGeneralAccess(t *testing.T) {
	c := fixture()
	c.Contacts, _ = mockContacts(t)
	in := request{
		Query: query().Encode(), Spaces: map[string]string{"one": "read"},
		Contacts: map[string]string{"two": "read"},
	}
	for _, id := range []string{"two", "nonmember"} {
		in.DefaultSpaceID = id
		got := requestTo(t, c, "/mcp/consent", "browser", in, 403)
		if field(t, got, "error") != "invalid_default_space" {
			t.Fatalf("accepted a default without general access: %s", got)
		}
	}
	in.DefaultSpaceID = "two"
	in.Spaces["two"] = "read"
	c.Spaces = func(context.Context, string) ([]Space, error) {
		return []Space{{ID: "one", Type: "family"}}, nil
	}
	got := requestTo(t, c, "/mcp/consent", "browser", in, 403)
	if field(t, got, "error") != "invalid_space_access" {
		t.Fatalf("accepted a choice after loss of membership: %s", got)
	}
	page, err := c.Store.List(t.Context(), "user", "")
	if err != nil || len(page) != 0 {
		t.Fatalf("rejected consent created a grant: %v, %v", page, err)
	}
}

func TestHostedSpacePreferenceAndFamilyContacts(t *testing.T) {
	c := fixture()
	live := map[string]Space{
		"one": {ID: "one", Type: "family", Title: "Home"},
		"two": {ID: "two", Type: "private", Title: "Archive"},
	}
	c.Spaces = func(context.Context, string) ([]Space, error) {
		return []Space{live["one"], live["two"]}, nil
	}
	var checked [][]string
	c.SpacesByID = func(_ context.Context, owner string, ids []string) ([]Space, error) {
		if owner != "user" {
			t.Fatalf("membership checked for %q", owner)
		}
		checked = append(checked, append([]string(nil), ids...))
		var found []Space
		for _, id := range ids {
			if s, exists := live[id]; exists {
				found = append(found, s)
			}
		}
		return found, nil
	}
	var invoked []string
	c.Invoke = func(_ string, r *http.Request) (any, int) {
		invoked = append(invoked, r.URL.Query().Get("spaceID"))
		if r.URL.Path == "/v0/happenings/agenda" {
			return map[string]any{"happenings": []any{}}, 200
		}
		return map[string]any{"lists": []any{}}, 200
	}
	q := query()
	q.Set("scope", readScope)
	legacy := redeem(t, c, request{Query: q.Encode(), Spaces: map[string]string{"one": "read"}})
	earlier := requestTo(t, c, "/mcp", legacy, listTools, 200)
	if strings.Contains(earlier, "enable Contacts") {
		t.Fatalf("advertised Contacts without an available service: %s", earlier)
	}

	contacts, person := mockContacts(t)
	c.Contacts = contacts
	searches := 0
	contacts.Search = func(_ context.Context, owner, space, q string) (ContactSearch, error) {
		searches++
		if owner != "user" || space != "one" || q != "" {
			t.Fatalf("wrong Contacts scope or query: %q, %q, %q", owner, space, q)
		}
		return ContactSearch{Contacts: []ContactSummary{person.profile.ContactSummary}}, nil
	}
	in := request{
		Query: query().Encode(), Spaces: map[string]string{"one": "write", "two": "write"},
		DefaultSpaceID: "two", Contacts: map[string]string{"one": "read"},
	}
	access := redeem(t, c, in)
	page, err := c.Store.List(t.Context(), "user", "")
	if err != nil || len(page) != 2 {
		t.Fatalf("grants: %v, %v", page, err)
	}
	legacyID, _ := splitToken(legacy, "a")
	explicitID, _ := splitToken(access, "a")
	for _, row := range page {
		switch row.ID {
		case explicitID:
			if row.DefaultSpaceID != "two" {
				t.Fatalf("connection omitted its default: %+v", row)
			}
		case legacyID:
			if row.DefaultSpaceID != "" || len(row.Contacts) != 0 {
				t.Fatalf("legacy connection changed: %+v", row)
			}
		default:
			t.Fatalf("unexpected connection: %+v", row)
		}
	}
	init := requestTo(t, c, "/mcp", legacy, `{"jsonrpc":"2.0","id":9,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`, 200)
	if !strings.Contains(init, "enable Contacts for that Space") || !strings.Contains(init, "omit query") {
		t.Fatalf("no reconnection and contact search instructions: %s", init)
	}
	list := requestTo(t, c, "/mcp", legacy, listTools, 200)
	if !strings.Contains(list, "enable Contacts for that Space") || strings.Contains(list, `"name":"contacts_search"`) {
		t.Fatalf("legacy discovery did not explain separate access: %s", list)
	}
	old := requestTo(t, c, "/mcp", legacy, rpc("spaces_list", "{}"), 200)
	if !strings.Contains(old, `"default_space_id":"one"`) || strings.Contains(old, `"contacts":"read"`) {
		t.Fatalf("legacy routing changed: %s", old)
	}
	calendar := requestTo(t, c, "/mcp", legacy, rpc("events_list", `{"space_id":"one","from":"2026-12-30","to":"2026-12-30","time_zone":"Europe/Dublin"}`), 200)
	if strings.Contains(calendar, `"isError":true`) || !reflect.DeepEqual(invoked, []string{"one"}) {
		t.Fatalf("read-only legacy calendar became inaccessible: %s, %v", calendar, invoked)
	}

	out := callCard(t, c, access, "spaces_list", struct{}{})
	spaces, ok := out.StructuredContent.(map[string]any)
	if !ok || spaces["default_space_id"] != "two" {
		t.Fatalf("explicit Personal choice was ignored: %+v", out)
	}
	if !reflect.DeepEqual(checked, [][]string{{"one"}, {"one"}, {"one", "two"}}) {
		t.Fatalf("discovery performed unexpected membership reads: %v", checked)
	}
	// “Show my family contacts” explicitly targets the Space typed family.
	familyArgs := map[string]string{"space_id": "one"}
	personalArgs := map[string]string{"space_id": "two"}
	found := callCard(t, c, access, toolContactsSearch, familyArgs)
	wantCard(t, found, "Choose a contact")
	foundJSON, _ := json.Marshal(found.StructuredContent)
	if !strings.Contains(string(foundJSON), person.profile.Title) || searches != 1 {
		t.Fatalf("show Family contacts returned %s after %d searches", foundJSON, searches)
	}
	denied := callCard(t, c, access, toolContactsSearch, personalArgs)
	if !denied.IsError || searches != 1 {
		t.Fatalf("default preference granted Contacts: %+v", denied)
	}
	callCard(t, c, access, "lists_list", familyArgs)
	callCard(t, c, access, "lists_list", personalArgs)
	if !reflect.DeepEqual(invoked, []string{"one", "one", "two"}) {
		t.Fatalf("default stopped direct Space picks: %v", invoked)
	}

	delete(live, "two")
	unavailable := requestTo(t, c, "/mcp", access, rpc("spaces_list", "{}"), 200)
	if strings.Contains(unavailable, `"default_space_id"`) || !strings.Contains(unavailable, `"default_space_unavailable":true`) ||
		strings.Contains(unavailable, `"space_id":"two"`) {
		t.Fatalf("discovery substituted a default after lost membership: %s", unavailable)
	}
	if result := callCard(t, c, access, "lists_list", personalArgs); !result.IsError {
		t.Fatalf("direct pick accessed a Space after lost membership: %+v", result)
	}
	wantCard(t, callCard(t, c, access, toolContactsSearch, familyArgs), "Choose a contact")
}
