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
	maxSavedEventPeople  = 50
	initialSetupTimeout  = 1500 * time.Millisecond
)

var savedEventRequestID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type savedEventConfirmation struct {
	SavedEventChange
	Proof string `json:"proof"`
}

type savedEventOpenInput struct {
	SavedEventKey
	SavedConfirmation *savedEventConfirmation `json:"saved_confirmation,omitempty"`
	Country           string                  `json:"country,omitempty"`
}

type savedEventReviewCard struct {
	Confirmation savedEventConfirmation `json:"confirmation"`
	Names        []string               `json:"names,omitempty"`
	Title        string                 `json:"title"`
	LocalDate    string                 `json:"local_start_date"`
}

func (c Config) registerSavedEventCards(m *mcp.Server, transport *localTransport, grantID, bearer string, grant Grant, permissions grantedAccess, in requestedTool, selected []Space) {
	session := cardSession{owner: grant.Owner, key: c.connectionKey("sneat/saved-event/review/1/", grantID)}
	if len(selected) == 1 && selected[0].Type == "family" {
		session.space = selected[0]
	}
	access := SavedEventAccess{Owner: grant.Owner, SpaceID: session.space.ID, ContactsRead: session.space.Contacts != ""}
	access.Recheck = func(ctx context.Context, tx dal.ReadTransaction, requireContacts bool) error {
		return c.recheckSavedEventGrant(ctx, tx, grantID, bearer, grant, access.SpaceID, requireContacts)
	}
	if len(permissions.savedEvents) != 0 {
		toolAccess := access
		if permissions.savedEvents[access.SpaceID] != "write" {
			toolAccess.SpaceID = ""
		}
		registerSavedEventTools(m, session, toolAccess, c.SavedEvents, c.CurrencySetup)
	}
	if c.savedEventsReady() && in.Name == "event_create" && access.SpaceID != "" {
		var original json.RawMessage
		transport.createResponse = &original
		operation, _ := in.Arguments.Other["operation_id"].(string)
		m.AddReceivingMiddleware(c.savedEventCreateMetadata(session, access, operation, &original, permissions.savedEvents[access.SpaceID] == "write"))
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

type savedEventCardInit struct {
	SpaceID string          `json:"space_id"`
	Token   string          `json:"create_token,omitempty"`
	Warning string          `json:"warning,omitempty"`
	View    *SavedEventView `json:"view,omitempty"`
}

func (c Config) savedEventCreateMetadata(session cardSession, access SavedEventAccess, operation string, original *json.RawMessage, allowed bool) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, req)
			call, _ := result.(*mcp.CallToolResult)
			if err != nil || call == nil || call.IsError || method != "tools/call" || len(*original) == 0 || !savedEventRequestID.MatchString(operation) {
				return result, err
			}
			raw, _ := call.StructuredContent.(json.RawMessage)
			var content map[string]json.RawMessage
			var eventID string
			if json.Unmarshal(raw, &content) != nil || json.Unmarshal(content["event_id"], &eventID) != nil || eventID == "" {
				return result, nil
			}
			init := c.prepareSavedEventCard(ctx, session, access, eventID, operation, *original, allowed)
			if call.Meta == nil {
				call.Meta = mcp.Meta{}
			}
			call.Meta[savedEventMeta] = init
			attachSavedEventAvailability(call, content, init.View)
			return result, nil
		}
	}
}

func (c Config) prepareSavedEventCard(ctx context.Context, session cardSession, access SavedEventAccess, eventID, operation string, original json.RawMessage, allowed bool) savedEventCardInit {
	init := savedEventCardInit{SpaceID: access.SpaceID}
	if !allowed {
		init.Warning = "Reconnect Sneat App from your assistant’s settings and enable Calendar: View & edit calendar for this Family Space, or open the saved event in Sneat."
		return init
	}
	token, err := c.SavedEvents.SealCreate(ctx, access.Owner, access.SpaceID, operation, original)
	if err != nil || token == "" {
		init.Warning = "Optional details are unavailable for this saved event. Open it in Sneat to add details."
		return init
	}
	init.Token = token + "." + session.signature(savedEventMeta, []string{access.SpaceID, token}, "0")
	key := SavedEventKey{SpaceID: access.SpaceID, EventID: eventID, CreateToken: token}
	ctx, cancel := context.WithTimeout(ctx, initialSetupTimeout)
	defer cancel()
	view, err := c.SavedEvents.Load(ctx, access.withCreateToken(token), key)
	if err != nil {
		init.Warning = "Optional details are temporarily unavailable. Reload the details or open the event in Sneat."
		return init
	}
	init.View = cleanSavedEventView(view, access.ContactsRead, nil)
	return init
}

