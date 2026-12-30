package mcpapp

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sneat-co/sneat-cli/internal/mcpserver"
)

const (
	toolSavedEventOpen   = "saved_event_setup_open"
	toolSavedEventReview = "saved_event_setup_review"
	toolSavedEventSave   = "saved_event_setup_save"
	toolSavedEventResult = "saved_event_setup_result"
	savedEventMeta       = "sneat_saved_event"
	maxExpectedMinor     = 9_007_199_254_740_991
)

var savedEventRequestID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type savedEventConfirmation struct {
	SavedEventChange
	Proof string `json:"proof"`
}

type savedEventReviewCard struct {
	Confirmation savedEventConfirmation `json:"confirmation"`
	Names        []string               `json:"names,omitempty"`
}

func (c Config) registerSavedEventCards(m *mcp.Server, transport *localTransport, grantID, bearer string, grant Grant, permissions grantedAccess, in requestedTool, selected []Space) {
	if len(permissions.savedEvents) == 0 {
		return
	}
	session := cardSession{owner: grant.Owner, key: c.connectionKey("sneat/saved-event/review/1/", grantID)}
	if len(selected) == 1 && selected[0].Type == "family" && permissions.savedEvents[selected[0].ID] == "write" {
		session.space = selected[0]
	}
	access := SavedEventAccess{Owner: grant.Owner, SpaceID: session.space.ID, ContactsRead: session.space.Contacts != ""}
	access.Recheck = func(ctx context.Context, tx dal.ReadTransaction, requireContacts bool) error {
		return c.recheckSavedEventGrant(ctx, tx, grantID, bearer, grant, access.SpaceID, requireContacts)
	}
	registerSavedEventTools(m, session, access, c.SavedEvents)
	if in.Name == "event_create" && access.SpaceID != "" {
		var original json.RawMessage
		transport.createResponse = &original
		operation, _ := in.Arguments.Other["operation_id"].(string)
		m.AddReceivingMiddleware(c.savedEventCreateMetadata(session, access, operation, &original))
	}
}

func (c Config) recheckSavedEventGrant(ctx context.Context, tx dal.ReadTransaction, id, bearer string, original Grant, spaceID string, requireContacts bool) error {
	var current Grant
	var err error
	if tx == nil {
		current, err = c.Store.Get(ctx, id)
	} else if store, ok := c.Store.(interface {
		GetInTransaction(context.Context, dal.ReadTransaction, string) (Grant, error)
	}); ok {
		current, err = store.GetInTransaction(ctx, tx, id)
	} else {
		return errAccess
	}
	now := time.Now()
	if err != nil || current.Owner != original.Owner || current.Client != original.Client ||
		!current.active(now) || !now.Before(current.AccessUntil) || !matches(bearer, current.AccessHash) {
		return errAccess
	}
	permissions := c.permissions(current)
	if permissions.savedEvents[spaceID] != "write" || (requireContacts && permissions.contacts[spaceID] == "") {
		return errAccess
	}
	return nil
}

func (c Config) savedEventCreateMetadata(session cardSession, access SavedEventAccess, operation string, original *json.RawMessage) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, req)
			call, _ := result.(*mcp.CallToolResult)
			if err != nil || call == nil || call.IsError || method != "tools/call" || len(*original) == 0 || !savedEventRequestID.MatchString(operation) {
				return result, err
			}
			token, sealErr := c.SavedEvents.SealCreate(ctx, access.Owner, access.SpaceID, operation, *original)
			if sealErr == nil && token != "" {
				if call.Meta == nil {
					call.Meta = mcp.Meta{}
				}
				proof := session.signature(savedEventMeta, []string{access.SpaceID, token}, "0")
				call.Meta[savedEventMeta] = map[string]string{"create_token": token + "." + proof}
			}
			return result, nil
		}
	}
}

func addSavedEventTool[In any](m *mcp.Server, name, title string, write bool, call func(context.Context, In) (*mcp.CallToolResult, error)) {
	addCardTool(m, cardTool{name: name, title: title, resource: mcpserver.CalendarURI, appOnly: true, write: write, requiresWrite: true}, call)
}

