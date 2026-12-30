package mcpapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sneat-co/sneat-cli/internal/mcpserver"
)

const testCreateID = "44626df6-a23d-4166-8a91-a573abdc355a"
const testSetupID = "54626df6-a23d-4166-8a91-a573abdc355a"

type savedEventFixture struct {
	c                             Config
	view                          SavedEventView
	sealed, loads, saves, results int
	saveErr, loadErr, resultErr   error
	applied                       bool
	last                          SavedEventChange
	lastProjection                *SavedEventChange
	sawInitialDeadline            bool
}

func savedFixture(t *testing.T) *savedEventFixture {
	t.Helper()
	f := &savedEventFixture{c: fixture(), view: SavedEventView{
		Title: "Sample event", LocalStartDate: "2027-01-15", CanAddExpectedCost: true,
		Participants: []SavedEventParticipant{{ContactID: "north", DisplayName: "Casey Lane"}, {ContactID: "south", DisplayName: "Robin Lee", AlreadyParticipating: true}},
		Review:       SavedEventReview{Version: 3, StateFingerprint: "state", ExpiresAt: time.Now().Add(20 * time.Minute).UTC()},
	}}
	f.c.SavedEvents = &SavedEventService{
		SealCreate: func(_ context.Context, owner, space, id string, raw json.RawMessage) (string, error) {
			f.sealed++
			if owner != "user" || space != "one" || id != testCreateID || !strings.Contains(string(raw), "private-original-marker") {
				t.Fatalf("unexpected original create context: %q %q %q %s", owner, space, id, raw)
			}
			if strings.Contains(string(raw), "alreadyApplied") {
				return "", errInvalid
			}
			return "facade.original.proof", nil
		},
		Load: func(ctx context.Context, a SavedEventAccess, key SavedEventKey) (SavedEventView, error) {
			f.loads++
			if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= initialSetupTimeout {
				f.sawInitialDeadline = true
			}
			f.lastProjection = a.SavedConfirmation
			if a.SavedConfirmation != nil {
				if err := a.VerifyConfirmation(*a.SavedConfirmation); err != nil {
					return SavedEventView{}, err
				}
			}
			if key != (SavedEventKey{SpaceID: "one", EventID: "event", CreateToken: "facade.original.proof"}) || a.Owner != "user" || a.SpaceID != "one" {
				return SavedEventView{}, errAccess
			}
			if err := a.VerifyCreateToken(key.CreateToken); err != nil {
				return SavedEventView{}, err
			}
			if !errors.Is(a.VerifyCreateToken("forged"), errAccess) {
				t.Fatal("adapter can replace the original create token")
			}
			if err := a.Recheck(ctx, nil, false); err != nil {
				return SavedEventView{}, err
			}
			for _, id := range a.ReviewContactIDs {
				if id == "merged" {
					return SavedEventView{}, ErrSavedEventMemberStale
				}
			}
			return f.view, f.loadErr
		},
		Save: func(ctx context.Context, a SavedEventAccess, change SavedEventChange) error {
			f.saves++
			f.last = change
			if err := a.Recheck(ctx, nil, len(change.ContactIDs) != 0); err != nil {
				return err
			}
			if err := a.VerifyConfirmation(change); err != nil {
				return err
			}
			tampered := change
			tampered.RequestID = testCreateID
			if !errors.Is(a.VerifyConfirmation(tampered), errReview) {
				t.Fatal("adapter can change the confirmed request")
			}
			return f.saveErr
		},
		Result: func(ctx context.Context, a SavedEventAccess, change SavedEventChange) (bool, error) {
			f.results++
			if err := a.Recheck(ctx, nil, len(change.ContactIDs) != 0); err != nil {
				return false, err
			}
			if err := a.VerifyConfirmation(change); err != nil {
				return false, err
			}
			return f.applied, f.resultErr
		},
	}
	f.c.Contacts, _ = mockContacts(t)
	return f
}

