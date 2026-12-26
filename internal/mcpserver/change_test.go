package mcpserver

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func addMilk(t *testing.T, session *mcp.ClientSession) (string, bool) {
	t.Helper()
	return call(t, session, "list_items_add", goodCalls["list_items_add"])
}

func TestChange_RepeatsWithTheSameID(t *testing.T) {
	api := newFakeAPI()
	api.fail = func(try int) error {
		if try <= 3 {
			return fails(KindUnavailable)(try)
		}
		return nil
	}
	clock := &fakeClock{}
	session, _ := connect(t, Options{API: api, Clock: clock})
	if text, isError := addMilk(t, session); isError {
		t.Fatal(text)
	}
	if len(api.requestIDs) != 4 || len(slices.Compact(slices.Clone(api.requestIDs))) != 1 {
		t.Errorf("request IDs are %v", api.requestIDs)
	}
	if _, err := uuid.Parse(api.requestIDs[0]); err != nil {
		t.Error(err)
	}
	if want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}; !slices.Equal(clock.pauses, want) {
		t.Errorf("pauses are %v", clock.pauses)
	}
	if addMilk(t, session); api.requestIDs[4] == api.requestIDs[0] {
		t.Error("a second change has the ID of the first")
	}
}

// An assistant waits for about a minute, so the tool must answer before that.
func TestChange_StopsAfter45Seconds(t *testing.T) {
	started := time.Unix(1000, 0)
	for name, tryTakes := range map[string]time.Duration{"refused connections": 0, "tries that time out": tryFor} {
		t.Run(name, func(t *testing.T) {
			clock := &fakeClock{now: started}
			api := newFakeAPI()
			var allowed []time.Duration
			api.trying = func(ctx context.Context) {
				deadline, _ := ctx.Deadline()
				allowed = append(allowed, time.Until(deadline))
				clock.now = clock.now.Add(min(tryTakes, repeatFor-clock.now.Sub(started)))
			}
			api.fail = fails(KindUnavailable)
			session, counts := connect(t, Options{API: api, Clock: clock})
			text, isError := addMilk(t, session)
			if !isError || !strings.Contains(text, "call this tool again with exactly the same input within 10 minutes. That is safe") {
				t.Error(text)
			}
			if took := clock.now.Sub(started); took > 45*time.Second || took < 35*time.Second {
				t.Errorf("stopped after %v", took)
			}
			for _, d := range allowed {
				if d > tryFor {
					t.Errorf("one try may take %v", d)
				}
			}
			if tryTakes > 0 && allowed[len(allowed)-1] > 3*time.Second {
				t.Errorf("the last try may take %v, which is over the limit", allowed[len(allowed)-1])
			}
			if (*counts)[0].failed != KindUnknownResult {
				t.Errorf("counted %v", *counts)
			}
		})
	}
}

// unknownThen makes a change whose outcome stays unknown, and returns its ID.
func unknownThen(t *testing.T) (*fakeAPI, *fakeClock, *mcp.ClientSession, string) {
	t.Helper()
	api, clock := newFakeAPI(), &fakeClock{now: time.Unix(1000, 0)}
	api.fail = fails(KindUnavailable)
	session, _ := connect(t, Options{API: api, Clock: clock})
	if text, isError := addMilk(t, session); !isError || !strings.Contains(text, "not known") {
		t.Fatal(text)
	}
	first := api.requestIDs[0]
	api.fail, api.requestIDs = nil, nil
	return api, clock, session, first
}

func TestUnknownChange_SameCallGoesOn(t *testing.T) {
	api, clock, session, first := unknownThen(t)
	clock.now = clock.now.Add(9 * time.Minute)
	addMilk(t, session)
	addMilk(t, session) // the outcome is known now, so this is a new change
	if len(api.requestIDs) != 2 || api.requestIDs[0] != first || api.requestIDs[1] == first {
		t.Errorf("first %s, then %v", first, api.requestIDs)
	}
}

func TestUnknownChange_OtherInput(t *testing.T) {
	api, _, session, first := unknownThen(t)
	call(t, session, "list_items_add", good("list_items_add", args{"list_id": "do!tasks"}))
	call(t, session, "list_items_add", good("list_items_add", args{"items": []args{{"title": "milk", "quantity": 1}}}))
	addMilk(t, session)
	if ids := api.requestIDs; len(ids) != 3 || ids[0] == first || ids[1] == first || ids[0] == ids[1] || ids[2] != first {
		t.Errorf("first %s, then %v", first, ids)
	}
}

