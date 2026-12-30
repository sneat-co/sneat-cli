package sneatapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"testing"

	"github.com/sneat-co/listus/backend/dbo4listus"
	"github.com/sneat-co/listus/backend/dto4listus"
)

// TestAssistantCalls checks the method, the address and the body of the calls
// that the MCP server makes, and that the answer is read.
func TestAssistantCalls(t *testing.T) {
	name, empty := "Car", ""
	items := dto4listus.CreateListItemsRequest{Items: []dto4listus.CreateListItemRequest{{ListItemBase: dbo4listus.ListItemBase{Title: "milk"}}}}
	items.SpaceID, items.ListID = "f1", "buy!groceries"
	mark := dto4listus.ListItemsSetIsDoneRequest{IsDone: true}
	mark.SpaceID, mark.ListID, mark.ItemIDs = "f1", "buy!groceries", []string{"a"}
	repeated := &AlreadyApplied{AppliedAt: "2027-01-10T09:30:00Z", ResultIDs: []string{"a"}}
	const alreadyApplied = `"alreadyApplied":{"appliedAt":"2027-01-10T09:30:00Z","resultIDs":["a"]}`

	tests := []struct {
		name   string
		call   func(context.Context, *Client) (any, error)
		want   string // method and address
		body   string
		answer string
		out    any
	}{
		{
			"MySpaces",
			func(ctx context.Context, c *Client) (any, error) { return c.MySpaces(ctx) },
			"GET /spaces/my_spaces", "",
			`{"spaces":[{"id":"f1","type":"family","title":"","timeZone":"Europe/Dublin"}]}`,
			[]MySpace{{ID: "f1", Type: "family", TimeZone: "Europe/Dublin"}},
		}, {
			"Lists",
			func(ctx context.Context, c *Client) (any, error) { return c.Lists(ctx, "f1") },
			"GET /listus/lists?spaceID=f1", "",
			`{"lists":[{"id":"buy!groceries","type":"buy","title":"Groceries","emoji":"","itemsCount":3}]}`,
			[]ListBrief{{ID: "buy!groceries", Type: "buy", Title: "Groceries", ItemsCount: 3}},
		}, {
			"List",
			func(ctx context.Context, c *Client) (any, error) { return c.List(ctx, "f1", "buy!groceries", "p&2") },
			"GET /listus/list?cursor=p%262&limit=100&listID=buy%21groceries&spaceID=f1", "",
			`{"id":"buy!groceries","type":"buy","title":"Groceries","items":[{"id":"a","title":"milk","isDone":true,"quantity":1.5,"unit":"L"}],"total":101}`,
			ListPage{ID: "buy!groceries", Type: "buy", Title: "Groceries", Total: 101, Items: []ListItem{{ID: "a", Title: "milk", IsDone: true, Quantity: 1.5, Unit: "L"}}},
		}, {
			"AddListItems",
			func(ctx context.Context, c *Client) (any, error) {
				out, err := c.AddListItems(ctx, AddListItemsRequest{CreateListItemsRequest: items, RequestID: "r"})
				return out.AlreadyOpen, err
			},
			"POST /listus/list_items_create", `{"spaceID":"f1","listID":"buy!groceries","items":[{"id":"","title":"milk"}],"requestID":"r"}`,
			`{"items":[{"id":"a","title":"milk","status":"done"}],"alreadyOpen":["a"]}`,
			[]string{"a"},
		}, {
			"MarkListItems",
			func(ctx context.Context, c *Client) (any, error) {
				return c.MarkListItems(ctx, MarkListItemsRequest{ListItemsSetIsDoneRequest: mark, RequestID: "r"})
			},
			"POST /listus/list_items_set_is_done", `{"spaceID":"f1","listID":"buy!groceries","itemIDs":["a"],"isDone":true,"requestID":"r"}`,
			`{"items":[{"id":"a","title":"milk","isDone":true}],` + alreadyApplied + `}`,
			MarkListItemsResponse{Items: []ListItem{{ID: "a", Title: "milk", IsDone: true}}, AlreadyApplied: repeated},
		}, {
			"Agenda",
			func(ctx context.Context, c *Client) (any, error) {
				return c.Agenda(ctx, AgendaQuery{SpaceID: "f1", From: "2027-01-10", To: "2027-01-16", TimeZone: "Europe/Dublin"})
			},
			"GET /happenings/agenda?from=2027-01-10&limit=100&spaceID=f1&timeZone=Europe%2FDublin&to=2027-01-16", "",
			`{"timeZone":"Europe/Dublin","events":[{"eventID":"h1","slotID":"s1","title":"Swimming","start":"s","end":"e","allDay":true,"repeats":true,"status":"active"}],"nextCursor":"n"}`,
			AgendaPage{TimeZone: "Europe/Dublin", NextCursor: "n", Events: []AgendaEvent{{EventID: "h1", SlotID: "s1", Title: "Swimming", Start: "s", End: "e", AllDay: true, Repeats: true, Status: "active"}}},
		}, {
			"AddEvent",
			func(ctx context.Context, c *Client) (any, error) {
				return c.AddEvent(ctx, AddEventRequest{RequestID: "r"})
			},
			"POST /happenings/create_happening", `{"spaceID":"","happening":null,"requestID":"r"}`,
			`{` + alreadyApplied + `}`,
			AddEventResponse{AlreadyApplied: repeated},
		}, {
			"Assets",
			func(ctx context.Context, c *Client) (any, error) { return c.Assets(ctx, "f1", "") },
			"GET /assetus/assets?limit=100&spaceID=f1", "",
			`{"assets":[{"id":"car","asset":{"name":"Car","extraType":"document","extra":{"expiresOn":"2027-05-01"}},"revision":"r1"}],"nextCursor":"n"}`,
			AssetsPage{NextCursor: "n", Assets: []AssetAnswer{{ID: "car", Revision: "r1", Asset: func() *AssetRecord {
				a := &AssetRecord{Name: "Car"}
				a.Extra.ExpiresOn = "2027-05-01"
				return a
			}()}}},
		}, {
			"Asset",
			func(ctx context.Context, c *Client) (any, error) { return c.Asset(ctx, "f1", "car") },
			"GET /assetus/asset?assetID=car&spaceID=f1", "",
			`{"id":"car","asset":{"name":"Car","dateInsuredTill":"2027-05-01"},"revision":"r1"}`,
			AssetAnswer{ID: "car", Revision: "r1", Asset: &AssetRecord{Name: "Car", DateInsuredTill: "2027-05-01"}},
		}, {
			"CreateAsset",
			func(ctx context.Context, c *Client) (any, error) {
				return c.CreateAsset(ctx, CreateAssetRequest{SpaceID: "f1", RequestID: "r", AssetFields: AssetFields{Name: &name}})
			},
			"POST /assetus/create_asset", `{"spaceID":"f1","requestID":"r","name":"Car"}`,
			`{"id":"car","asset":{"name":"Car"}}`,
			AssetAnswer{ID: "car", Asset: &AssetRecord{Name: "Car"}},
		}, {
			"PatchAsset clears a field that is empty",
			func(ctx context.Context, c *Client) (any, error) {
				return c.PatchAsset(ctx, PatchAssetRequest{SpaceID: "f1", AssetID: "car", Revision: "r1", RequestID: "r", AssetFields: AssetFields{Notes: &empty}})
			},
			"POST /assetus/patch_asset", `{"spaceID":"f1","assetID":"car","revision":"r1","requestID":"r","notes":""}`,
			`{"id":"car",` + alreadyApplied + `}`,
			AssetAnswer{ID: "car", AlreadyApplied: repeated},
		}, {
			"RepoSaving",
			func(ctx context.Context, c *Client) (any, error) { return c.RepoSaving(ctx, "f1") },
			"GET /ovdb/repo_saving?spaceID=f1", "",
			`{"state":"on","canManage":true,"repository":{"fullName":"alice/family","url":"https://github.com/alice/family"},"lastSavedAt":"2027-01-10T09:30:00Z","lastCommitURL":"https://github.com/alice/family/commit/abc","waiting":true}`,
			RepoSavingStatus{
				State:         "on",
				CanManage:     true,
				Repository:    &RepoSavingRepository{FullName: "alice/family", URL: "https://github.com/alice/family"},
				LastSavedAt:   "2027-01-10T09:30:00Z",
				LastCommitURL: "https://github.com/alice/family/commit/abc",
				Waiting:       true,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
				if got := r.Method + " " + r.URL.RequestURI(); got != tt.want {
					t.Errorf("called %s, want %s", got, tt.want)
				}
				if body, _ := io.ReadAll(r.Body); !sameJSON(string(body), tt.body) {
					t.Errorf("sent %s, want %s", body, tt.body)
				}
				_, _ = io.WriteString(w, tt.answer)
			})
			out, err := tt.call(t.Context(), c)
			if err != nil || !reflect.DeepEqual(out, tt.out) {
				t.Errorf("got %+v, %v, want %+v", out, err, tt.out)
			}
		})
	}
}

func sameJSON(a, b string) bool {
	if a == b {
		return true
	}
	var x, y any
	return json.Unmarshal([]byte(a), &x) == nil && json.Unmarshal([]byte(b), &y) == nil && reflect.DeepEqual(x, y)
}

// An older server answers without content.
func TestMarkListItems_NoContent(t *testing.T) {
	c := clientFor(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	if out, err := c.MarkListItems(t.Context(), MarkListItemsRequest{}); err != nil || out.Items != nil {
		t.Fatal(out, err)
	}
}
