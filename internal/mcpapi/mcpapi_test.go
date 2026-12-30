package mcpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/calendarius/backend/dto4calendarius"
	"github.com/sneat-co/sneat-cli/internal/mcpserver"
	"github.com/sneat-co/sneat-cli/internal/sneatapi"
	"github.com/sneat-co/sneat-cli/internal/sneatauth"
	"github.com/sneat-co/sneat-cli/internal/tokensrc"
	"golang.org/x/oauth2"
)

const requestID = "123e4567-e89b-42d3-a456-426614174000"

type token struct{ err error }

func (t token) Token() (*oauth2.Token, error) { return &oauth2.Token{AccessToken: "t"}, t.err }

// answering returns an API that gets one answer, and the body that it sent.
func answering(t *testing.T, status int, answer string) (api API, sent *[]byte) {
	t.Helper()
	sent = new([]byte)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*sent, _ = io.ReadAll(r.Body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	return New(sneatapi.New(srv.URL, token{}, srv.Client())), sent
}

func kind(t *testing.T, err error) mcpserver.Kind {
	t.Helper()
	e, ok := errors.AsType[*mcpserver.APIError](err)
	if !ok {
		t.Fatalf("err = %#v", err)
	}
	return e.Kind
}

func TestFailureKinds(t *testing.T) {
	for status, want := range map[int]mcpserver.Kind{
		400: mcpserver.KindInvalid,
		401: mcpserver.KindNoAccess,
		403: mcpserver.KindNoAccess,
		404: mcpserver.KindNotFound,
		405: mcpserver.KindNotOffered,
		409: mcpserver.KindConflict,
		429: mcpserver.KindRefused,
		500: mcpserver.KindUnavailable,
		503: mcpserver.KindUnavailable,
	} {
		api, _ := answering(t, status, `{"error":{"message":"raw"}}`)
		_, err := api.Lists(t.Context(), "f1")
		if got := kind(t, err); got != want {
			t.Errorf("%d is %s, want %s", status, got, want)
		}
	}
	// Every call reports its failure.
	api, _ := answering(t, 404, `{"error":{"message":"raw"}}`)
	ctx := t.Context()
	calls := map[string]func() error{
		"List":             func() error { _, err := api.List(ctx, "", "", ""); return err },
		"AddListItems":     func() error { _, err := api.AddListItems(ctx, "", mcpserver.NewListItems{}); return err },
		"SetListItemsDone": func() error { _, err := api.SetListItemsDone(ctx, "", mcpserver.ListItemsDone{}); return err },
		"Events":           func() error { _, err := api.Events(ctx, mcpserver.EventsQuery{}); return err },
		"CreateEvent":      func() error { _, err := api.CreateEvent(ctx, "", mcpserver.NewEvent{}); return err },
		"Assets":           func() error { _, err := api.Assets(ctx, "", ""); return err },
		"Asset":            func() error { _, err := api.Asset(ctx, "", ""); return err },
		"CreateAsset":      func() error { _, err := api.CreateAsset(ctx, "", "", mcpserver.AssetFields{}); return err },
		"PatchAsset":       func() error { _, err := api.PatchAsset(ctx, "", mcpserver.AssetPatch{}); return err },
	}
	for name, call := range calls {
		if err := call(); err == nil || kind(t, err) != mcpserver.KindNotFound {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The API is older than this program and does not know the address.
func TestFailureKinds_NoSuchCall(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	_, err := New(sneatapi.New(srv.URL, token{}, nil)).Lists(t.Context(), "f1")
	if got := kind(t, err); got != mcpserver.KindNotOffered {
		t.Error(got)
	}
}

func TestFailureKinds_NoAnswer(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	_, err := New(sneatapi.New(srv.URL, token{}, nil)).Lists(t.Context(), "f1")
	if got := kind(t, err); got != mcpserver.KindUnavailable {
		t.Error(got)
	}
	api, _ := answering(t, 200, "<html>")
	if _, err = api.Lists(t.Context(), "f1"); kind(t, err) != mcpserver.KindBadAnswer {
		t.Error(err)
	}
}

func TestFailureKinds_SignIn(t *testing.T) {
	renewal := func(err error) error { return &tokensrc.RefreshError{Err: err} }
	for name, tt := range map[string]struct {
		err  error
		want mcpserver.Kind
	}{
		"nobody signed in":  {errors.New("no session"), mcpserver.KindSignIn},
		"account changed":   {tokensrc.ErrAccountChanged, mcpserver.KindAccountChanged},
		"sign-in ended":     {renewal(&sneatauth.StatusError{StatusCode: 400, Message: "TOKEN_EXPIRED"}), mcpserver.KindSignIn},
		"outage":            {renewal(&sneatauth.StatusError{StatusCode: 503}), mcpserver.KindUnavailable},
		"too many requests": {renewal(&sneatauth.StatusError{StatusCode: 429, Message: "RESOURCE_EXHAUSTED"}), mcpserver.KindUnavailable},
		"answer cut off":    {renewal(errors.New("unexpected end of JSON input")), mcpserver.KindUnavailable},
		"no token in time":  {context.DeadlineExceeded, mcpserver.KindUnavailable},
		"call stopped":      {renewal(context.Canceled), mcpserver.KindUnavailable},
		"no connection":     {renewal(&url.Error{Op: "Post", URL: "x", Err: io.EOF}), mcpserver.KindUnavailable},
	} {
		_, err := New(sneatapi.New("http://unused", token{tt.err}, nil)).Spaces(t.Context())
		if got := kind(t, err); got != tt.want {
			t.Errorf("%s is %s, want %s", name, got, tt.want)
		}
	}
	api, _ := answering(t, 401, "")
	if _, err := api.Spaces(t.Context()); kind(t, err) != mcpserver.KindSignIn {
		t.Error(err)
	}
}

// Only without a token is it certain that no request was sent.
func TestFailure_NotSent(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	for _, tt := range []struct {
		token error
		want  bool
	}{{&tokensrc.RefreshError{Err: io.EOF}, true}, {nil, false}} {
		_, err := New(sneatapi.New(srv.URL, token{tt.token}, nil)).Lists(t.Context(), "f1")
		if e, ok := errors.AsType[*mcpserver.APIError](err); !ok || e.Kind != mcpserver.KindUnavailable || e.NotSent != tt.want {
			t.Errorf("%v: %#v", tt.token, err)
		}
	}
}

func TestTooLarge(t *testing.T) {
	api, sent := answering(t, 200, `{}`)
	notes := strings.Repeat("x", sneatapi.MaxRequestBytes)
	_, err := api.PatchAsset(t.Context(), requestID, mcpserver.AssetPatch{AssetFields: mcpserver.AssetFields{Notes: &notes}})
	if err == nil || kind(t, err) != mcpserver.KindTooLarge || len(*sent) != 0 {
		t.Error(err, len(*sent))
	}
}

func TestSpacesAndLists(t *testing.T) {
	api, _ := answering(t, 200, `{"spaces":[{"id":"f1","type":"family","title":"Us","timeZone":"Europe/Dublin"}]}`)
	spaces, err := api.Spaces(t.Context())
	if want := []mcpserver.Space{{ID: "f1", Type: "family", Title: "Us", TimeZone: "Europe/Dublin"}}; err != nil || !reflect.DeepEqual(spaces, want) {
		t.Error(spaces, err)
	}
	api, _ = answering(t, 200, `{"lists":[{"id":"buy!groceries","type":"buy","title":"Groceries","emoji":"🛒","itemsCount":2}]}`)
	lists, err := api.Lists(t.Context(), "f1")
	if want := []mcpserver.List{{ID: "buy!groceries", Type: "buy", Title: "Groceries", Emoji: "🛒", ItemsCount: 2}}; err != nil || !reflect.DeepEqual(lists, want) {
		t.Error(lists, err)
	}
	api, _ = answering(t, 200, `{"id":"buy!groceries","type":"buy","title":"Groceries","items":[{"id":"a","title":"milk","isDone":true,"quantity":1,"unit":"L"}],"total":1,"nextCursor":"n"}`)
	page, err := api.List(t.Context(), "f1", "buy!groceries", "")
	if want := (mcpserver.ListPage{ID: "buy!groceries", Type: "buy", Title: "Groceries", Total: 1, NextCursor: "n",
		Items: []mcpserver.ListItem{{ID: "a", Title: "milk", Done: true, Quantity: 1, Unit: "L"}}}); err != nil || !reflect.DeepEqual(page, want) {
		t.Error(page, err)
	}
}

func TestChangeListItems(t *testing.T) {
	api, sent := answering(t, 201, `{"items":[{"id":"a","title":"milk","quantity":1,"unit":"L","status":"done"},{"id":"b","title":"eggs"}],"alreadyOpen":["b"]}`)
	added, err := api.AddListItems(t.Context(), requestID, mcpserver.NewListItems{SpaceID: "f1", ListID: "buy!groceries", Items: []mcpserver.NewListItem{{Title: "milk", Quantity: 1, Unit: "L"}, {Title: "eggs"}}})
	if want := (mcpserver.AddedListItems{AlreadyOpen: []string{"b"}, Items: []mcpserver.ListItem{{ID: "a", Title: "milk", Quantity: 1, Unit: "L", Done: true}, {ID: "b", Title: "eggs"}}}); err != nil || !reflect.DeepEqual(added, want) {
		t.Error(added, err)
	}
	if want := `{"spaceID":"f1","listID":"buy!groceries","items":[{"id":"","title":"milk","quantity":1,"unit":"L"},{"id":"","title":"eggs"}],"requestID":"` + requestID + `"}`; string(*sent) != want {
		t.Errorf("sent %s", *sent)
	}

	api, sent = answering(t, 200, `{"items":[{"id":"a","title":"milk","isDone":true}],"alreadyApplied":{"appliedAt":"2027-01-10T09:30:00Z","resultIDs":["a"]}}`)
	marked, err := api.SetListItemsDone(t.Context(), requestID, mcpserver.ListItemsDone{SpaceID: "f1", ListID: "buy!groceries", ItemIDs: []string{"a"}, Done: true})
	if err != nil || len(marked.Items) != 1 || marked.At != "2027-01-10T09:30:00Z" {
		t.Error(marked, err)
	}
	if want := `{"spaceID":"f1","listID":"buy!groceries","itemIDs":["a"],"isDone":true,"requestID":"` + requestID + `"}`; string(*sent) != want {
		t.Errorf("sent %s", *sent)
	}
	api, _ = answering(t, 204, "")
	if marked, err = api.SetListItemsDone(t.Context(), requestID, mcpserver.ListItemsDone{}); err != nil || marked.Items != nil {
		t.Error(marked, err)
	}
}

func TestEvents(t *testing.T) {
	api, _ := answering(t, 200, `{"timeZone":"Europe/Dublin","events":[{"eventID":"h1","slotID":"s1","title":"T","start":"a","end":"b","allDay":true,"repeats":true,"status":"cancelled"}],
		"unreadable":[{"eventID":"h2","title":"U","reason":"R"}],"nextCursor":"n"}`)
	page, err := api.Events(t.Context(), mcpserver.EventsQuery{SpaceID: "f1"})
	want := mcpserver.EventsPage{
		TimeZone: "Europe/Dublin", NextCursor: "n",
		Events:     []mcpserver.Event{{ID: "h1", SlotID: "s1", Title: "T", Start: "a", End: "b", AllDay: true, Repeats: true, Status: "cancelled"}},
		Unreadable: []mcpserver.UnreadableEvent{{ID: "h2", Title: "U", Reason: "R"}},
	}
	if err != nil || !reflect.DeepEqual(page, want) {
		t.Error(page, err)
	}
}

// The calendar must accept the request, and must store the time on the clock
// together with its zone. Without the zone, 15:00 in Dublin could be shown as
// 15:00 anywhere.
func TestCreateEvent_Request(t *testing.T) {
	dublin, err := time.LoadLocation("Europe/Dublin")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2027, 7, 13, 15, 0, 0, 0, dublin)
	for _, tt := range []struct {
		name   string
		end    time.Time
		weekly []string
		want   string
		saved  string // the end that is reported
	}{
		{"single", start.Add(time.Hour), nil,
			`"type":"single","status":"active","title":"Dentist","slots":{"s1":{"start":{"date":"2027-07-13","time":"15:00"},"end":{"time":"16:00"},"timeZone":"Europe/Dublin","repeats":"once"}}`, "2027-07-13T16:00"},
		{"over midnight", start.Add(10 * time.Hour), nil,
			`"type":"single","status":"active","title":"Dentist","slots":{"s1":{"start":{"date":"2027-07-13","time":"15:00"},"end":{"date":"2027-07-14","time":"01:00"},"timeZone":"Europe/Dublin","repeats":"once"}}`, "2027-07-14T01:00"},
		{"weekly", start.Add(10 * time.Hour), []string{"tu", "th"},
			`"type":"recurring","status":"active","title":"Dentist","slots":{"s1":{"start":{"date":"2027-07-13","time":"15:00"},"end":{"time":"01:00"},"timeZone":"Europe/Dublin","repeats":"weekly","weekdays":["tu","th"]}}`, "2027-07-14T01:00"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// The answer holds the event as it was stored.
			api, sent := answering(t, 201, `{"id":"h1","dbo":{`+tt.want+`}}`)
			created, err := api.CreateEvent(t.Context(), requestID, mcpserver.NewEvent{SpaceID: "f1", Title: "Dentist", Start: start, End: tt.end, TimeZone: "Europe/Dublin", WeeklyOn: tt.weekly})
			if want := (mcpserver.CreatedEvent{ID: "h1", Title: "Dentist", Start: "2027-07-13T15:00", End: tt.saved, TimeZone: "Europe/Dublin", WeeklyOn: tt.weekly}); err != nil || !reflect.DeepEqual(created, want) {
				t.Fatalf("got %+v, %v, want %+v", created, err, want)
			}
			if want := `{"spaceID":"f1","happening":{` + tt.want + `},"requestID":"` + requestID + `"}`; string(*sent) != want {
				t.Errorf("sent %s\nwant %s", *sent, want)
			}
			var request dto4calendarius.CreateHappeningRequest
			if err = json.Unmarshal(*sent, &request); err != nil {
				t.Fatal(err)
			}
			if err = request.Validate(); err != nil {
				t.Errorf("the calendar refuses it: %v", err)
			}
		})
	}
}

const applied = `"alreadyApplied":{"appliedAt":"2027-01-10T09:30:00Z","resultIDs":["x1"]}`

func TestCreateEvent_Repeated(t *testing.T) {
	at := mcpserver.AlreadyApplied{At: "2027-01-10T09:30:00Z"}
	for answer, want := range map[string]mcpserver.CreatedEvent{
		`{"id":"x1",` + applied + `}`: {ID: "x1", AlreadyApplied: at},
		`{` + applied + `}`:           {ID: "x1", AlreadyApplied: at, RemovedSince: mcpserver.RemovedSince{Removed: true}},
	} {
		api, _ := answering(t, 201, answer)
		if got, err := api.CreateEvent(t.Context(), requestID, mcpserver.NewEvent{}); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, %v", answer, got, err)
		}
	}
	for _, answer := range []string{`{}`, `{"alreadyApplied":{}}`} {
		api, _ := answering(t, 201, answer)
		if _, err := api.CreateEvent(t.Context(), requestID, mcpserver.NewEvent{}); err == nil || kind(t, err) != mcpserver.KindBadAnswer {
			t.Errorf("%s: %v", answer, err)
		}
	}
}

func TestAssets(t *testing.T) {
	const record = `{"name":"Car","description":"d","category":"vehicles","type":"car","status":"active","condition":"good","location":"l","notes":"n",
		"dateOfPurchase":"2020-01-01","dateInsuredTill":"2027-05-01","dateCertifiedTill":"2027-06-01"}`
	car := mcpserver.Asset{
		ID: "car", Name: "Car", Description: "d", Category: "vehicles", Type: "car", Status: "active", Condition: "good", Location: "l", Notes: "n",
		DateOfPurchase: "2020-01-01", DateInsuredTill: "2027-05-01", DateCertifiedTill: "2027-06-01", Revision: "r1",
	}
	policy := mcpserver.Asset{ID: "p", Name: "Policy", Category: "document", ExpiresOn: "2027-05-01", CoversAssetID: "car"}

	api, _ := answering(t, 200, `{"assets":[{"id":"car","asset":`+record+`,"revision":"r1"},{"id":"broken"},
		{"id":"p","asset":{"name":"Policy","category":"document","extraType":"document","extra":{"expiresOn":"2027-05-01","insuredAssetID":"car"}}}],"nextCursor":"n"}`)
	page, err := api.Assets(t.Context(), "f1", "")
	if want := (mcpserver.AssetsPage{Assets: []mcpserver.Asset{car, policy}, NextCursor: "n"}); err != nil || !reflect.DeepEqual(page, want) {
		t.Error(page, err)
	}

	api, _ = answering(t, 200, `{"id":"car","asset":`+record+`,"revision":"r1"}`)
	if got, err := api.Asset(t.Context(), "f1", "car"); err != nil || got != car {
		t.Error(got, err)
	}
	if got, err := api.CreateAsset(t.Context(), requestID, "f1", mcpserver.AssetFields{}); err != nil || got.Asset == nil || *got.Asset != car {
		t.Error(got, err)
	}

	api, _ = answering(t, 200, `{"id":"car",`+applied+`}`)
	got, err := api.PatchAsset(t.Context(), requestID, mcpserver.AssetPatch{})
	if err != nil || got.Asset != nil || !got.Removed || got.At == "" {
		t.Error(got, err)
	}

	api, _ = answering(t, 200, `{}`)
	if _, err = api.Asset(t.Context(), "f1", "car"); err == nil || kind(t, err) != mcpserver.KindBadAnswer {
		t.Error(err)
	}
	if _, err = api.PatchAsset(t.Context(), requestID, mcpserver.AssetPatch{}); err == nil || kind(t, err) != mcpserver.KindBadAnswer {
		t.Error(err)
	}
}

func TestGitHubSavingStatus(t *testing.T) {
	api, _ := answering(t, 200, `{"state":"problem","canManage":false,"repository":{"fullName":"alice/family","url":"https://github.com/alice/family"},"lastSavedAt":"2027-01-10T09:30:00Z","lastCommitURL":"https://github.com/alice/family/commit/abc","waiting":true,"reason":"github_busy"}`)
	got, err := api.GitHubSavingStatus(t.Context(), "f1")
	want := mcpserver.GitHubSavingStatus{
		State:         "problem",
		CanManage:     false,
		Repository:    &mcpserver.GitHubSavingRepository{FullName: "alice/family", URL: "https://github.com/alice/family"},
		LastSavedAt:   "2027-01-10T09:30:00Z",
		LastCommitURL: "https://github.com/alice/family/commit/abc",
		Waiting:       true,
		Reason:        "github_busy",
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}

	api, _ = answering(t, 200, `{"state":"off","canManage":true,"waiting":false}`)
	got, err = api.GitHubSavingStatus(t.Context(), "f1")
	if err != nil || got.State != "off" || !got.CanManage || got.Repository != nil {
		t.Fatalf("got %+v, %v", got, err)
	}

	// Both plain-text router 404 and JSON 404 (such as hosted localTransport) mean not offered.
	for name, answer := range map[string]string{"plain 404": "404 page not found", "json 404": `{"error":"operation refused"}`} {
		api, _ = answering(t, 404, answer)
		if _, err := api.GitHubSavingStatus(t.Context(), "f1"); kind(t, err) != mcpserver.KindNotOffered {
			t.Errorf("%s: got %v, want not_offered", name, err)
		}
	}

	api, _ = answering(t, 403, `{"error":"forbidden"}`)
	if _, err := api.GitHubSavingStatus(t.Context(), "f1"); kind(t, err) != mcpserver.KindNoAccess {
		t.Errorf("403: got %v, want no_access", err)
	}

	api, _ = answering(t, 200, `{}`)
	if _, err := api.GitHubSavingStatus(t.Context(), "f1"); kind(t, err) != mcpserver.KindBadAnswer {
		t.Errorf("empty state: got %v, want bad_answer", err)
	}
}
