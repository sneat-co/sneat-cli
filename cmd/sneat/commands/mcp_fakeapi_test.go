package commands

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/sneat-co/calendarius/backend/dto4calendarius"
	"github.com/sneat-co/listus/backend/dto4listus"
	"github.com/sneat-co/sneat-cli/internal/sneatapi"
)

type obj = map[string]any

// fakeSneat is the Sneat API as the agreed contract describes it, for one
// person with a family Space f1. It keeps receipts, so a repeated request does
// not make a change twice.
type fakeSneat struct {
	t   *testing.T
	url string

	mu sync.Mutex
	// loseAnswers is how many of the next changes are made without an answer.
	loseAnswers int
	// down makes every call fail.
	down             bool
	otherToken       string   // a second account with access to the same Space
	changes          []string // the request ID of each change that arrived
	receipts         map[string]receipt
	items            []obj
	events           []dto4calendarius.CreateHappeningRequest
	car              obj
	revision         int
	repoSavingStatus obj
	repoSaving404    bool
}

type receipt struct {
	content any
	ids     []string
}

func newFakeSneat(t *testing.T) *fakeSneat {
	f := &fakeSneat{t: t, receipts: map[string]receipt{}, revision: 1, car: obj{
		"name": "Car", "category": "vehicles", "status": "active", "condition": "good", "dateInsuredTill": "2027-05-01",
	}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	f.url = srv.URL + "/v0/"
	return f
}

const appliedAt = "2027-01-10T09:30:00Z"

func (f *fakeSneat) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	answer := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	refuse := func(status int) { answer(status, obj{"error": "raw server text about Alice"}) }
	if f.down {
		refuse(http.StatusServiceUnavailable)
		return
	}
	if auth := r.Header.Get("Authorization"); auth != "Bearer token" && (f.otherToken == "" || auth != "Bearer "+f.otherToken) {
		refuse(http.StatusUnauthorized)
		return
	}
	q := r.URL.Query()
	var body obj
	raw := json.RawMessage{}
	if r.Method == http.MethodPost {
		if int(r.ContentLength) > sneatapi.MaxRequestBytes {
			refuse(http.StatusBadRequest)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil || json.Unmarshal(raw, &body) != nil {
			refuse(http.StatusBadRequest)
			return
		}
		q.Set("spaceID", fmt.Sprint(body["spaceID"]))
	}
	if r.URL.Path != "/v0/spaces/my_spaces" && q.Get("spaceID") != "f1" {
		refuse(http.StatusUnauthorized) // the same for a Space that does not exist
		return
	}

	// change makes a change once per request ID. As in the server, access and
	// the request ID come first, and what depends on stored data comes after:
	// make returns another status if it refuses the change.
	change := func(status int, make func() (refused int, ids []string, body obj), again func(ids []string) obj) {
		id, _ := body["requestID"].(string)
		f.changes = append(f.changes, id)
		delete(body, "requestID")
		var out obj
		if old, ok := f.receipts[id]; !ok {
			var ids []string
			var refused int
			if refused, ids, out = make(); refused != 0 {
				refuse(refused)
				return
			}
			f.receipts[id] = receipt{body, ids}
		} else if !reflect.DeepEqual(old.content, any(body)) {
			refuse(http.StatusConflict)
			return
		} else {
			out = again(old.ids)
			out["alreadyApplied"] = obj{"appliedAt": appliedAt, "resultIDs": old.ids}
		}
		if f.loseAnswers > 0 {
			f.loseAnswers--
			panic(http.ErrAbortHandler) // drops the connection
		}
		answer(status, out)
	}
	page := func(n int) (from, to int, next obj, ok bool) {
		limit, err := strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			refuse(http.StatusBadRequest)
			return
		}
		next = obj{}
		if cursor := q.Get("cursor"); cursor != "" {
			if from, err = strconv.Atoi(cursor); err != nil || from > n {
				refuse(http.StatusConflict) // the data changed
				return
			}
		}
		if to = min(from+limit, n); to < n {
			next["nextCursor"] = strconv.Itoa(to)
		}
		return from, to, next, true
	}

	switch r.Method + " " + r.URL.Path {
	case "GET /v0/spaces/my_spaces":
		answer(200, obj{"spaces": []obj{{"id": "f1", "type": "family", "title": "", "timeZone": "Europe/Dublin"}}})
	case "GET /v0/listus/lists":
		answer(200, obj{"lists": []obj{{"id": "buy!groceries", "type": "buy", "title": "Groceries", "emoji": "", "itemsCount": len(f.items)}}})
	case "GET /v0/listus/list":
		if q.Get("listID") != "buy!groceries" {
			refuse(http.StatusNotFound)
			return
		}
		if from, to, out, ok := page(len(f.items)); ok {
			out["id"], out["type"], out["title"], out["total"] = "buy!groceries", "buy", "Groceries", len(f.items)
			out["items"] = f.items[from:to]
			answer(200, out)
		}
	case "POST /v0/listus/list_items_create":
		var req dto4listus.CreateListItemsRequest
		if json.Unmarshal(raw, &req) != nil || req.Validate() != nil {
			refuse(http.StatusBadRequest)
			return
		}
		stored := func(item obj) obj {
			out := obj{"id": item["id"], "title": item["title"], "quantity": item["quantity"], "unit": item["unit"], "createdAt": appliedAt, "createdBy": "u1"}
			if item["isDone"] == true {
				out["status"] = "done"
			}
			return out
		}
		change(201, func() (refused int, ids []string, out obj) {
			items, open := []obj{}, []string{}
			for _, item := range req.Items {
				i := slices.IndexFunc(f.items, func(old obj) bool { return old["title"] == item.Title })
				if i < 0 {
					i = len(f.items)
					f.addItem(item.Title, item.Quantity, item.Unit)
				} else if f.items[i]["isDone"] == false {
					open = append(open, f.items[i]["id"].(string))
				}
				f.items[i]["isDone"] = false
				ids = append(ids, f.items[i]["id"].(string))
				items = append(items, stored(f.items[i]))
			}
			return 0, ids, obj{"items": items, "alreadyOpen": open}
		}, func(ids []string) obj {
			items := []obj{}
			for _, item := range f.byID(ids) {
				items = append(items, stored(item))
			}
			return obj{"items": items}
		})
	case "POST /v0/listus/list_items_set_is_done":
		var req dto4listus.ListItemsSetIsDoneRequest
		if json.Unmarshal(raw, &req) != nil || req.Validate() != nil {
			refuse(http.StatusBadRequest)
			return
		}
		change(200, func() (int, []string, obj) {
			if len(f.byID(req.ItemIDs)) == 0 {
				return http.StatusNotFound, nil, nil
			}
			for _, item := range f.byID(req.ItemIDs) {
				item["isDone"] = req.IsDone
			}
			return 0, req.ItemIDs, obj{"items": f.byID(req.ItemIDs)}
		}, func(ids []string) obj { return obj{"items": f.byID(ids)} })
	case "GET /v0/happenings/agenda":
		zone := q.Get("timeZone")
		if zone == "" {
			zone = "Europe/Dublin"
		}
		if _, _, out, ok := page(0); ok {
			events := []obj{}
			for i, event := range f.events {
				slot := event.Happening.Slots["s1"]
				events = append(events, obj{
					"eventID": "h" + strconv.Itoa(i+1), "slotID": "s1", "title": event.Happening.Title,
					"start": slot.Start.Date + "T" + slot.Start.Time + ":00+00:00", "end": slot.Start.Date + "T" + slot.End.Time + ":00+00:00",
					"allDay": false, "repeats": event.Happening.Type == "recurring", "status": "active",
				})
			}
			out["timeZone"], out["events"] = zone, events
			answer(200, out)
		}
	case "POST /v0/happenings/create_happening":
		var req dto4calendarius.CreateHappeningRequest
		if json.Unmarshal(raw, &req) != nil || req.Validate() != nil {
			refuse(http.StatusBadRequest)
			return
		}
		change(201, func() (int, []string, obj) {
			f.events = append(f.events, req)
			id := "h" + strconv.Itoa(len(f.events))
			return 0, []string{id}, obj{"id": id, "dbo": req.Happening}
		}, func(ids []string) obj { return obj{"id": ids[0], "dbo": req.Happening} })
	case "GET /v0/assetus/assets":
		if _, _, out, ok := page(1); ok {
			out["assets"] = []obj{{"id": "car", "asset": f.car, "revision": f.rev()}}
			answer(200, out)
		}
	case "GET /v0/assetus/asset":
		if q.Get("assetID") != "car" {
			refuse(http.StatusNotFound)
			return
		}
		answer(200, obj{"id": "car", "asset": f.car, "owner": obj{"spaceID": "f1"}, "revision": f.rev()})
	case "POST /v0/assetus/create_asset":
		change(201, func() (int, []string, obj) {
			return 0, []string{"new"}, obj{"id": "new", "asset": obj{"name": body["name"], "category": body["category"]}, "revision": "1"}
		}, func(ids []string) obj { return obj{"id": ids[0]} })
	case "POST /v0/assetus/patch_asset":
		change(200, func() (int, []string, obj) {
			if body["revision"] != f.rev() {
				return http.StatusConflict, nil, nil
			}
			for _, field := range []string{"notes", "dateInsuredTill"} {
				if v, ok := body[field]; ok {
					f.car[field] = v
				}
			}
			f.revision++
			return 0, []string{"car"}, obj{"id": "car", "asset": f.car, "revision": f.rev()}
		}, func([]string) obj { return obj{"id": "car", "asset": f.car, "revision": f.rev()} })
	case "GET /v0/ovdb/repo_saving":
		if f.repoSaving404 {
			http.NotFound(w, r)
			return
		}
		if f.repoSavingStatus != nil {
			answer(200, f.repoSavingStatus)
			return
		}
		answer(200, obj{"state": "off", "canManage": true, "waiting": false})
	default:
		f.t.Errorf("%s %s is not in the contract", r.Method, r.URL.Path)
		refuse(http.StatusNotFound)
	}
}

func (f *fakeSneat) rev() string { return "rev" + strconv.Itoa(f.revision) }

func (f *fakeSneat) addItem(title string, quantity float64, unit string) {
	f.items = append(f.items, obj{"id": "i" + strconv.Itoa(len(f.items)+1), "title": title, "isDone": false, "quantity": quantity, "unit": unit})
}

func (f *fakeSneat) byID(ids []string) []obj {
	found := []obj{}
	for _, item := range f.items {
		if slices.Contains(ids, item["id"].(string)) {
			found = append(found, item)
		}
	}
	return found
}

// do runs change while no call is being answered.
func (f *fakeSneat) do(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}
