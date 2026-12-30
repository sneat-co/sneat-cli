package mcpapp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sneat-co/sneat-cli/internal/mcpserver"
)

const listTools = `{"jsonrpc":"2.0","id":9,"method":"tools/list"}`

func callCard(t *testing.T, c Config, access, name string, in any) *mcp.CallToolResult {
	t.Helper()
	args, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	got := requestTo(t, c, "/mcp", access, rpc(name, string(args)), 200)
	var body struct{ Result *mcp.CallToolResult }
	if err := json.Unmarshal([]byte(got), &body); err != nil || body.Result == nil {
		t.Fatalf("%s: %v %s", name, err, got)
	}
	return body.Result
}

func wantCard(t *testing.T, out *mcp.CallToolResult, text string) {
	t.Helper()
	if len(out.Content) == 0 || !strings.Contains(out.Content[0].(*mcp.TextContent).Text, text) {
		t.Fatalf("want %q, got %+v", text, out)
	}
}

func edited[T any](t *testing.T, out *mcp.CallToolResult) T {
	t.Helper()
	var v T
	data, err := json.Marshal(out.Meta["sneat_card"])
	if err != nil || string(data) == "null" {
		t.Fatalf("no app-only data: %v %+v", err, out)
	}
	if err = json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

type contactsFixture struct {
	profile          ContactProfile
	gets, saves      int
	loadErr, saveErr error
}

func mockContacts(t *testing.T) (*ContactService, *contactsFixture) {
	t.Helper()
	f := &contactsFixture{profile: ContactProfile{
		ContactSummary: ContactSummary{ID: "contact", Title: "Alex Rowan"},
		FirstName:      "Alex", LastName: "Rowan", FullName: "Alex Rowan", Revision: 7,
	}}
	check := func(owner, space string) {
		t.Helper()
		if owner != "user" || space != "one" {
			t.Fatalf("unexpected scope: %s %s", owner, space)
		}
	}
	return &ContactService{
		Search: func(_ context.Context, owner, space, q string) (ContactSearch, error) {
			check(owner, space)
			if q == "fail" {
				return ContactSearch{}, errInvalid
			}
			return ContactSearch{Contacts: []ContactSummary{f.profile.ContactSummary}, Truncated: true}, nil
		},
		Get: func(_ context.Context, owner, space, id string) (ContactProfile, error) {
			check(owner, space)
			f.gets++
			if id != f.profile.ID {
				return ContactProfile{}, errInvalid
			}
			return f.profile, f.loadErr
		},
		Save: func(_ context.Context, owner, space, id string, revision int, changes ContactChanges) (ContactProfile, error) {
			check(owner, space)
			f.saves++
			if f.saveErr != nil {
				return ContactProfile{}, f.saveErr
			}
			if id != f.profile.ID || revision != f.profile.Revision {
				return ContactProfile{}, ErrEditStale
			}
			if changes.FirstName == nil || *changes.FirstName != "Avery" || changes.LastName != nil || changes.Nickname != nil {
				t.Fatalf("wrong reviewed payload: %+v", changes)
			}
			f.profile.FirstName, f.profile.Revision = *changes.FirstName, revision+1
			return f.profile, nil
		},
	}, f
}

func TestHostedContactCards(t *testing.T) {
	c := fixture()
	legacy := redeem(t, c, request{Query: query().Encode(), Spaces: map[string]string{"one": "read"}})
	service, contacts := mockContacts(t)
	c.Contacts = service
	if got := requestTo(t, c, "/mcp", legacy, listTools, 200); strings.Contains(got, `"name":"`+toolContactsSearch+`"`) {
		t.Fatal("legacy consent expanded")
	}
	c.Invoke = func(string, *http.Request) (any, int) {
		t.Fatal("contact access invoked a general tool")
		return nil, 403
	}
	in := request{Query: query().Encode(), Contacts: map[string]string{"one": "write"}}
	access, another := redeem(t, c, in), redeem(t, c, in)
	read := redeem(t, c, request{Query: query().Encode(), Contacts: map[string]string{"one": "read"}})

	search := contactSearchInput{spaceInput: spaceInput{SpaceID: "one"}, Query: " Alex "}
	wantCard(t, callCard(t, c, read, toolContactsSearch, search), "Choose a contact")
	search.Query = strings.Repeat("x", 101)
	wantCard(t, callCard(t, c, access, toolContactsSearch, search), "unavailable")
	search.Query = "fail"
	wantCard(t, callCard(t, c, access, toolContactsSearch, search), "unavailable")
	search.SpaceID = "two"
	wantCard(t, callCard(t, c, access, toolContactsSearch, search), "required permission")
	wantCard(t, callCard(t, c, access, toolContactOpen, contactOpenInput{spaceInput: spaceInput{SpaceID: "two"}, ContactID: "contact"}), "required permission")
	unnamed := c
	unnamed.Space = func(context.Context, string, string) (Space, error) {
		return Space{ID: "one", Type: "family"}, nil
	}
	search = contactSearchInput{spaceInput: spaceInput{SpaceID: "one"}}
	if data := edited[map[string]string](t, callCard(t, unnamed, read, toolContactsSearch, search)); data["space"] != "family" {
		t.Fatal(data)
	}

	target := contactOpenInput{spaceInput: spaceInput{SpaceID: "one"}, ContactID: "contact"}
	loaded := edited[editorCard](t, callCard(t, c, read, toolContactOpen, target))
	if loaded.CanEdit || loaded.Title != "Alex Rowan" {
		t.Fatalf("incorrect read-only profile: %+v", loaded)
	}
	patch := contactPatch{contactOpenInput: target, Revision: new(7), ContactChanges: ContactChanges{FirstName: new(" Avery ")}}
	for _, test := range []struct {
		name, token, want string
		patch             contactPatch
	}{
		{toolContactPreview, read, "required permission", patch},
		{toolContactSave, read, "required permission", patch},
		{toolContactSave, access, "invalid or expired", patch},
		{toolContactPreview, access, "Could not review", contactPatch{contactOpenInput: target}},
		{toolContactPreview, access, "Could not review", contactPatch{contactOpenInput: target, Revision: new(7), ContactChanges: ContactChanges{FirstName: new(strings.Repeat("x", 101))}}},
		{toolContactPreview, access, "Could not review", contactPatch{contactOpenInput: target, Revision: new(7), ContactChanges: ContactChanges{FirstName: new("Alex")}}},
	} {
		var input any = test.patch
		if test.name == toolContactSave {
			input = contactSaveInput{contactPatch: test.patch, Proof: "false"}
		}
		wantCard(t, callCard(t, c, test.token, test.name, input), test.want)
	}
	contacts.loadErr = errInvalid
	wantCard(t, callCard(t, c, access, toolContactOpen, target), "unavailable")
	wantCard(t, callCard(t, c, access, toolContactPreview, patch), "unavailable")
	contacts.loadErr = nil

	preview := callCard(t, c, access, toolContactPreview, patch)
	review := edited[editorReview](t, preview)
	if review.Proof == "" || preview.StructuredContent != nil {
		t.Fatalf("preview proof missing from metadata or shared with the model: %+v", preview)
	}
	wantCard(t, preview, "Review the changes in the card")
	for _, content := range preview.Content {
		if strings.Contains(content.(*mcp.TextContent).Text, review.Proof) {
			t.Fatal("proof leaked into model-visible text")
		}
	}
	if review.Before.Fields[0].Value != "Alex" || review.After.Fields[0].Value != "Avery" ||
		review.After.Fields[3].Value != "Alex Rowan" || !strings.Contains(review.After.Reason, "display name stays the same") ||
		contacts.saves != 0 {
		t.Fatalf("wrong preview: %+v", review)
	}
	save := contactSaveInput{contactPatch: patch, Proof: review.Proof}
	wantCard(t, callCard(t, c, another, toolContactSave, save), "invalid or expired")
	tampered := save
	tampered.FirstName = new("Changed")
	wantCard(t, callCard(t, c, access, toolContactSave, tampered), "invalid or expired")

	if contacts.saves != 0 {
		t.Fatal("model, other grant, or modified patch could save")
	}
	contacts.saveErr = errInvalid
	wantCard(t, callCard(t, c, access, toolContactSave, save), "verify the save")
	contacts.saveErr = nil
	wantCard(t, callCard(t, c, access, toolContactSave, save), "Contact saved")
	wantCard(t, callCard(t, c, access, toolContactSave, save), "item changed")
	wantCard(t, callCard(t, c, access, toolContactPreview, patch), "item changed")
	if contacts.profile.FirstName != "Avery" || contacts.profile.Revision != 8 {
		t.Fatal("invalid contact mutation")
	}
	if got := requestTo(t, c, "/mcp", access, rpc("lists_list", `{"space_id":"one"}`), 200); !strings.Contains(got, `"isError":true`) {
		t.Fatal("contact grant accessed lists")
	}
	withoutMembership := c
	withoutMembership.Space = func(context.Context, string, string) (Space, error) { return Space{}, errInvalid }
	wantCard(t, callCard(t, withoutMembership, access, toolContactSave, save), "required permission")
	id, _ := splitToken(access, "a")
	requestTo(t, c, "/mcp/disconnect", "browser", request{ID: id}, 200)
	requestTo(t, c, "/mcp", access, rpc(toolContactSave, "{}"), 401)
}

type calendarFixture struct {
	view                        HappeningView
	previews, saves             int
	getErr, previewErr, saveErr error
}

func mockCalendar(t *testing.T) (*CalendarService, *calendarFixture) {
	t.Helper()
	f := &calendarFixture{view: HappeningView{
		Title: "Swim", Summary: "Training", Revision: "r0", Scope: "series", CanEdit: true,
		Schedule: &HappeningSchedule{StartDate: "2026-12-30", StartTime: "09:00", EndDate: "2026-12-30", EndTime: "10:00"},
	}}
	check := func(owner, space, id string) {
		t.Helper()
		if owner != "user" || space != "one" || id != "happening" {
			t.Fatalf("unexpected target: %s %s %s", owner, space, id)
		}
	}
	return &CalendarService{
		Get: func(_ context.Context, owner, space, id string) (HappeningView, error) {
			check(owner, space, id)
			return f.view, f.getErr
		},
		Preview: func(_ context.Context, owner string, patch HappeningPatch) (HappeningView, error) {
			check(owner, patch.SpaceID, patch.HappeningID)
			f.previews++
			after := f.view
			if patch.Title != nil {
				after.Title = *patch.Title
			}
			return after, f.previewErr
		},
		Save: func(_ context.Context, owner string, patch HappeningPatch) (HappeningView, error) {
			check(owner, patch.SpaceID, patch.HappeningID)
			f.saves++
			if f.saveErr != nil {
				return HappeningView{}, f.saveErr
			}
			if patch.Revision != f.view.Revision {
				return HappeningView{}, ErrEditStale
			}
			f.view.Title, f.view.Revision = *patch.Title, "r1"
			return f.view, nil
		},
	}, f
}

func TestHostedHappeningCards(t *testing.T) {
	c := fixture()
	service, calendar := mockCalendar(t)
	c.Calendar = service
	c.Invoke = func(_ string, r *http.Request) (any, int) {
		if r.URL.Path != "/v0/happenings/agenda" || r.URL.Query().Get("spaceID") != "one" {
			t.Fatalf("calendar permission leaked to %s", r.URL)
		}
		return map[string]any{"happenings": []any{}}, 200
	}
	in := request{Query: query().Encode(), Calendar: map[string]string{"one": "write"}}
	access := redeem(t, c, in)
	discover := requestTo(t, c, "/mcp", access, listTools, 200)
	if !strings.Contains(discover, `"visibility":["app"]`) || !strings.Contains(discover, `"openai/visibility":"private"`) {
		t.Fatal("app-only tools visible to model")
	}
	got := requestTo(t, c, "/mcp", access, `{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"`+mcpserver.EditorURI+`"}}`, 200)
	if !strings.Contains(got, "showSneatEditor") {
		t.Fatal("editor resource unavailable")
	}
	agenda := requestTo(t, c, "/mcp", access, rpc("events_list", `{"space_id":"one","from":"2026-12-30","to":"2026-12-30","time_zone":"Europe/Dublin"}`), 200)
	if !strings.Contains(agenda, `"happening_editor":true`) {
		t.Fatal(agenda)
	}
	requestTo(t, c, "/mcp", access, rpc("lists_list", `{"space_id":"one"}`), 200)

	open := happeningInput{spaceInput: spaceInput{SpaceID: "one"}, HappeningID: "happening"}
	wantCard(t, callCard(t, c, access, toolHappeningOpen, happeningInput{spaceInput: spaceInput{SpaceID: "two"}, HappeningID: "happening"}), "required permission")
	patch := HappeningPatch{SpaceID: "one", HappeningID: "happening", Revision: "r0", Scope: "series", Title: new("Swim training")}
	happening := edited[editorCard](t, callCard(t, c, access, toolHappeningOpen, open))
	if !happening.CanEdit || happening.Scope != "series" || happening.Fields[3].Input != "" {
		t.Fatalf("incorrect happening: %+v", happening)
	}
	calendar.getErr = errInvalid
	wantCard(t, callCard(t, c, access, toolHappeningOpen, open), "unavailable")
	wantCard(t, callCard(t, c, access, toolHappeningPreview, patch), "unavailable")
	calendar.getErr = nil
	for _, test := range []struct {
		input HappeningPatch
		want  string
	}{
		{HappeningPatch{SpaceID: "two"}, "required permission"},
		{HappeningPatch{SpaceID: "one"}, "Could not review"},
		{HappeningPatch{SpaceID: "one", Revision: "r0", Scope: "series"}, "Could not review"},
		{HappeningPatch{SpaceID: "one", Revision: "r0", Scope: "series", Title: new(strings.Repeat("x", 7200))}, "Could not review"},
		{HappeningPatch{SpaceID: "one", Revision: "r0", Scope: "series", Title: new(" ")}, "Could not review"},
		{HappeningPatch{SpaceID: "one", HappeningID: "happening", Revision: "r0", Scope: "single", Title: new("title")}, "Could not review"},
		{HappeningPatch{SpaceID: "one", HappeningID: "happening", Revision: "r0", Scope: "series", Schedule: &HappeningSchedule{}}, "Could not review"},
		{HappeningPatch{SpaceID: "one", HappeningID: "happening", Revision: "old", Scope: "series", Title: new("title")}, "item changed"},
	} {
		wantCard(t, callCard(t, c, access, toolHappeningPreview, test.input), test.want)
	}
	if calendar.previews != 0 || calendar.saves != 0 {
		t.Fatal("invalid patch reached the editor")
	}
	calendar.previewErr = ErrEditStale
	wantCard(t, callCard(t, c, access, toolHappeningPreview, patch), "item changed")
	calendar.previewErr = errInvalid
	wantCard(t, callCard(t, c, access, toolHappeningPreview, patch), "Could not review")
	calendar.previewErr = nil
	calendar.view.CanReschedule = true
	review := edited[editorReview](t, callCard(t, c, access, toolHappeningPreview, patch))
	if review.Before.Fields[0].Value != "Swim" || review.After.Fields[0].Value != "Swim training" || review.After.Fields[3].Input != "date" {
		t.Fatalf("wrong before and after: %+v", review)
	}
	save := happeningSaveInput{HappeningPatch: patch, Proof: review.Proof}
	other := save
	other.SpaceID = "two"
	wantCard(t, callCard(t, c, access, toolHappeningSave, other), "required permission")
	other = save
	other.Proof = ""
	wantCard(t, callCard(t, c, access, toolHappeningSave, other), "invalid or expired")
	calendar.saveErr = errInvalid
	wantCard(t, callCard(t, c, access, toolHappeningSave, save), "verify the save")
	calendar.saveErr = nil
	wantCard(t, callCard(t, c, access, toolHappeningSave, save), "Happening saved")
	wantCard(t, callCard(t, c, access, toolHappeningSave, save), "item changed")
}

func TestOptionalConsentAndBudget(t *testing.T) {
	c := fixture()
	c.Contacts, _ = mockContacts(t)
	c.Calendar, _ = mockCalendar(t)
	budget := BudgetSummary{Available: true, Complete: true, Rows: []BudgetRow{
		{Currency: "EUR", Activity: "Swimming", ExpectedMinor: "912345678901234567890", ConfirmedMinor: "450", DecimalPlaces: 2},
		{Currency: "USD", Activity: "Music", ExpectedMinor: "0", ConfirmedMinor: "0", DecimalPlaces: 2},
	}}
	current, calls := budget, 0
	var readErr error
	c.Budget = &BudgetService{Summary: func(_ context.Context, owner, space, month, contact string) (BudgetSummary, error) {
		calls++
		if owner != "user" || space != "one" || month != "2026-12" || contact != "child" {
			t.Fatalf("incorrect keyed summary: %s %s %s %s", owner, space, month, contact)
		}
		return current, readErr
	}}
	readQuery := query()
	readQuery.Set("scope", readScope)
	for _, in := range []request{
		{Query: readQuery.Encode(), Contacts: map[string]string{"one": "write"}},
		{Query: readQuery.Encode(), Calendar: map[string]string{"one": "write"}},
		{Query: query().Encode(), Calendar: map[string]string{"one": "read"}},
		{Query: query().Encode(), Budget: map[string]string{"one": "write"}},
		{Query: query().Encode(), Budget: map[string]string{"other": "read"}},
	} {
		requestTo(t, c, "/mcp/consent", "browser", in, 403)
	}
	in := request{Query: query().Encode(), Contacts: map[string]string{"one": "write"}, Calendar: map[string]string{"one": "write"}, Budget: map[string]string{"one": "read"}}
	access := redeem(t, c, in)
	grants := requestTo(t, c, "/mcp/grants", "browser", request{}, 200)
	for _, pair := range []string{`"contacts":{"one":"write"}`, `"calendar":{"one":"write"}`, `"budget":{"one":"read"}`} {
		if !strings.Contains(grants, pair) {
			t.Fatalf("missing consent %s: %s", pair, grants)
		}
	}
	input := budgetInput{spaceInput: spaceInput{SpaceID: "one"}, Month: "2026-12", ContactID: "child"}
	got := callCard(t, c, access, toolBudgetSummary, input)
	wantCard(t, got, "Monthly budget summary")
	rows := got.StructuredContent.(map[string]any)["rows"].([]any)
	if rows[0].(map[string]any)["expected_minor"] != "912345678901234567890" || calls != 1 {
		t.Fatal(rows)
	}
	bad := input
	bad.SpaceID = "two"
	wantCard(t, callCard(t, c, access, toolBudgetSummary, bad), "required permission")
	bad = input
	bad.Month = "2026-00"
	wantCard(t, callCard(t, c, access, toolBudgetSummary, bad), "Choose a month")
	if calls != 1 {
		t.Fatal("out-of-grant request fetched budget")
	}
	for _, fake := range []BudgetSummary{
		{}, {Available: true}, {Available: true, Complete: true, Rows: []BudgetRow{{Currency: "EUR", Activity: "Swimming", ExpectedMinor: "???", ConfirmedMinor: "1", DecimalPlaces: 2}}},
	} {
		current = fake
		res := callCard(t, c, access, toolBudgetSummary, input)
		wantCard(t, res, "unavailable")
		structured := res.StructuredContent.(map[string]any)
		if structured["rows"] != nil || structured["available"] != false {
			t.Fatal(structured)
		}
	}
	current, readErr = budget, errors.New("backend unavailable")
	wantCard(t, callCard(t, c, access, toolBudgetSummary, input), "unavailable")
	c.Budget = nil
	if got := requestTo(t, c, "/mcp", access, listTools, 200); strings.Contains(got, toolBudgetSummary) {
		t.Fatal("unconfigured budget service discovered")
	}
	c.Spaces = func(context.Context, string) ([]Space, error) {
		spaces := make([]Space, 101)
		for i := range spaces {
			spaces[i] = Space{ID: strconv.Itoa(i)}
		}
		return spaces, nil
	}
	big := request{Query: query().Encode(), Contacts: map[string]string{}, Calendar: map[string]string{"100": "write"}}
	for i := range 100 {
		big.Contacts[strconv.Itoa(i)] = "read"
	}
	requestTo(t, c, "/mcp/consent", "browser", big, 400)
	big.Calendar = map[string]string{"99": "write"}
	requestTo(t, c, "/mcp/consent", "browser", big, 200)
	big.Contacts["100"] = "read"
	requestTo(t, c, "/mcp/consent", "browser", big, 400)
}

func TestProofExpiryAndRoutingClassification(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	s := cardSession{key: []byte("synthetic")}
	proof := s.sign(toolContactSave, "patch", now)
	if !s.validates(toolContactSave, "patch", proof, now) || s.validates(toolHappeningSave, "patch", proof, now) ||
		s.validates(toolContactSave, "patch", proof, now.Add(reviewTTL)) || s.validates(toolContactSave, "patch", "invalid.123", now) ||
		s.signature(toolContactSave, make(chan string), "123") != "" {
		t.Fatal("incorrect proof binding or expiry")
	}
	c := fixture()
	c.Contacts, _ = mockContacts(t)
	c.Calendar, _ = mockCalendar(t)
	c.Budget = &BudgetService{Summary: func(context.Context, string, string, string, string) (BudgetSummary, error) {
		return BudgetSummary{}, nil
	}}
	in := request{Query: query().Encode(), Spaces: map[string]string{"one": "write"}, Contacts: map[string]string{"one": "write"}, Calendar: map[string]string{"one": "write"}, Budget: map[string]string{"one": "read"}}
	p := grantedAccess{general: in.Spaces, contacts: in.Contacts, calendar: in.Calendar, budget: in.Budget}
	access := redeem(t, c, in)
	var page struct{ Result mcp.ListToolsResult }
	if err := json.Unmarshal([]byte(requestTo(t, c, "/mcp", access, listTools, 200)), &page); err != nil {
		t.Fatal(err)
	}
	hidden := map[string]bool{}
	for _, tool := range page.Result.Tools {
		ui, _ := tool.Meta["ui"].(map[string]any)
		if tool.Name == "event_create" || tool.Name == "events_list" {
			if !reflect.DeepEqual(ui["visibility"], []any{"model", "app"}) || tool.Meta["openai/widgetAccessible"] != true {
				t.Fatalf("calendar tool unavailable to app: %+v", tool)
			}
		} else if ui["visibility"] != nil {
			if tool.Meta["openai/visibility"] != "private" || !reflect.DeepEqual(ui["visibility"], []any{"app"}) {
				t.Fatalf("model can see app-only tool: %+v", tool)
			}
			hidden[tool.Name] = true
		}
		if tool.Name != "spaces_list" && !p.allows(tool.Name, "one") {
			t.Errorf("unclassified advertised tool %s", tool.Name)
		}
	}
	for _, name := range []string{toolContactPreview, toolContactSave, toolHappeningPreview, toolHappeningSave} {
		if !hidden[name] {
			t.Errorf("missing app-only visibility for %s", name)
		}
	}
}
