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

func TestChange_StopsAfterTenMinutes(t *testing.T) {
	api := newFakeAPI()
	api.fail = fails(KindUnavailable)
	clock := &fakeClock{now: time.Unix(1000, 0)}
	session, counts := connect(t, Options{API: api, Clock: clock})
	text, isError := addMilk(t, session)
	if !isError || !strings.Contains(text, "10 minutes") || !strings.Contains(text, "not known whether the change was made") {
		t.Error(text)
	}
	if took := clock.now.Sub(time.Unix(1000, 0)); took >= 10*time.Minute || took < 9*time.Minute {
		t.Errorf("stopped after %v", took)
	}
	if last := clock.pauses[len(clock.pauses)-1]; last != time.Minute {
		t.Errorf("the longest pause is %v", last)
	}
	if (*counts)[0].failed != KindUnknownResult {
		t.Errorf("counted %v", *counts)
	}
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
	if strings.Contains(text, "Nothing was changed") || !strings.Contains(text, "An earlier try of this call got no answer") {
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
	s := &server{api: api, gate: func() string { return "" }}
	s.clock = &fakeClock{sleeping: func() error { return context.Canceled }}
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
