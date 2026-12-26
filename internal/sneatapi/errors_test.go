package sneatapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sneat-co/calendarius/backend/dto4calendarius"
	"golang.org/x/oauth2"
)

func clientFor(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(srv.URL, fakeTS{}, srv.Client())
}

func TestDo_StatusError(t *testing.T) {
	c := clientFor(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, " changed\n")
	})
	_, err := c.Asset(t.Context(), "f1", "car")
	e, ok := errors.AsType[*StatusError](err)
	if !ok || e.StatusCode != http.StatusConflict || e.Body != "changed" || e.Method != http.MethodGet {
		t.Fatalf("err = %#v", err)
	}
	// The text that users of the CLI know has not changed.
	if want := "sneat api GET assetus/asset?assetID=car&spaceID=f1: http 409: changed"; err.Error() != want {
		t.Errorf("text is %q, want %q", err, want)
	}
}

func TestDo_TokenErrorKeepsItsText(t *testing.T) {
	reason := errors.New("no session")
	c := New("https://api.example.com", errTokenSource{err: reason}, http.DefaultClient)
	_, err := c.MySpaces(t.Context())
	if _, ok := errors.AsType[*TokenError](err); !ok || !errors.Is(err, reason) || err.Error() != reason.Error() {
		t.Fatalf("err = %#v", err)
	}
}

func TestDo_AnswerTooLarge(t *testing.T) {
	c := clientFor(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"spaces":"`+strings.Repeat("x", maxAnswerBytes)+`"}`)
	})
	_, err := c.MySpaces(t.Context())
	if _, ok := errors.AsType[*AnswerError](err); !ok || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("err = %v", err)
	}
}

func TestDo_AnswerIsNotJSON(t *testing.T) {
	c := clientFor(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html>") })
	_, err := c.MySpaces(t.Context())
	e, ok := errors.AsType[*AnswerError](err)
	if !ok || !errors.Is(err, e.Err) || err.Error() != e.Err.Error() {
		t.Fatalf("err = %#v", err)
	}
}

// An answer that is cut off must not pass for a success. An empty event ID
// would.
func TestDo_AnswerCutOff(t *testing.T) {
	c := clientFor(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
	})
	_, err := c.CreateHappening(t.Context(), dto4calendarius.CreateHappeningRequest{})
	if !errors.Is(err, io.ErrUnexpectedEOF) || !strings.Contains(err.Error(), "cut off") {
		t.Fatalf("err = %v", err)
	}
}

type stuckTokenSource struct{ release chan struct{} }

func (s stuckTokenSource) Token() (*oauth2.Token, error) {
	<-s.release
	return &oauth2.Token{}, nil
}

// Refreshing the sign-in can hang. A call must not hang longer than it may.
func TestDo_TokenTakesTooLong(t *testing.T) {
	stuck := stuckTokenSource{make(chan struct{})}
	defer close(stuck.release)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := New("https://api.example.com", stuck, http.DefaultClient).MySpaces(ctx)
	if _, ok := errors.AsType[*TokenError](err); !ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

type contextToken struct{ stuckTokenSource }

func (contextToken) TokenContext(ctx context.Context) (*oauth2.Token, error) {
	return nil, errors.New("asked with the context")
}

func TestDo_TokenGetsTheContext(t *testing.T) {
	_, err := New("https://api.example.com", contextToken{}, http.DefaultClient).MySpaces(t.Context())
	if err == nil || err.Error() != "asked with the context" {
		t.Fatal(err)
	}
}

func TestStatusError_NoSuchCall(t *testing.T) {
	for _, tt := range []struct {
		err  StatusError
		want bool
	}{
		{StatusError{StatusCode: 404, Body: "404 page not found"}, true},
		{StatusError{StatusCode: 404}, true},
		{StatusError{StatusCode: 404, Body: "{}"}, true},
		{StatusError{StatusCode: 405, Body: "Method Not Allowed"}, true},
		{StatusError{StatusCode: 404, Body: `{"error":{"message":"asset not found"}}`}, false},
		{StatusError{StatusCode: 400, Body: "404 page not found"}, false},
	} {
		if got := tt.err.NoSuchCall(); got != tt.want {
			t.Errorf("%+v: %v", tt.err, got)
		}
	}
}

func TestChange_Size(t *testing.T) {
	sent := 0
	c := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent = len(body)
		_, _ = io.WriteString(w, `{}`)
	})
	notes := ""
	req := PatchAssetRequest{AssetFields: AssetFields{Notes: &notes}}
	empty, _ := json.Marshal(req)
	notes = strings.Repeat("x", MaxRequestBytes-len(empty))
	if _, err := c.PatchAsset(t.Context(), req); err != nil || sent != MaxRequestBytes {
		t.Errorf("the largest request: %d bytes, %v", sent, err)
	}
	// "<" takes six bytes in the body. What counts is the body.
	notes = notes[1:] + "<"
	sent = 0
	_, err := c.PatchAsset(t.Context(), req)
	if e, ok := errors.AsType[*TooLargeError](err); !ok || e.Bytes <= MaxRequestBytes || !strings.Contains(e.Error(), "7168") || sent != 0 {
		t.Errorf("a larger one: %d bytes sent, %v", sent, err)
	}
	if err = c.change(t.Context(), "x", unmarshalableBody{Ch: make(chan int)}, nil); err == nil {
		t.Error("no error for a body without a JSON form")
	}
}
