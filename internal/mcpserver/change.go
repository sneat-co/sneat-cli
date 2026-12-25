package mcpserver

import (
	"context"
	"crypto/sha256"
	jsonv2 "encoding/json/v2"
	"errors"
	"time"
	"uuid"
)

const (
	// readWithin is how long a read waits for its answer.
	readWithin = 30 * time.Second

	// repeatFor is how long one call repeats a change that gets no answer.
	// Assistants give up on a tool after about a minute, some of them without
	// telling the model why, so the tool has to answer before that.
	repeatFor = 45 * time.Second
	// tryFor is how long one try waits for its answer.
	tryFor       = 20 * time.Second
	firstPause   = time.Second
	longestPause = 8 * time.Second

	// rememberFor is how long the same call continues a change whose outcome
	// the assistant does not know.
	rememberFor = 10 * time.Minute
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
func read[T any](ctx context.Context, s *server, on advice, call func(context.Context) (T, error)) (T, error) {
	tryCtx, cancel := context.WithTimeout(ctx, readWithin)
	defer cancel()
	result, err := call(tryCtx)
	if err == nil {
		return result, nil
	}
	kind := kindOf(err)
	if kind != KindUnavailable {
		return result, &failure{kind, s.refusal(kind, on)}
	}
	if ctx.Err() != nil {
		return result, &failure{KindStopped, "The call was stopped before Sneat answered. Nothing was changed. It is safe to call again."}
	}
	return result, &failure{kind, "Sneat did not answer. Nothing was changed. It is safe to call again in a moment."}
}

// changeKey stands for a tool and its exact input. It is a hash, so that the
// server does not hold on to what people write.
type changeKey [sha256.Size]byte

// openChange is a change that is being made, or whose outcome the assistant
// does not know. Calls with the same tool and input share its request ID, so
// that Sneat makes the change once.
type openChange struct {
	requestID string
	// calls is the number of calls that are being answered.
	calls int
	// open is the number of calls that ended without telling the outcome. The
	// assistant may make each of them again.
	open int
	// sent is set once a request may have reached Sneat.
	sent bool
	// unanswered is set once such a request got no answer. From then on Sneat
	// may have made the change.
	unanswered bool
	// until is when the outcome does not matter any more.
	until time.Time
}

// beginChange returns the open change for this input, or a new one.
func (s *server) beginChange(tool string, input any) (changeKey, *openChange) {
	data, err := jsonv2.Marshal(input)
	if err != nil {
		panic(err) // the input was read from JSON, so it has a JSON form
	}
	key := changeKey(sha256.Sum256(append([]byte(tool+"\n"), data...)))
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	for k, c := range s.changes {
		if c.calls == 0 && !now.Before(c.until) {
			delete(s.changes, k)
		}
	}
	c := s.changes[key]
	if c == nil {
		c = &openChange{requestID: uuid.NewV4().String()}
		s.changes[key] = c
	} else if c.open > 0 {
		c.open-- // this is the call that was to be made again
	}
	c.calls++
	return key, c
}

// endChange forgets the change, unless the assistant still needs its ID.
func (s *server) endChange(key changeKey, c *openChange, told bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.calls--
	if !told {
		c.open++
		c.until = s.clock.Now().Add(rememberFor)
	}
	if c.calls == 0 && c.open == 0 {
		delete(s.changes, key)
	}
}

// noteTry records what the outcome of a try says about the change.
func (s *server) noteTry(c *openChange, err error) {
	if e, ok := errors.AsType[*APIError](err); ok && e.NotSent {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c.sent = true
	if err != nil && kindOf(err) == KindUnavailable {
		c.unanswered = true
	}
}

// neverSent reports whether it is certain that no call for this change reached
// Sneat. Another call that is being answered now could do so.
func (s *server) neverSent(c *openChange) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !c.sent && c.calls == 1
}

func (s *server) mayBeMade(c *openChange) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return c.unanswered
}

// change makes a change once, however often it has to ask. It repeats only
// while there is no answer, and always with the same request ID, by which Sneat
// recognises a change that it has already made. If the outcome stays unknown,
// the next call with the same input goes on with that ID.
func change[In, Out any](
	ctx context.Context, s *server, tool string, input In, on advice,
	call func(ctx context.Context, requestID string) (Out, error),
) (Out, error) {
	key, c := s.beginChange(tool, input)
	result, err := repeat(ctx, s, func(ctx context.Context) (Out, error) {
		result, err := call(ctx, c.requestID)
		s.noteTry(c, err)
		return result, err
	})
	if err == nil {
		// If the call was stopped, nobody hears of the success.
		s.endChange(key, c, ctx.Err() == nil)
		return result, nil
	}
	var none Out
	if f, ok := err.(*failure); ok {
		if s.neverSent(c) {
			s.endChange(key, c, true)
			return none, &failure{KindUnavailable, "The sign-in could not be renewed in time, so nothing was sent to Sneat. Nothing was changed. It is safe to call again in a moment."}
		}
		s.endChange(key, c, false)
		return none, f
	}
	kind := kindOf(err)
	text := s.refusal(kind, on)
	told := true
	switch kind {
	case KindTooLarge, KindInvalid, KindNotFound, KindConflict:
		// The first is never sent. For the others Sneat looks for the request
		// ID first, so the change was not made by an earlier try either.
		text += " Nothing was changed."
	case KindBadAnswer, KindInternal:
		told = false
		text += " It is not known whether the change was made, so read the data before anything else."
	default:
		if told = !s.mayBeMade(c); told {
			text += " Nothing was changed."
		} else {
			text += " An earlier try got no answer, so it is not known whether the change was made."
		}
	}
	s.endChange(key, c, told)
	return none, &failure{kind, text}
}

// repeat calls until there is an answer. It returns a *failure if there is none
// in time, and otherwise what call returned.
func repeat[Out any](ctx context.Context, s *server, call func(context.Context) (Out, error)) (Out, error) {
	started := s.clock.Now()
	for pause := firstPause; ; pause = min(2*pause, longestPause) {
		left := repeatFor - s.clock.Now().Sub(started)
		tryCtx, cancel := context.WithTimeout(ctx, min(tryFor, left))
		result, err := call(tryCtx)
		cancel()
		if err == nil || kindOf(err) != KindUnavailable {
			return result, err
		}
		if ctx.Err() != nil {
			return result, unknownResult("The call was stopped before Sneat answered.")
		}
		if s.clock.Now().Add(pause).Sub(started) >= repeatFor {
			return result, unknownResult("Sneat did not answer.")
		}
		if s.clock.Sleep(ctx, pause) != nil {
			return result, unknownResult("The call was stopped before Sneat answered.")
		}
		if s.gate() != "" {
			return result, unknownResult("The person turned the connection off before Sneat answered.")
		}
	}
}

func unknownResult(what string) error {
	return &failure{KindUnknownResult, what + " It is not known whether the change was made. " +
		"To find out, call this tool again with exactly the same input within 10 minutes. That is safe: the change is not made twice. " +
		"Later, or with any other input, it could be made twice, so read the data first."}
}
