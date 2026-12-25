package mcpserver

import (
	"context"
	"time"
	"uuid"
)

const (
	// repeatFor is how long a change is repeated while there is no answer.
	repeatFor = 10 * time.Minute
	// answerWithin is how long one try waits for its answer.
	answerWithin = 30 * time.Second
	firstPause   = time.Second
	longestPause = time.Minute
)

// Clock lets tests run through the repeating of a change without waiting.
type Clock interface {
	Now() time.Time
	// Sleep returns early with the error of ctx if ctx ends.
	Sleep(ctx context.Context, d time.Duration) error
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

func (realClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// read makes one call that changes nothing. The assistant can repeat it.
func read[T any](ctx context.Context, s *server, conflict string, call func(context.Context) (T, error)) (T, error) {
	tryCtx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	result, err := call(tryCtx)
	if err == nil {
		return result, nil
	}
	kind := kindOf(err)
	if kind != KindUnavailable {
		return result, &failure{kind, s.refusal(kind, conflict)}
	}
	if ctx.Err() != nil {
		return result, &failure{KindStopped, "The call was stopped before Sneat answered. Nothing was changed. It is safe to call again."}
	}
	return result, &failure{kind, "Sneat did not answer. Nothing was changed. It is safe to call again in a moment."}
}

// change makes a change once, however often it has to ask. All tries carry the
// same request ID, so Sneat recognises a change that it has already made. It
// repeats only while there is no answer.
func change[T any](ctx context.Context, s *server, conflict string, call func(ctx context.Context, requestID string) (T, error)) (T, error) {
	var none T
	requestID := uuid.NewV4().String()
	started := s.clock.Now()
	for pause, unanswered := firstPause, false; ; pause = min(2*pause, longestPause) {
		left := repeatFor - s.clock.Now().Sub(started)
		tryCtx, cancel := context.WithTimeout(ctx, min(answerWithin, left))
		result, err := call(tryCtx, requestID)
		cancel()
		if err == nil {
			return result, nil
		}
		if kind := kindOf(err); kind != KindUnavailable {
			return none, s.refusedChange(kind, conflict, unanswered)
		}
		unanswered = true
		if ctx.Err() != nil {
			return none, unknownResult("The call was stopped before Sneat answered.")
		}
		if s.clock.Now().Add(pause).Sub(started) >= repeatFor {
			return none, unknownResult("Sneat did not answer for 10 minutes.")
		}
		if s.clock.Sleep(ctx, pause) != nil {
			return none, unknownResult("The call was stopped before Sneat answered.")
		}
		if s.gate() != "" {
			return none, unknownResult("The person turned the connection off before Sneat answered.")
		}
	}
}

func unknownResult(what string) error {
	return &failure{KindUnknownResult, what + " It is not known whether the change was made. Do not repeat the call: that could make the change twice. Read the data first, look for the change, and tell the person."}
}

func (s *server) refusedChange(kind Kind, conflict string, unanswered bool) error {
	text := s.refusal(kind, conflict)
	switch {
	case kind == KindBadAnswer, kind == KindInternal:
		text += " It is not known whether the change was made, so read the data before anything else."
	case unanswered:
		text += " An earlier try of this call got no answer, so read the data to see whether the change was made."
	default:
		text += " Nothing was changed."
	}
	return &failure{kind, text}
}