func savedEventResult(status string, data any) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: status}},
		Meta:    mcp.Meta{savedEventMeta: data},
	}
}

func registerSavedEventTools(m *mcp.Server, session cardSession, access SavedEventAccess, service *SavedEventService) {
	addSavedEventTool(m, toolSavedEventOpen, "Open saved event setup", false, func(ctx context.Context, key SavedEventKey) (*mcp.CallToolResult, error) {
		trusted, allowed := savedEventKey(session, access, key, nil)
		if !allowed {
			return nil, errAccess
		}
		view, err := service.Load(ctx, access.withCreateToken(trusted.CreateToken), trusted)
		if err != nil {
			return nil, errLoad
		}
		if !access.ContactsRead {
			view.Participants = nil
		}
		if view.Estimate != nil && (view.Series || view.Estimate.LocalStartDate != view.LocalStartDate || !validExpectedCost(view.Estimate.SavedEventExpectedCost)) {
			view.Estimate = nil
		}
		return savedEventResult("Optional setup for the saved event is ready in the card.", view), nil
	})
	addSavedEventTool(m, toolSavedEventReview, "Review saved event setup", false, func(ctx context.Context, change SavedEventChange) (*mcp.CallToolResult, error) {
		trusted, allowed := savedEventKey(session, access, change.SavedEventKey, change.ContactIDs)
		if !allowed {
			return nil, errAccess
		}
		if !validSavedEventChange(change) {
			return nil, errPreview
		}
		view, err := service.Load(ctx, access.withCreateToken(trusted.CreateToken), trusted)
		if err != nil {
			return nil, errLoad
		}
		if !sameSavedEventReview(change.Review, view.Review) {
			return savedEventResult("The event changed. Reload and review again.", map[string]bool{"stale": true}), nil
		}
		names, ok := savedEventNames(change.ContactIDs, view.Participants)
		if !ok || (change.ExpectedCost != nil && (!view.CanAddExpectedCost || view.Series)) {
			return nil, errPreview
		}
		now := time.Now()
		if !now.Before(view.Review.ExpiresAt) {
			return nil, errReview
		}
		change.Review = view.Review
		if limit := now.Add(reviewTTL); limit.Before(change.Review.ExpiresAt) {
			change.Review.ExpiresAt = limit
		}
		slices.Sort(change.ContactIDs)
		confirmation := savedEventConfirmation{SavedEventChange: change, Proof: session.sign(toolSavedEventSave, change, now)}
		return savedEventResult("Review the optional changes in the card before saving.", savedEventReviewCard{Confirmation: confirmation, Names: names}), nil
	})
	addSavedEventTool(m, toolSavedEventSave, "Save reviewed event setup", true, func(ctx context.Context, in savedEventConfirmation) (*mcp.CallToolResult, error) {
		trusted, allowed := savedEventKey(session, access, in.SavedEventKey, in.ContactIDs)
		if !allowed {
			return nil, errAccess
		}
		now := time.Now()
		if !session.validates(toolSavedEventSave, in.SavedEventChange, in.Proof, now) || !now.Before(in.Review.ExpiresAt) {
			return nil, errReview
		}
		in.SavedEventKey = trusted
		if err := service.Save(ctx, access.withConfirmation(in.SavedEventChange), in.SavedEventChange); err != nil {
			if errors.Is(err, ErrEditStale) {
				return savedEventResult("The event changed. Reload and review again.", map[string]bool{"stale": true}), nil
			}
			return nil, errSave
		}
		return savedEventResult("Event details saved.", map[string]bool{"applied": true}), nil
	})
	addSavedEventTool(m, toolSavedEventResult, "Check a saved event setup result", false, func(ctx context.Context, in savedEventConfirmation) (*mcp.CallToolResult, error) {
		trusted, allowed := savedEventKey(session, access, in.SavedEventKey, in.ContactIDs)
		if !allowed {
			return nil, errAccess
		}
		if _, ok := session.reviewProofExpiry(toolSavedEventSave, in.SavedEventChange, in.Proof); !ok {
			return nil, errReview
		}
		in.SavedEventKey = trusted
		applied, err := service.Result(ctx, access.withConfirmation(in.SavedEventChange), in.SavedEventChange)
		if err != nil {
			return nil, errLoad
		}
		return savedEventResult("Event setup result checked.", map[string]bool{"applied": applied}), nil
	})
}