func grantSavedEvent(t *testing.T, c Config, general, calendar, contacts string) string {
	t.Helper()
	in := request{Query: query().Encode(), Spaces: map[string]string{"one": general}}
	if calendar != "" {
		in.Calendar = map[string]string{"one": calendar}
	}
	if contacts != "" {
		in.Contacts = map[string]string{"one": contacts}
	}
	return redeem(t, c, in)
}

func savedCard[T any](t *testing.T, out *mcp.CallToolResult) T {
	t.Helper()
	var target T
	data, err := json.Marshal(out.Meta[savedEventMeta])
	if err != nil || string(data) == "null" || json.Unmarshal(data, &target) != nil {
		t.Fatalf("unexpected private result: %v", out)
	}
	return target
}

func createSavedFixtureEvent(t *testing.T, f *savedEventFixture, access string, replay bool) *mcp.CallToolResult {
	t.Helper()
	f.c.Invoke = func(_ string, _ *http.Request) (any, int) {
		response := `{"id":"event","dbo":{"title":"Sample event","slots":{"s1":{"start":{"date":"2027-01-15","time":"10:00"},"end":{"time":"11:00"},"timeZone":"Europe/Dublin"}}},"private-original-marker":true}`
		if replay {
			response = strings.TrimSuffix(response, "}") + `,"alreadyApplied":{"appliedAt":"2026-12-30T12:00:00Z"}}`
		}
		return json.RawMessage(response), 200
	}
	return callCard(t, f.c, access, "event_create", map[string]string{
		"space_id": "one", "operation_id": testCreateID, "title": "Sample event", "start": "2027-01-15T10:00", "end": "2027-01-15T11:00", "time_zone": "Europe/Dublin",
	})
}