func TestUnknownChange_Expires(t *testing.T) {
	api, clock, session, first := unknownThen(t)
	clock.now = clock.now.Add(10 * time.Minute)
	addMilk(t, session)
	if api.requestIDs[0] == first {
		t.Error("the ID is still used after 10 minutes")
	}
}

// A refusal that proves that nothing was changed ends the change. Another one
// does not, because the first try can have been received.
func TestUnknownChange_Refused(t *testing.T) {
	for kind, forgotten := range map[Kind]bool{
		KindTooLarge: true, KindInvalid: true, KindNotFound: true, KindConflict: true,
		KindNotOffered: false,
		KindNoAccess:   false, KindSignIn: false, KindRefused: false, KindBadAnswer: false, KindInternal: false,
	} {
		api, _, session, first := unknownThen(t)
		api.fail = fails(kind)
		text, _ := addMilk(t, session)
		if got := strings.Contains(text, "Nothing was changed"); got != forgotten {
			t.Errorf("%s: %s", kind, text)
		}
		api.fail = nil
		addMilk(t, session)
		if got := api.requestIDs[1] != first; got != forgotten {
			t.Errorf("%s: forgotten is %v", kind, got)
		}
	}
}

// testServer returns a server without a connection, for calls that a client
// cannot time exactly.
func testServer(api API, clock Clock) *server {
	return &server{
		api: api, clock: clock, gate: func() string { return "" },
		changes: map[changeKey]*openChange{}, spaceTypes: map[string]string{},
	}
}

var milk = listItemsAddInput{SpaceID: "f1", ListID: "buy!groceries", Items: []NewListItem{{Title: "milk"}}}

// The assistant stopped waiting. It does not know whether the change was made,
// not even if it was.
func TestUnknownChange_Cancelled(t *testing.T) {
	for name, fail := range map[string]func(int) error{"no answer": fails(KindUnavailable), "success": nil} {
		t.Run(name, func(t *testing.T) {
			api := newFakeAPI()
			ctx, cancel := context.WithCancel(t.Context())
			api.fail, api.trying = fail, func(context.Context) { cancel() }
			s := testServer(api, &fakeClock{})
			_, err := s.listItemsAdd(ctx, milk)
			if (err == nil) != (fail == nil) {
				t.Fatal(err)
			}
			api.fail, api.trying = nil, nil
			for range 2 {
				if _, err = s.listItemsAdd(t.Context(), milk); err != nil {
					t.Fatal(err)
				}
			}
			if ids := api.requestIDs; len(ids) != 3 || ids[0] != ids[1] || ids[2] == ids[0] {
				t.Errorf("request IDs are %v", ids)
			}
			if len(s.changes) != 0 {
				t.Errorf("%d changes are still remembered", len(s.changes))
			}
		})
	}
}

// Two equal calls at the same time are one change, whatever becomes of each.
func TestSimultaneousCalls(t *testing.T) {
	for _, tt := range []struct {
		name   string
		ends   [2]bool // whether each call gets an answer
		reused bool    // whether the next call goes on with the change
	}{
		{"both succeed", [2]bool{true, true}, false},
		{"one gets no answer", [2]bool{false, true}, true},
		{"the other gets no answer", [2]bool{true, false}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := testServer(nil, &fakeClock{})
			var ids [2]string
			var arrived, ended [2]chan struct{}
			for i := range 2 {
				arrived[i], ended[i] = make(chan struct{}), make(chan struct{})
			}
			release := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
			for i := range 2 {
				go func() {
					defer close(ended[i])
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					_, _ = change(ctx, s, "x", milk, onItems, func(_ context.Context, id string) (int, error) {
						ids[i] = id
						close(arrived[i])
						<-release[i]
						if tt.ends[i] {
							return 0, nil
						}
						cancel()
						return 0, fails(KindUnavailable)(0)
					})
				}()
			}
			<-arrived[0]
			<-arrived[1]
			for i := range 2 {
				close(release[i])
				<-ended[i]
			}
			if ids[0] != ids[1] {
				t.Errorf("two IDs: %v", ids)
			}
			var next string
			_, _ = change(t.Context(), s, "x", milk, onItems, func(_ context.Context, id string) (int, error) { next = id; return 0, nil })
			if (next == ids[0]) != tt.reused {
				t.Errorf("the next call has %s after %v", next, ids)
			}
			if len(s.changes) != 0 {
				t.Errorf("%d changes are still remembered", len(s.changes))
			}
		})
	}
}

// notSent is a failure to renew the sign-in: there was no request.
func notSent(int) error { return &APIError{Kind: KindUnavailable, NotSent: true, Err: errSecret} }