func attachSavedEventAvailability(call *mcp.CallToolResult, content map[string]json.RawMessage, view *SavedEventView) {
	if view == nil {
		return
	}
	available := mcpserver.SavedEventSetupAvailability{
		Participants: slices.ContainsFunc(view.Participants, func(p SavedEventParticipant) bool { return !p.AlreadyParticipating }),
		ExpectedCost: view.CanAddExpectedCost && !view.Series,
	}
	if !available.Participants && !available.ExpectedCost {
		return
	}
	// The signal contains only booleans. Keep the legacy text JSON in sync.
	field, _ := json.Marshal(available)
	content["saved_event_setup"] = field
	raw, _ := json.Marshal(content)
	call.StructuredContent = json.RawMessage(raw)
	call.Content = []mcp.Content{&mcp.TextContent{Text: string(raw)}}
}

func cleanSavedEventView(view SavedEventView, contacts bool, confirmation *SavedEventChange) *SavedEventView {
	view.ContactsRequired = !contacts
	if !contacts {
		view.Participants = nil
	}
	if view.Estimate != nil && (confirmation == nil || confirmation.ExpectedCost == nil || view.Series ||
		view.Estimate.LocalStartDate != view.LocalStartDate || !validExpectedCost(view.Estimate.SavedEventExpectedCost) ||
		view.Estimate.SavedEventExpectedCost != *confirmation.ExpectedCost) {
		view.Estimate = nil
	}
	switch view.CurrencySource {
	case "space_primary", "user_primary", "space_country", "user_country":
		if !currencyCode.MatchString(view.SuggestedCurrency) {
			view.SuggestedCurrency, view.CurrencySource = "", ""
		}
	default:
		view.SuggestedCurrency, view.CurrencySource = "", ""
	}
	if view.Series || !view.CanAddExpectedCost || confirmation != nil {
		view.SuggestedCurrency, view.CurrencySource, view.NeedsCountry = "", "", false
	} else if view.SuggestedCurrency != "" {
		view.NeedsCountry = false
	}
	return &view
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

func registerSavedEventTools(m *mcp.Server, session cardSession, access SavedEventAccess, service *SavedEventService, currency *CurrencySetupService) {
	addSavedEventTool(m, toolSavedEventOpen, "Open saved event setup", false, func(ctx context.Context, in savedEventOpenInput) (*mcp.CallToolResult, error) {
		var contacts []string
		if in.SavedConfirmation != nil {
			contacts = in.SavedConfirmation.ContactIDs
		}
		trusted, allowed := savedEventKey(session, access, in.SavedEventKey, contacts)
		if !allowed {
			return nil, errAccess
		}
		loadAccess := access.withCreateToken(trusted.CreateToken)
		if in.Country != "" {
			if in.SavedConfirmation != nil {
				return nil, errReview
			}
			// Use the keyed eligibility path without a profile or directory read.
			loadAccess = access.withReviewContacts(trusted.CreateToken, nil)
		} else if signed := in.SavedConfirmation; signed != nil {
			if _, ok := session.reviewProofExpiry(toolSavedEventSave, signed.SavedEventChange, signed.Proof); !ok || signed.SavedEventKey != in.SavedEventKey {
				return nil, errReview
			}
			change := signed.SavedEventChange
			change.SavedEventKey = trusted
			loadAccess = access.withConfirmation(change)
			loadAccess.SavedConfirmation = &change
		}
		view, err := service.Load(ctx, loadAccess, trusted)
		if err != nil {
			return nil, errLoad
		}
		if in.Country != "" {
			var suggestion string
			if view.CanAddExpectedCost && !view.Series {
				suggestion = currency.currencyForCountry(in.Country)
			}
			return savedEventResult("Country lookup completed for the card.", map[string]string{"suggested_currency": suggestion}), nil
		}
		return savedEventResult("Optional setup for the saved event is ready in the card.", cleanSavedEventView(view, access.ContactsRead, loadAccess.SavedConfirmation)), nil
	})
	addSavedEventTool(m, toolSavedEventReview, "Review saved event setup", false, func(ctx context.Context, change SavedEventChange) (*mcp.CallToolResult, error) {
		trusted, allowed := savedEventKey(session, access, change.SavedEventKey, change.ContactIDs)
		if !allowed {
			return nil, errAccess
		}
		if !validSavedEventChange(change) {
			return nil, errPreview
		}
		slices.Sort(change.ContactIDs)
		if len(slices.Compact(slices.Clone(change.ContactIDs))) != len(change.ContactIDs) {
			return nil, errPreview
		}
		reviewAccess := access.withReviewContacts(trusted.CreateToken, change.ContactIDs)
		view, err := service.Load(ctx, reviewAccess, trusted)
		if errors.Is(err, ErrSavedEventMemberStale) {
			return savedEventMemberStaleResult(), nil
		}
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
		confirmation := savedEventConfirmation{SavedEventChange: change, Proof: session.sign(toolSavedEventSave, change, now)}
		return savedEventResult("Review the optional changes in the card before saving.", savedEventReviewCard{
			Confirmation: confirmation, Names: names, Title: view.Title, LocalDate: view.LocalStartDate,
		}), nil
	})
	addSavedEventTool(m, toolSavedEventSave, "Save reviewed event setup", true, func(ctx context.Context, in savedEventConfirmation) (*mcp.CallToolResult, error) {
		trusted, allowed := savedEventKey(session, access, in.SavedEventKey, in.ContactIDs)
		if !allowed {
			return nil, errAccess
		}
		now := time.Now()
		until, verified := session.reviewProofExpiry(toolSavedEventSave, in.SavedEventChange, in.Proof)
		if !verified {
			return nil, errReview
		}
		in.SavedEventKey = trusted
		if !now.Before(until) || !now.Before(in.Review.ExpiresAt) {
			// This call did not start a write. An earlier call may still have a receipt.
			return checkSavedEventResult(ctx, service, access, in.SavedEventChange, until, true)
		}
		if err := service.Save(ctx, access.withConfirmation(in.SavedEventChange), in.SavedEventChange); err != nil {
			if errors.Is(err, ErrSavedEventMemberStale) {
				return savedEventMemberStaleResult(), nil
			}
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
		until, ok := session.reviewProofExpiry(toolSavedEventSave, in.SavedEventChange, in.Proof)
		if !ok {
			return nil, errReview
		}
		in.SavedEventKey = trusted
		return checkSavedEventResult(ctx, service, access, in.SavedEventChange, until, false)
	})
}

func checkSavedEventResult(ctx context.Context, service *SavedEventService, access SavedEventAccess, change SavedEventChange, until time.Time, saveNotStarted bool) (*mcp.CallToolResult, error) {
	confirmedAccess := access.withConfirmation(change)
	currentReceipt := func() (bool, error) { return service.Result(ctx, confirmedAccess, change) }
	checked := func(applied, canRetry bool) *mcp.CallToolResult {
		return savedEventResult("Event setup result checked.", map[string]bool{
			"applied": applied, "can_retry": canRetry, "expired": !applied && !canRetry, "save_not_started": saveNotStarted,
		})
	}
	valid := func() bool {
		now := time.Now()
		return now.Before(until) && now.Before(change.Review.ExpiresAt)
	}
	if applied, err := currentReceipt(); err != nil {
		return nil, errLoad
	} else if applied || !valid() {
		return checked(applied, false), nil
	}
	view, err := service.Load(ctx, access.withReviewContacts(change.CreateToken, change.ContactIDs), change.SavedEventKey)
	memberStale := errors.Is(err, ErrSavedEventMemberStale)
	eventStale := errors.Is(err, ErrEditStale)
	if err != nil && !memberStale && !eventStale {
		return nil, errLoad
	}
	_, peopleOK := savedEventNames(change.ContactIDs, view.Participants)
	same := sameSavedEventReview(change.Review, view.Review) &&
		(change.ExpectedCost == nil || (view.CanAddExpectedCost && !view.Series))
	if !memberStale && !eventStale && peopleOK && same {
		return checked(false, valid()), nil
	}
	// The prior Save can finish between the receipt miss and the keyed read.
	if applied, err := currentReceipt(); err != nil {
		return nil, errLoad
	} else if applied {
		return checked(true, false), nil
	}
	if memberStale {
		return savedEventMemberStaleResult(), nil
	}
	if eventStale {
		return savedEventResult("The event changed. Reload and review again.", map[string]bool{"stale": true}), nil
	}
	return savedEventResult("The event or eligible participants changed. Reload the current options before reviewing again.", map[string]bool{"stale": true}), nil
}

func savedEventMemberStaleResult() *mcp.CallToolResult {
	return savedEventResult("A selected family member is no longer eligible. Reload or change your selection.", map[string]bool{"member_stale": true})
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

func (access SavedEventAccess) withReviewContacts(token string, ids []string) SavedEventAccess {
	access = access.withCreateToken(token)
	access.ReviewContactIDs = append([]string{}, ids...)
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
	if key.SpaceID == "" || key.SpaceID != access.SpaceID || key.EventID == "" || len(contacts) > maxSavedEventPeople || (len(contacts) != 0 && !access.ContactsRead) {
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
	return savedEventRequestID.MatchString(change.RequestID) &&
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
