package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var errSecret = errors.New("raw body: milk for Alice")

// fakeAPI answers every call with fail, or with the result that a test set.
// Changes are recorded with their request IDs.
type fakeAPI struct {
	fail       func(try int) error
	trying     func(context.Context) // called at the start of adding items
	requestIDs []string

	spaces       []Space
	added        AddedListItems
	marked       MarkedListItems
	event        NewEvent
	created      CreatedEvent
	events       EventsPage
	assets       AssetsPage
	saved        SavedAsset
	patch        AssetPatch
	githubStatus GitHubSavingStatus
}

func newFakeAPI() *fakeAPI {
	return &fakeAPI{
		spaces:       []Space{{ID: "f1", Type: "family"}},
		added:        AddedListItems{Items: []ListItem{{ID: "a", Title: "milk"}}},
		marked:       MarkedListItems{Items: []ListItem{{ID: "a", Title: "milk", Done: true}}},
		created:      CreatedEvent{ID: "h1", Title: "Dentist", Start: "2027-01-12T15:00", End: "2027-01-12T16:00", TimeZone: "Europe/Dublin"},
		events:       EventsPage{Events: []Event{{ID: "h1"}}, Unreadable: []UnreadableEvent{}},
		assets:       AssetsPage{Assets: []Asset{{ID: "car", Notes: "long", Description: "long", Revision: "r1"}}},
		saved:        SavedAsset{Asset: &Asset{ID: "car"}},
		githubStatus: GitHubSavingStatus{State: "on", CanManage: true, Repository: &GitHubSavingRepository{FullName: "alice/family", URL: "https://github.com/alice/family"}, LastSavedAt: "2027-01-10T09:30:00Z", LastCommitURL: "https://github.com/alice/family/commit/abc"},
	}
}

func (f *fakeAPI) read() error {
	if f.fail == nil {
		return nil
	}
	return f.fail(len(f.requestIDs))
}

func (f *fakeAPI) changed(requestID string) error {
	f.requestIDs = append(f.requestIDs, requestID)
	return f.read()
}

func (f *fakeAPI) Spaces(context.Context) ([]Space, error) { return f.spaces, f.read() }

func (f *fakeAPI) Lists(context.Context, string) ([]List, error) {
	return []List{{ID: "buy!groceries", Type: "buy"}, {ID: "old", Type: "do"}}, f.read()
}

func (f *fakeAPI) List(_ context.Context, _, listID, _ string) (ListPage, error) {
	return ListPage{ID: listID, Items: []ListItem{}}, f.read()
}

func (f *fakeAPI) AddListItems(ctx context.Context, requestID string, _ NewListItems) (AddedListItems, error) {
	if f.trying != nil {
		f.trying(ctx)
	}
	return f.added, f.changed(requestID)
}

func (f *fakeAPI) SetListItemsDone(_ context.Context, requestID string, _ ListItemsDone) (MarkedListItems, error) {
	return f.marked, f.changed(requestID)
}

func (f *fakeAPI) Events(context.Context, EventsQuery) (EventsPage, error) { return f.events, f.read() }

func (f *fakeAPI) CreateEvent(_ context.Context, requestID string, event NewEvent) (CreatedEvent, error) {
	f.event = event
	return f.created, f.changed(requestID)
}

func (f *fakeAPI) Assets(context.Context, string, string) (AssetsPage, error) {
	return f.assets, f.read()
}

func (f *fakeAPI) Asset(_ context.Context, _, assetID string) (Asset, error) {
	return Asset{ID: assetID, Name: "Car", Category: "vehicles", Notes: "n", Revision: "r1"}, f.read()
}

func (f *fakeAPI) CreateAsset(_ context.Context, requestID, _ string, _ AssetFields) (SavedAsset, error) {
	return f.saved, f.changed(requestID)
}

func (f *fakeAPI) PatchAsset(_ context.Context, requestID string, patch AssetPatch) (SavedAsset, error) {
	f.patch = patch
	return f.saved, f.changed(requestID)
}

func (f *fakeAPI) GitHubSavingStatus(context.Context, string) (GitHubSavingStatus, error) {
	return f.githubStatus, f.read()
}

// fails returns a fail function that always reports kind.
func fails(kind Kind) func(int) error {
	return func(int) error { return &APIError{Kind: kind, Err: errSecret} }
}

// fakeClock moves only when a change sleeps.
type fakeClock struct {
	now    time.Time
	pauses []time.Duration
	// sleeping is called for each pause. Its error ends the sleep early.
	sleeping func() error
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.pauses = append(c.pauses, d)
	c.now = c.now.Add(d)
	if c.sleeping != nil {
		return c.sleeping()
	}
	return nil
}

type counted struct {
	tool   string
	failed Kind
}

// connect starts a server with o and returns a client for it, and the counts.
func connect(t *testing.T, o Options) (*mcp.ClientSession, *[]counted) {
	t.Helper()
	var counts []counted
	o.Count = func(tool string, failed Kind) { counts = append(counts, counted{tool, failed}) }
	serverSide, clientSide := mcp.NewInMemoryTransports()
	if _, err := New(o).Connect(t.Context(), serverSide, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session, &counts
}

// call returns the text of the result, and whether it is an error.
func call(t *testing.T, session *mcp.ClientSession, tool string, arguments any) (text string, isError bool) {
	t.Helper()
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil {
		t.Fatalf("%s: protocol error: %v", tool, err)
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

type args = map[string]any

// goodCalls has one valid call for each tool.
var goodCalls = map[string]args{
	"spaces_list":         {},
	"lists_list":          {"space_id": "f1"},
	"list_get":            {"space_id": "f1", "list_id": "buy!groceries"},
	"list_items_add":      {"space_id": "f1", "list_id": "buy!groceries", "items": []args{{"title": "milk"}}},
	"list_items_set_done": {"space_id": "f1", "list_id": "buy!groceries", "item_ids": []string{"a"}, "done": true},
	"events_list":         {"space_id": "f1", "from": "2027-01-10", "to": "2027-01-16"},
	"event_create":        {"space_id": "f1", "title": "Dentist", "start": "2027-01-12T15:00", "end": "2027-01-12T16:00", "time_zone": "Europe/Dublin"},
	"assets_list":         {"space_id": "f1"},
	"asset_get":           {"space_id": "f1", "asset_id": "car"},
	"asset_save":          {"space_id": "f1", "name": "Car", "category": "vehicles"},
	"space_github_status": {"space_id": "f1"},
}

// good returns the valid call with some arguments replaced, or removed by nil.
func good(tool string, change args) args {
	out := args{}
	for k, v := range goodCalls[tool] {
		out[k] = v
	}
	for k, v := range change {
		out[k] = v
		if v == nil {
			delete(out, k)
		}
	}
	return out
}

func TestAPIError(t *testing.T) {
	err := &APIError{Kind: KindConflict, Err: errSecret}
	if !errors.Is(err, errSecret) || err.Error() != "conflict: "+errSecret.Error() {
		t.Fatal(err)
	}
	if got := kindOf(fmt.Errorf("wrapped: %w", err)); got != KindConflict {
		t.Fatal(got)
	}
	if got := kindOf(errSecret); got != KindInternal {
		t.Fatal(got)
	}
}

func TestRealClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c realClock
		started := c.Now()
		if err := c.Sleep(t.Context(), time.Minute); err != nil || c.Now().Sub(started) != time.Minute {
			t.Fatal(err, c.Now().Sub(started))
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := c.Sleep(ctx, time.Minute); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}