func TestSavedEventSetupVisibilityAndReview(t *testing.T) {
	f := savedFixture(t)
	access := grantSavedEvent(t, f.c, "write", "write", "read")
	var page struct{ Result mcp.ListToolsResult }
	if err := json.Unmarshal([]byte(requestTo(t, f.c, "/mcp", access, listTools, 200)), &page); err != nil {
		t.Fatal(err)
	}
	var hidden int
	for _, tool := range page.Result.Tools {
		if tool.Name == toolHappeningOpen || tool.Name == toolHappeningSave {
			t.Fatalf("unavailable editor exposed: %s", tool.Name)
		}
		if strings.HasPrefix(tool.Name, "saved_event_setup_") {
			ui := tool.Meta["ui"].(map[string]any)
			if !reflect.DeepEqual(ui["visibility"], []any{"app"}) || ui["resourceUri"] != mcpserver.CalendarURI || tool.Meta["openai/visibility"] != "private" {
				t.Fatal(tool.Meta)
			}
			hidden++
		}
	}
	if hidden != 4 {
		t.Fatal(hidden)
	}
	created := createSavedFixtureEvent(t, f, access, false)
	init := savedCard[savedEventCardInit](t, created)
	token := init.Token
	available := created.StructuredContent.(map[string]any)["saved_event_setup"]
	if token == "" || init.SpaceID != "one" || init.View == nil || f.sealed != 1 || f.loads != 1 || !f.sawInitialDeadline || created.IsError ||
		!reflect.DeepEqual(available, map[string]any{"participants": true, "expected_cost": true}) {
		t.Fatalf("failed to seal creation: %v", created)
	}
	assertPrivate := func(out *mcp.CallToolResult) {
		t.Helper()
		public, _ := json.Marshal([]any{out.Content, out.StructuredContent})
		for _, secret := range []string{"private-original-marker", "facade.original.proof", "Casey Lane", "north", "state_fingerprint"} {
			if strings.Contains(string(public), secret) {
				t.Fatalf("model-facing result exposed %q: %s", secret, public)
			}
		}
	}
	assertPrivate(created)
	key := SavedEventKey{SpaceID: "one", EventID: "event", CreateToken: token}
	other := grantSavedEvent(t, f.c, "write", "write", "read")
	if out := callCard(t, f.c, other, toolSavedEventOpen, key); !out.IsError || f.loads != 1 {
		t.Fatalf("different grant used create token: %v", out)
	}
	opened := callCard(t, f.c, access, toolSavedEventOpen, key)
	assertPrivate(opened)
	view := savedCard[SavedEventView](t, opened)
	if len(view.Participants) != 2 || !view.CanAddExpectedCost {
		t.Fatal(view)
	}
	change := SavedEventChange{SavedEventKey: key, Review: view.Review, RequestID: testSetupID, ContactIDs: []string{"north"}, ExpectedCost: &SavedEventExpectedCost{AmountMinor: 2105, Currency: "EUR"}}
	merged := change
	merged.ContactIDs = []string{"merged"}
	if result := savedCard[map[string]bool](t, callCard(t, f.c, access, toolSavedEventReview, merged)); !result["member_stale"] || f.saves != 0 {
		t.Fatal(result)
	}
	for _, ids := range [][]string{{"forged"}, {"south"}, {"north", "north"}} {
		bad := change
		bad.ContactIDs = ids
		if out := callCard(t, f.c, access, toolSavedEventReview, bad); !out.IsError {
			t.Fatalf("accepted participants %v", ids)
		}
	}
	for _, cost := range []SavedEventExpectedCost{{0, "EUR"}, {1, "CAD"}, {maxExpectedMinor + 1, "GBP"}} {
		bad := change
		bad.ExpectedCost = &cost
		if out := callCard(t, f.c, access, toolSavedEventReview, bad); !out.IsError {
			t.Fatalf("accepted expected cost %v", cost)
		}
	}
	review := callCard(t, f.c, access, toolSavedEventReview, change)
	assertPrivate(review)
	viewReview := savedCard[savedEventReviewCard](t, review)
	in := viewReview.Confirmation
	if f.saves != 0 || !reflect.DeepEqual(viewReview.Names, []string{"Casey Lane"}) || viewReview.Title != f.view.Title ||
		viewReview.LocalDate != f.view.LocalStartDate || time.Until(in.Review.ExpiresAt) > reviewTTL {
		t.Fatal(viewReview)
	}
	tampered := in
	tampered.ExpectedCost = &SavedEventExpectedCost{AmountMinor: 123, Currency: "GBP"}
	if out := callCard(t, f.c, access, toolSavedEventSave, tampered); !out.IsError || f.saves != 0 {
		t.Fatal(out)
	}
	f.saveErr = errors.New("synthetic lost response")
	if out := callCard(t, f.c, access, toolSavedEventSave, in); !out.IsError || f.saves != 1 {
		t.Fatal(out)
	}
	f.applied = true
	if result := savedCard[map[string]bool](t, callCard(t, f.c, access, toolSavedEventResult, in)); !result["applied"] || f.results != 1 || f.saves != 1 {
		t.Fatal(result)
	}
	if f.last.CreateToken != "facade.original.proof" || f.last.RequestID != testSetupID || f.last.ExpectedCost.AmountMinor != 2105 {
		t.Fatal(f.last)
	}
	f.saveErr = ErrEditStale
	if result := savedCard[map[string]bool](t, callCard(t, f.c, access, toolSavedEventSave, in)); !result["stale"] {
		t.Fatal(result)
	}
	f.saveErr = ErrSavedEventMemberStale
	if result := savedCard[map[string]bool](t, callCard(t, f.c, access, toolSavedEventSave, in)); !result["member_stale"] || result["applied"] {
		t.Fatal(result)
	}
	f.saveErr = nil
	if result := savedCard[map[string]bool](t, callCard(t, f.c, access, toolSavedEventSave, in)); !result["applied"] {
		t.Fatal(result)
	}
	f.view.Estimate = &SavedEventEstimate{SavedEventExpectedCost: *in.ExpectedCost, LocalStartDate: f.view.LocalStartDate}
	if view := savedCard[SavedEventView](t, callCard(t, f.c, access, toolSavedEventOpen, key)); view.Estimate != nil || f.lastProjection != nil {
		t.Fatal("an ordinary load returned a cost without save evidence", view.Estimate)
	}
	if out := callCard(t, f.c, access, toolSavedEventOpen, savedEventOpenInput{SavedEventKey: key, SavedConfirmation: &tampered}); !out.IsError {
		t.Fatal("a modified confirmation was accepted for projection", out)
	}
	postSave := savedEventOpenInput{SavedEventKey: key, SavedConfirmation: &in}
	if view := savedCard[SavedEventView](t, callCard(t, f.c, access, toolSavedEventOpen, postSave)); view.Estimate == nil || !reflect.DeepEqual(f.lastProjection, &f.last) {
		t.Fatal("projection did not get the exact reviewed save", view.Estimate, f.lastProjection)
	}
	f.view.Estimate.AmountMinor++
	if view := savedCard[SavedEventView](t, callCard(t, f.c, access, toolSavedEventOpen, postSave)); view.Estimate != nil {
		t.Fatal("projection returned a different estimate", view.Estimate)
	}
	if replay := createSavedFixtureEvent(t, f, access, true); replay.IsError || savedCard[savedEventCardInit](t, replay).Warning == "" || f.sealed != 2 {
		t.Fatal(replay)
	}
	badCreate := callCard(t, f.c, access, "event_create", map[string]string{
		"space_id": "one", "operation_id": testCreateID, "title": " ", "start": "2027-01-15T10:00", "end": "2027-01-15T11:00", "time_zone": "Europe/Dublin",
	})
	if !badCreate.IsError || badCreate.Meta[savedEventMeta] != nil || f.sealed != 2 {
		t.Fatal(badCreate)
	}
	f.resultErr = errors.New("synthetic receipt error")
	if out := callCard(t, f.c, access, toolSavedEventResult, in); !out.IsError {
		t.Fatal(out)
	}
	tampered = in
	tampered.Proof = "wrong"
	if out := callCard(t, f.c, access, toolSavedEventResult, tampered); !out.IsError {
		t.Fatal(out)
	}
	grantID, _ := splitToken(access, "a")
	if err := f.c.Store.Update(t.Context(), grantID, func(g *Grant) error { g.Contacts = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{toolSavedEventSave, toolSavedEventResult} {
		if out := callCard(t, f.c, access, tool, in); !out.IsError {
			t.Fatalf("%s accepted revoked Contacts read", tool)
		}
	}
}

func TestSavedEventSetupPermissionsAndExpiry(t *testing.T) {
	f := savedFixture(t)
	without := grantSavedEvent(t, f.c, "write", "", "")
	if out := createSavedFixtureEvent(t, f, without, false); out.IsError || !strings.Contains(savedCard[savedEventCardInit](t, out).Warning, "Calendar: View & edit calendar") || f.sealed != 0 {
		t.Fatal(out)
	}
	requestTo(t, f.c, "/mcp/consent", "browser", request{Query: query().Encode(), Spaces: map[string]string{"one": "read"}, Calendar: map[string]string{"one": "write"}}, 403)
	if p := f.c.permissions(Grant{Scope: readScope + " " + writeScope, Spaces: map[string]string{"one": "read"}, Calendar: map[string]string{"one": "write"}}); len(p.savedEvents) != 0 {
		t.Fatal("an existing read-only grant acquired setup access")
	}
	access := grantSavedEvent(t, f.c, "write", "write", "")
	created := createSavedFixtureEvent(t, f, access, false)
	init := savedCard[savedEventCardInit](t, created)
	token := init.Token
	if !init.View.ContactsRequired || !reflect.DeepEqual(created.StructuredContent.(map[string]any)["saved_event_setup"], map[string]any{"participants": false, "expected_cost": true}) {
		t.Fatal(created)
	}
	key := SavedEventKey{SpaceID: "one", EventID: "event", CreateToken: token}
	if out := callCard(t, f.c, access, toolSavedEventOpen, SavedEventKey{SpaceID: "one", EventID: "event", CreateToken: "invalid"}); !out.IsError {
		t.Fatal(out)
	}
	f.view.Estimate = &SavedEventEstimate{SavedEventExpectedCost: SavedEventExpectedCost{AmountMinor: 100, Currency: "USD"}, LocalStartDate: "2027-01-16"}
	view := savedCard[SavedEventView](t, callCard(t, f.c, access, toolSavedEventOpen, key))
	if len(view.Participants) != 0 || view.Estimate != nil {
		t.Fatal(view)
	}
	change := SavedEventChange{SavedEventKey: key, Review: view.Review, RequestID: testSetupID, ContactIDs: []string{"north"}}
	if out := callCard(t, f.c, access, toolSavedEventReview, change); !out.IsError {
		t.Fatal(out)
	}
	change.ContactIDs = nil
	change.ExpectedCost = &SavedEventExpectedCost{AmountMinor: 200, Currency: "GBP"}
	f.loadErr = errors.New("synthetic lookup failure")
	failed := createSavedFixtureEvent(t, f, access, false)
	failure := savedCard[savedEventCardInit](t, failed)
	if failure.Token == "" || failure.Warning == "" || failure.View != nil || failed.StructuredContent.(map[string]any)["saved_event_setup"] != nil {
		t.Fatal(failed)
	}
	if out := callCard(t, f.c, access, toolSavedEventOpen, key); !out.IsError {
		t.Fatal(out)
	}
	if out := callCard(t, f.c, access, toolSavedEventReview, change); !out.IsError {
		t.Fatal(out)
	}
	f.loadErr = nil
	f.view.CanAddExpectedCost = false
	if unavailable := createSavedFixtureEvent(t, f, access, false); unavailable.StructuredContent.(map[string]any)["saved_event_setup"] != nil {
		t.Fatal(unavailable)
	}
	f.view.CanAddExpectedCost = true
	change.Review.Version--
	if result := savedCard[map[string]bool](t, callCard(t, f.c, access, toolSavedEventReview, change)); !result["stale"] {
		t.Fatal(result)
	}
	change.Review = view.Review
	f.view.Series = true
	if out := callCard(t, f.c, access, toolSavedEventReview, change); !out.IsError {
		t.Fatal(out)
	}
	f.view.Series = false
	change.Review.ExpiresAt = time.Now().Add(-time.Minute).UTC()
	f.view.Review.ExpiresAt = change.Review.ExpiresAt
	if out := callCard(t, f.c, access, toolSavedEventReview, change); !out.IsError {
		t.Fatal(out)
	}
	id, bearer := splitToken(access, "a")
	session := cardSession{key: f.c.connectionKey("sneat/saved-event/review/1/", id)}
	expired := savedEventConfirmation{SavedEventChange: change, Proof: session.sign(toolSavedEventSave, change, time.Now().Add(-time.Hour))}
	if result := savedCard[map[string]bool](t, callCard(t, f.c, access, toolSavedEventSave, expired)); !result["expired"] || !result["save_not_started"] || result["applied"] || f.saves != 0 || f.results != 1 {
		t.Fatal(result)
	}
	if result := savedCard[map[string]bool](t, callCard(t, f.c, access, toolSavedEventResult, expired)); result["applied"] || result["can_retry"] || result["save_not_started"] || !result["expired"] || f.results != 2 {
		t.Fatal(result)
	}
	f.applied = true // The previous save finished after the earlier receipt miss.
	if result := savedCard[map[string]bool](t, callCard(t, f.c, access, toolSavedEventResult, expired)); !result["applied"] || result["can_retry"] || result["expired"] || f.saves != 0 || f.results != 3 {
		t.Fatal(result)
	}
	grant, err := f.c.Store.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	db := f.c.Store.(GrantStore).DB
	if err = db.RunReadwriteTransaction(t.Context(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := f.c.recheckSavedEventGrant(ctx, tx, id, bearer, grant, "one", false); err != nil {
			return err
		}
		if err := f.c.recheckSavedEventGrant(ctx, tx, id, bearer, grant, "one", true); !errors.Is(err, errAccess) {
			t.Fatal("transaction admitted ungranted Contacts read")
		}
		unbound := f.c
		unbound.Store = &grantCounter{Store: f.c.Store}
		if err := unbound.recheckSavedEventGrant(ctx, tx, id, bearer, grant, "one", false); !errors.Is(err, errAccess) {
			t.Fatal("transaction admitted a store that cannot use its reader")
		}
		return tx.Set(ctx, row(id, &Grant{Revoked: true}))
	}); err != nil {
		t.Fatal(err)
	}
	if err = f.c.recheckSavedEventGrant(t.Context(), nil, id, bearer, grant, "one", false); !errors.Is(err, errAccess) {
		t.Fatal("revoked grant was accepted")
	}
}

func TestCalendarConsentAcrossCapabilityChanges(t *testing.T) {
	f := savedFixture(t)
	general := grantSavedEvent(t, f.c, "write", "", "")
	calendar := grantSavedEvent(t, f.c, "write", "write", "read")
	id, _ := splitToken(calendar, "a")
	readGrant := func() Grant {
		t.Helper()
		grant, err := f.c.Store.Get(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return grant
	}
	before := readGrant()
	for _, generic := range []bool{false, true, false} {
		f.c.Calendar = nil
		if generic {
			f.c.Calendar, _ = mockCalendar(t)
		}
		for _, access := range []string{general, calendar} {
			got := requestTo(t, f.c, "/mcp", access, listTools, 200)
			if strings.Contains(got, `"name":"`+toolHappeningOpen+`"`) != (generic && access == calendar) ||
				strings.Contains(got, `"name":"`+toolSavedEventOpen+`"`) != (access == calendar) {
				t.Fatal("tool capabilities do not follow the existing Calendar authorization")
			}
		}
		if after := readGrant(); !reflect.DeepEqual(before, after) || after.Calendar["one"] != "write" {
			t.Fatal("the capability change mutated consent")
		}
	}
}

func TestSavedEventParticipantSelectionLimit(t *testing.T) {
	f := savedFixture(t)
	access := grantSavedEvent(t, f.c, "write", "write", "read")
	init := savedCard[savedEventCardInit](t, createSavedFixtureEvent(t, f, access, false))
	key := SavedEventKey{SpaceID: "one", EventID: "event", CreateToken: init.Token}
	f.view.Participants = nil
	var ids []string
	for i := 1; i <= 51; i++ {
		id := fmt.Sprintf("member_%02d", i)
		ids = append(ids, id)
		f.view.Participants = append(f.view.Participants, SavedEventParticipant{ContactID: id, DisplayName: id})
	}
	change := SavedEventChange{SavedEventKey: key, Review: f.view.Review, RequestID: testSetupID, ContactIDs: ids}
	before := f.loads
	if out := callCard(t, f.c, access, toolSavedEventReview, change); !out.IsError || f.loads != before {
		t.Fatal("oversized selection reached directory verification", out)
	}
	change.ContactIDs = ids[:50]
	review := savedCard[savedEventReviewCard](t, callCard(t, f.c, access, toolSavedEventReview, change))
	if len(review.Confirmation.ContactIDs) != 50 || len(review.Names) != 50 {
		t.Fatal(review)
	}
	if outcome := savedCard[map[string]bool](t, callCard(t, f.c, access, toolSavedEventSave, review.Confirmation)); !outcome["applied"] || len(f.last.ContactIDs) != 50 {
		t.Fatal(outcome)
	}
}

func TestSavedEventCurrencySuggestionIsPrivateAndIndependentOfReview(t *testing.T) {
	f := savedFixture(t)
	f.view.SuggestedCurrency, f.view.CurrencySource = "GBP", "space_primary"
	f.view.NeedsCountry = true
	var lookedUp string
	f.c.CurrencySetup = &CurrencySetupService{CountryCurrency: func(country string) (string, bool) {
		lookedUp = country
		return "EUR", true
	}}
	load := f.c.SavedEvents.Load
	var selection []string
	f.c.SavedEvents.Load = func(ctx context.Context, a SavedEventAccess, key SavedEventKey) (SavedEventView, error) {
		selection = a.ReviewContactIDs
		return load(ctx, a, key)
	}
	access := grantSavedEvent(t, f.c, "write", "write", "")
	created := createSavedFixtureEvent(t, f, access, false)
	init := savedCard[savedEventCardInit](t, created)
	if init.View == nil || init.View.SuggestedCurrency != "GBP" || init.View.CurrencySource != "space_primary" || init.View.NeedsCountry || selection != nil {
		t.Fatalf("bad initial suggestion: %+v", init.View)
	}
	public, _ := json.Marshal([]any{created.StructuredContent, created.Content})
	if strings.Contains(string(public), "GBP") || strings.Contains(string(public), "space_primary") {
		t.Fatalf("private currency suggestion appeared in model content: %s", public)
	}
	key := SavedEventKey{SpaceID: "one", EventID: "event", CreateToken: init.Token}
	f.view.SuggestedCurrency = "malformed"
	if got := savedCard[SavedEventView](t, callCard(t, f.c, access, toolSavedEventOpen, key)); got.SuggestedCurrency != "" || got.CurrencySource != "" || !got.NeedsCountry {
		t.Fatal("bad currency suggestion was exposed instead of country setup", got)
	}
	f.view.SuggestedCurrency = "GBP"
	look := savedEventOpenInput{SavedEventKey: key, Country: "IE"}
	if got := savedCard[map[string]string](t, callCard(t, f.c, access, toolSavedEventOpen, look)); got["suggested_currency"] != "EUR" || lookedUp != "IE" || selection == nil || len(selection) != 0 {
		t.Fatal(got, lookedUp)
	}
	change := SavedEventChange{SavedEventKey: key, Review: f.view.Review, RequestID: testSetupID,
		ExpectedCost: &SavedEventExpectedCost{AmountMinor: 2105, Currency: "USD"}}
	confirmed := savedCard[savedEventReviewCard](t, callCard(t, f.c, access, toolSavedEventReview, change))
	if selection == nil || len(selection) != 0 || !sameExpectedCost(confirmed.Confirmation.ExpectedCost, change.ExpectedCost) || f.saves != 0 {
		t.Fatal("cost-only review changed the currency, loaded participants or saved", selection, confirmed)
	}
	withReceipt := look
	withReceipt.SavedConfirmation = &confirmed.Confirmation
	if out := callCard(t, f.c, access, toolSavedEventOpen, withReceipt); !out.IsError {
		t.Fatal("country lookup accepted a receipt projection", out)
	}
	f.view.CanAddExpectedCost = false
	if got := savedCard[SavedEventView](t, callCard(t, f.c, access, toolSavedEventOpen, key)); got.SuggestedCurrency != "" || got.CurrencySource != "" || got.NeedsCountry {
		t.Fatal("currency options leaked when an event cannot add a cost", got)
	}
	lookedUp = ""
	if got := savedCard[map[string]string](t, callCard(t, f.c, access, toolSavedEventOpen, look)); got["suggested_currency"] != "" || lookedUp != "" {
		t.Fatal("country lookup ran for an ineligible event", got, lookedUp)
	}
}

func TestSavedEventRetryUsesReceiptAndCurrentEligibility(t *testing.T) {
	base := SavedEventReview{Version: 3, StateFingerprint: "state", ExpiresAt: time.Now().Add(time.Minute)}
	change := SavedEventChange{
		SavedEventKey: SavedEventKey{SpaceID: "one", EventID: "event", CreateToken: "signed-create"},
		Review:        base, RequestID: testSetupID, ContactIDs: []string{"north"},
		ExpectedCost: &SavedEventExpectedCost{AmountMinor: 2105, Currency: "EUR"},
	}
	view := SavedEventView{Review: base, CanAddExpectedCost: true,
		Participants: []SavedEventParticipant{{ContactID: "north", DisplayName: "Casey Lane"}},
	}
	tests := []struct {
		name          string
		loadErr       error
		changed       bool
		race, lastErr bool
		expired       bool
		want          string
		receipts      int
	}{
		{name: "unchanged", want: "can_retry", receipts: 1},
		{name: "expired receipt miss", expired: true, want: "expired", receipts: 1},
		{name: "different fingerprint", changed: true, want: "stale", receipts: 2},
		{name: "member merged", loadErr: ErrSavedEventMemberStale, want: "member_stale", receipts: 2},
		{name: "original schedule changed", loadErr: ErrEditStale, want: "stale", receipts: 2},
		{name: "save finishes during the lookup", changed: true, race: true, want: "applied", receipts: 2},
		{name: "lookup failure keeps result unknown", loadErr: errors.New("synthetic failure"), want: "error", receipts: 1},
		{name: "second receipt failure keeps result unknown", changed: true, lastErr: true, want: "error", receipts: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loads, receipts := 0, 0
			service := &SavedEventService{
				Result: func(_ context.Context, access SavedEventAccess, request SavedEventChange) (bool, error) {
					receipts++
					if err := access.VerifyConfirmation(request); err != nil {
						t.Fatal(err)
					}
					if receipts == 2 && tt.lastErr {
						return false, errors.New("synthetic receipt error")
					}
					return receipts == 2 && tt.race, nil
				},
				Load: func(_ context.Context, access SavedEventAccess, key SavedEventKey) (SavedEventView, error) {
					loads++
					if access.SavedConfirmation != nil || !reflect.DeepEqual(access.ReviewContactIDs, change.ContactIDs) || access.VerifyCreateToken(key.CreateToken) != nil {
						t.Fatal("retry eligibility did not use only the selected contacts and create proof")
					}
					current := view
					if tt.changed {
						current.Review.StateFingerprint = "renamed"
						current.Title = "Renamed event"
					}
					return current, tt.loadErr
				},
			}
			until, wantLoads := base.ExpiresAt, 1
			if tt.expired {
				until, wantLoads = time.Now().Add(-time.Minute), 0
			}
			out, err := checkSavedEventResult(t.Context(), service, SavedEventAccess{ContactsRead: true}, change, until, false)
			if loads != wantLoads || receipts != tt.receipts {
				t.Fatalf("got %d keyed rechecks and %d receipts", loads, receipts)
			}
			if tt.want == "error" {
				if !errors.Is(err, errLoad) {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			flags := savedCard[map[string]any](t, out)
			if flags[tt.want] != true || (tt.want != "can_retry" && flags["can_retry"] == true) {
				t.Fatal(flags)
			}
			if tt.changed && tt.want == "stale" && flags["view"] != nil {
				t.Fatal(flags)
			}
		})
	}
}

func TestSavedEventConfirmationSnapshot(t *testing.T) {
	change := SavedEventChange{SavedEventKey: SavedEventKey{SpaceID: "one", EventID: "event"}, Review: SavedEventReview{StateFingerprint: "state", ExpiresAt: time.Now()}, RequestID: testSetupID, ContactIDs: []string{"a"}}
	trusted := (SavedEventAccess{}).withConfirmation(change)
	if err := trusted.VerifyConfirmation(change); err != nil {
		t.Fatal(err)
	}
	change.ContactIDs[0] = "b"
	if err := trusted.VerifyConfirmation(change); !errors.Is(err, errReview) {
		t.Fatal("changed participant selection was accepted")
	}
}

func TestSavedEventRequiresRecognizedCreateOutput(t *testing.T) {
	f := savedFixture(t)
	result := &mcp.CallToolResult{StructuredContent: json.RawMessage(`{"event_id":""}`)}
	original := json.RawMessage(`{"private-original-marker":true}`)
	wrapper := f.c.savedEventCreateMetadata(cardSession{}, SavedEventAccess{}, testCreateID, &original, true)
	wrapped := wrapper(func(context.Context, string, mcp.Request) (mcp.Result, error) { return result, nil })
	out, err := wrapped(t.Context(), "tools/call", nil)
	if err != nil || out != result || result.Meta[savedEventMeta] != nil || f.sealed != 0 {
		t.Fatal(out, err)
	}
}