func TestNeverSent(t *testing.T) {
	api := newFakeAPI()
	api.fail = notSent
	session, counts := connect(t, Options{API: api, Clock: &fakeClock{}})
	text, isError := addMilk(t, session)
	if !isError || !strings.Contains(text, "Nothing was changed. It is safe to call again") || strings.Contains(text, "not known") {
		t.Error(text)
	}
	if len(api.requestIDs) < 3 || (*counts)[0].failed != KindUnavailable {
		t.Errorf("%d tries, counted %v", len(api.requestIDs), *counts)
	}
}

// One request that may have reached Sneat is enough: it does not matter whether
// this call sent it or an earlier one, or that the last tries were not sent.
func TestNeverSent_NotCertain(t *testing.T) {
	t.Run("this call", func(t *testing.T) {
		api := newFakeAPI()
		api.fail = func(try int) error {
			if try == 2 {
				return fails(KindUnavailable)(try)
			}
			return notSent(try)
		}
		session, _ := connect(t, Options{API: api, Clock: &fakeClock{}})
		if text, _ := addMilk(t, session); !strings.Contains(text, "not known") {
			t.Error(text)
		}
	})
	t.Run("an earlier call", func(t *testing.T) {
		api, _, session, first := unknownThen(t)
		api.fail = notSent
		if text, _ := addMilk(t, session); !strings.Contains(text, "not known") {
			t.Error(text)
		}
		api.fail, api.requestIDs = nil, nil
		if addMilk(t, session); api.requestIDs[0] != first {
			t.Error("the ID of the earlier call is forgotten")
		}
	})
	t.Run("a simultaneous call", func(t *testing.T) {
		s := testServer(nil, &fakeClock{})
		arrived, release, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
		go func() {
			defer close(ended)
			_, _ = change(context.Background(), s, "x", milk, onItems, func(context.Context, string) (int, error) {
				close(arrived)
				<-release
				return 0, nil
			})
		}()
		<-arrived
		_, err := change(t.Context(), s, "x", milk, onItems, func(context.Context, string) (int, error) { return 0, notSent(0) })
		close(release)
		<-ended
		if err == nil || !strings.Contains(err.Error(), "not known") {
			t.Error(err)
		}
	})
}

func TestBeginChange_NoJSON(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("want a panic")
		}
	}()
	testServer(nil, realClock{}).beginChange("x", make(chan int))
}

// A refusal after a lost answer does not prove that nothing was changed.
func TestChange_RefusedAfterLostAnswer(t *testing.T) {
	api := newFakeAPI()
	api.fail = func(try int) error {
		if try == 1 {
			return fails(KindUnavailable)(try)
		}
		return fails(KindNoAccess)(try)
	}
	session, _ := connect(t, Options{API: api, Clock: &fakeClock{}})
	text, _ := addMilk(t, session)
	if strings.Contains(text, "Nothing was changed") || !strings.Contains(text, "An earlier try got no answer") {
		t.Error(text)
	}
	if len(api.requestIDs) != 2 {
		t.Errorf("%d tries", len(api.requestIDs))
	}
}

func TestChange_TurnedOffMeanwhile(t *testing.T) {
	api := newFakeAPI()
	api.fail = fails(KindUnavailable)
	off := ""
	clock := &fakeClock{sleeping: func() error { off = "off"; return nil }}
	session, _ := connect(t, Options{API: api, Clock: clock, Gate: func() string { return off }})
	if text, _ := addMilk(t, session); !strings.Contains(text, "turned the connection off") || !strings.Contains(text, "not known") {
		t.Error(text)
	}
	if len(api.requestIDs) != 1 {
		t.Errorf("%d tries", len(api.requestIDs))
	}
}

// The assistant can stop waiting, during a pause or during a try.
func TestStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	api := newFakeAPI()
	api.fail = fails(KindUnavailable)
	s := testServer(api, &fakeClock{sleeping: func() error { return context.Canceled }})
	_, inPause := s.listItemsAdd(ctx, listItemsAddInput{})
	cancel()
	_, inTry := s.listItemsAdd(ctx, listItemsAddInput{})
	for _, err := range []error{inPause, inTry} {
		if f, ok := errors.AsType[*failure](err); !ok || f.kind != KindUnknownResult || !strings.Contains(f.text, "stopped") {
			t.Error(err)
		}
	}
	_, err := s.listsList(ctx, spaceInput{})
	if f, ok := errors.AsType[*failure](err); !ok || f.kind != KindStopped || !strings.Contains(f.text, "safe to call again") {
		t.Error(err)
	}
}