func (access SavedEventAccess) withCreateToken(token string) SavedEventAccess {
	access.VerifyCreateToken = func(candidate string) error {
		if !hmac.Equal([]byte(candidate), []byte(token)) {
			return errAccess
		}
		return nil
	}
	return access
}

func (access SavedEventAccess) withConfirmation(reviewed SavedEventChange) SavedEventAccess {
	access = access.withCreateToken(reviewed.CreateToken)
	reviewed.ContactIDs = slices.Clone(reviewed.ContactIDs)
	if reviewed.ExpectedCost != nil {
		cost := *reviewed.ExpectedCost
		reviewed.ExpectedCost = &cost
	}
	access.VerifyConfirmation = func(candidate SavedEventChange) error {
		if candidate.SavedEventKey != reviewed.SavedEventKey || candidate.RequestID != reviewed.RequestID ||
			!sameSavedEventReview(candidate.Review, reviewed.Review) || !candidate.Review.ExpiresAt.Equal(reviewed.Review.ExpiresAt) ||
			!slices.Equal(candidate.ContactIDs, reviewed.ContactIDs) || !sameExpectedCost(candidate.ExpectedCost, reviewed.ExpectedCost) {
			return errReview
		}
		return nil
	}
	return access
}

func sameExpectedCost(first, second *SavedEventExpectedCost) bool {
	if first == nil || second == nil {
		return first == second
	}
	return *first == *second
}

func savedEventKey(session cardSession, access SavedEventAccess, key SavedEventKey, contacts []string) (SavedEventKey, bool) {
	if key.SpaceID == "" || key.SpaceID != access.SpaceID || key.EventID == "" || (len(contacts) != 0 && !access.ContactsRead) {
		return key, false
	}
	cut := strings.LastIndexByte(key.CreateToken, '.')
	if cut <= 0 {
		return key, false
	}
	token, proof := key.CreateToken[:cut], key.CreateToken[cut+1:]
	if !hmac.Equal([]byte(proof), []byte(session.signature(savedEventMeta, []string{key.SpaceID, token}, "0"))) {
		return key, false
	}
	key.CreateToken = token
	return key, true
}

func sameSavedEventReview(first, second SavedEventReview) bool {
	return first.StateFingerprint != "" && first.StateFingerprint == second.StateFingerprint &&
		first.Version == second.Version && first.PriceRevision == second.PriceRevision
}

func validSavedEventChange(change SavedEventChange) bool {
	return savedEventRequestID.MatchString(change.RequestID) && len(change.ContactIDs) <= 100 &&
		(len(change.ContactIDs) != 0 || change.ExpectedCost != nil) &&
		(change.ExpectedCost == nil || validExpectedCost(*change.ExpectedCost))
}

func validExpectedCost(cost SavedEventExpectedCost) bool {
	return cost.AmountMinor > 0 && cost.AmountMinor <= maxExpectedMinor &&
		(cost.Currency == "EUR" || cost.Currency == "GBP" || cost.Currency == "USD")
}

func savedEventNames(ids []string, members []SavedEventParticipant) ([]string, bool) {
	eligible := make(map[string]string, len(members))
	for _, member := range members {
		if !member.AlreadyParticipating && member.ContactID != "" {
			eligible[member.ContactID] = member.DisplayName
		}
	}
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		name, found := eligible[id]
		if !found {
			return nil, false
		}
		names = append(names, name)
		delete(eligible, id)
	}
	return names, true
}
