package mcpapp

import (
	"context"
	"encoding/json"
	"errors"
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
	token := savedCard[map[string]string](t, created)["create_token"]
	if token == "" || f.sealed != 1 || created.IsError {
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
	if out := callCard(t, f.c, other, toolSavedEventOpen, key); !out.IsError || f.loads != 0 {
		t.Fatalf("different grant used create token: %v", out)
	}
	opened := callCard(t, f.c, access, toolSavedEventOpen, key)
	assertPrivate(opened)
	view := savedCard[SavedEventView](t, opened)
	if len(view.Participants) != 2 || !view.CanAddExpectedCost {
		t.Fatal(view)
	}
	change := SavedEventChange{SavedEventKey: key, Review: view.Review, RequestID: testSetupID, ContactIDs: []string{"north"}, ExpectedCost: &SavedEventExpectedCost{AmountMinor: 2105, Currency: "EUR"}}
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
	if f.saves != 0 || !reflect.DeepEqual(viewReview.Names, []string{"Casey Lane"}) || time.Until(in.Review.ExpiresAt) > reviewTTL {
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
	f.saveErr = nil
	if result := savedCard[map[string]bool](t, callCard(t, f.c, access, toolSavedEventSave, in)); !result["applied"] {
		t.Fatal(result)
	}
	if replay := createSavedFixtureEvent(t, f, access, true); replay.IsError || replay.Meta[savedEventMeta] != nil || f.sealed != 2 {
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
	if out := createSavedFixtureEvent(t, f, without, false); out.IsError || out.Meta[savedEventMeta] != nil || f.sealed != 0 {
		t.Fatal(out)
	}
	read := grantSavedEvent(t, f.c, "read", "write", "")
	if got := requestTo(t, f.c, "/mcp", read, listTools, 200); strings.Contains(got, toolSavedEventOpen) {
		t.Fatal("read-only grant advertised saved-event setup")
	}
	access := grantSavedEvent(t, f.c, "write", "write", "")
	token := savedCard[map[string]string](t, createSavedFixtureEvent(t, f, access, false))["create_token"]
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
	if out := callCard(t, f.c, access, toolSavedEventOpen, key); !out.IsError {
		t.Fatal(out)
	}
	if out := callCard(t, f.c, access, toolSavedEventReview, change); !out.IsError {
		t.Fatal(out)
	}
	f.loadErr = nil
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
	if out := callCard(t, f.c, access, toolSavedEventSave, expired); !out.IsError || f.saves != 0 {
		t.Fatal(out)
	}
	if result := savedCard[map[string]bool](t, callCard(t, f.c, access, toolSavedEventResult, expired)); result["applied"] || f.results != 1 {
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
