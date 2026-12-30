package mcpserver

import (
	"errors"
	"fmt"
)

// Kind says why a call failed. It is what the usage counts tell apart, so it
// never holds content.
type Kind string

// The kinds that an API reports.
const (
	// KindInvalid means that Sneat refused the values.
	KindInvalid Kind = "invalid"
	// KindSignIn means that nobody is signed in, or the sign-in has ended.
	KindSignIn Kind = "sign_in"
	// KindAccountChanged means that a local connection no longer matches the sign-in.
	KindAccountChanged Kind = "account_changed"
	// KindNoAccess means that the Space does not exist or is not the user's.
	KindNoAccess Kind = "no_access"
	// KindNotFound means that the Space is the user's and the record is not there.
	KindNotFound Kind = "not_found"
	// KindConflict means that the record or the page has changed.
	KindConflict Kind = "conflict"
	// KindTooLarge means that a change has more text than Sneat takes. It was
	// not sent.
	KindTooLarge Kind = "too_large"
	// KindNotOffered means that Sneat does not know this call yet.
	KindNotOffered Kind = "not_offered"
	// KindRefused is any other refusal.
	KindRefused Kind = "refused"
	// KindUnavailable means that there was no answer, or a failure in Sneat.
	// A change may or may not have been made.
	KindUnavailable Kind = "unavailable"
	// KindBadAnswer means that Sneat reported success but the answer makes no
	// sense, so that asking again would not help.
	KindBadAnswer Kind = "bad_answer"
)

// The kinds that the server adds.
const (
	// KindOff means that the person has not turned the connection on.
	KindOff Kind = "off"
	// KindUnknownResult means that a change got no answer until the server or
	// the assistant gave up. The same call goes on with it.
	KindUnknownResult Kind = "unknown_result"
	// KindStopped means that the assistant stopped waiting for a read.
	KindStopped Kind = "stopped"
	// KindInternal is a fault in the server itself.
	KindInternal Kind = "internal"
)

// APIError is how an API reports a failure.
type APIError struct {
	Kind Kind
	// NotSent is set if it is certain that no request reached Sneat.
	NotSent bool
	// Err is the reason. It can hold content of the user's records, so the
	// server never shows it.
	Err error
}

func (e *APIError) Error() string { return fmt.Sprintf("%s: %v", e.Kind, e.Err) }

// Unwrap returns the reason.
func (e *APIError) Unwrap() error { return e.Err }

// kindOf returns the kind of an API's failure.
func kindOf(err error) Kind {
	if e, ok := errors.AsType[*APIError](err); ok {
		return e.Kind
	}
	return KindInternal
}

// failure is a failed tool call. Its text is for the assistant: what happened,
// whether repeating the call helps and what to do next.
type failure struct {
	kind Kind
	text string
}

func (f *failure) Error() string { return f.text }

func invalid(format string, args ...any) error {
	return &failure{KindInvalid, fmt.Sprintf(format, args...) + " Nothing was changed. Correct it and call again."}
}

// advice is what to do about the failures that mean something else for each
// tool.
type advice struct{ conflict, tooLarge string }

var (
	onPage   = advice{conflict: pageChanged}
	onRecord = advice{conflict: recordChanged}
	onItems  = advice{recordChanged, "Send fewer items in one call, or shorten their titles."}
	onEvent  = advice{recordChanged, "Shorten the text."}
	onAsset  = advice{assetChanged, "Shorten the text, for example the notes."}
)

const (
	pageChanged = "The data changed between two pages. Do not use this cursor again. Call again without a cursor to start from the first page."

	assetChanged = "Somebody changed this asset after you read it. Do not repeat the call as it is. Read the asset again with asset_get, look at what changed, and only then save with the new revision. If the change touches the same fields, ask the person first."

	recordChanged = "The record changed in the meantime. Do not repeat the call as it is. Read the data again first."
)

// refusal is the text for a call that Sneat answered with a refusal.
func (s *server) refusal(kind Kind, on advice) string {
	switch kind {
	case KindInvalid:
		return "Sneat did not accept the values. Do not repeat the call unchanged. Check them against the tool's description, or ask the person."
	case KindSignIn:
		return "There is no usable sign-in to Sneat on this computer: nobody is signed in, or the sign-in has ended. Do not repeat the call until the person has signed in. " + s.signInHelp
	case KindAccountChanged:
		return "The Sneat account changed on this computer. Ask the person to restart the local Sneat connection. Discard its known Spaces and conversation preference, and do not replay a pending change on the new account."
	case KindNoAccess:
		return "There is no such Space, or this person has no access to it. Explain this to the person and ask how they want to proceed. Do not repeat the call or substitute another Space."
	case KindNotFound:
		return "There is no such record in this Space. Do not repeat the call. Read the list, the events or the assets again to get the right ID."
	case KindConflict:
		return on.conflict
	case KindTooLarge:
		return "The call holds more than the 7 KB that Sneat takes at once. " + on.tooLarge
	case KindNotOffered:
		return "Sneat Cloud does not offer this yet, because it is older than this connection. Do not repeat the call. Tell the person that it has to be updated first."
	case KindRefused:
		return "Sneat refused the call. Do not repeat it now. Tell the person."
	case KindBadAnswer:
		return "Sneat's answer could not be read. Repeating the call will not help. Tell the person that this version of the connection may be out of date."
	default:
		return "The connection to Sneat failed in an unexpected way. Do not repeat the call. Tell the person."
	}
}
