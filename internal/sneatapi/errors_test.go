package sneatapi

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sneat-co/calendarius/backend/dto4calendarius"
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
