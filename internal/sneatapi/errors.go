package sneatapi

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"net/http"

	"github.com/sneat-co/sneat-go-core/apicore/verify"
)

// MaxRequestBytes is the largest JSON body that the API accepts.
const MaxRequestBytes = int(verify.DefaultMaxJSONRequestSize)

// maxAnswerBytes bounds how much of one answer is read. The largest expected
// answer is a page of 100 assets, which stays far below it.
const maxAnswerBytes = 8 << 20

// StatusError is returned when the API answers with a status other than 2xx.
type StatusError struct {
	Method     string
	Path       string
	StatusCode int
	// Body is the answer as received. It can hold content of the user's
	// records, so it must not reach a log or an assistant.
	Body string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("sneat api %s %s: http %d: %s", e.Method, e.Path, e.StatusCode, e.Body)
}

// NoSuchCall reports whether the API does not know this call, so that it is
// older than this client. A handler of the API answers with a JSON error, and
// the router does not.
func (e *StatusError) NoSuchCall() bool {
	if e.StatusCode == http.StatusMethodNotAllowed {
		return true
	}
	var body struct {
		Error jsontext.Value `json:"error"`
	}
	return e.StatusCode == http.StatusNotFound &&
		(jsonv2.Unmarshal([]byte(e.Body), &body) != nil || body.Error == nil)
}

// TooLargeError is returned for a change with a body over MaxRequestBytes. The
// request was not sent.
type TooLargeError struct{ Bytes int }

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("the request has %d bytes, and the API accepts %d", e.Bytes, MaxRequestBytes)
}

// TokenError is returned when there is no usable sign-in, or none in time. The
// request was not sent.
type TokenError struct{ Err error }

func (e *TokenError) Error() string { return e.Err.Error() }

// Unwrap returns the reason.
func (e *TokenError) Unwrap() error { return e.Err }

// AnswerError is returned when the API reported success but its complete
// answer could not be understood. Sending the request again would not help.
type AnswerError struct{ Err error }

func (e *AnswerError) Error() string { return e.Err.Error() }

// Unwrap returns the reason.
func (e *AnswerError) Unwrap() error { return e.Err }
