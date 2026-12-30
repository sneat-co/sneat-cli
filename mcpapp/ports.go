package mcpapp

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/dal-go/dalgo/dal"
)

// ErrEditStale is the adapter's signal that the reviewed revision has changed.
var ErrEditStale = errors.New("the item changed; reload it and review again")

// ErrSavedEventMemberStale signals that a selected family member is no longer eligible.
var ErrSavedEventMemberStale = errors.New("a selected family member is no longer eligible")

// ContactService binds the host's Space-scoped contact profile operations.
// Save must use a transaction that rechecks membership and expectedRevision.
type ContactService struct {
	Search func(ctx context.Context, owner, spaceID, query string) (ContactSearch, error)
	Get    func(ctx context.Context, owner, spaceID, contactID string) (ContactProfile, error)
	Save   func(ctx context.Context, owner, spaceID, contactID string, expectedRevision int, changes ContactChanges) (ContactProfile, error)
}

type ContactSummary struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type ContactSearch struct {
	Contacts  []ContactSummary `json:"contacts"`
	Truncated bool             `json:"truncated"`
}

type ContactProfile struct {
	ContactSummary
	FirstName string
	LastName  string
	Nickname  string
	FullName  string
	Revision  int
}

// ContactChanges names only fields the person edited. Empty strings clear a name.
type ContactChanges struct {
	FirstName *string `json:"first_name,omitempty"`
	LastName  *string `json:"last_name,omitempty"`
	Nickname  *string `json:"nickname,omitempty"`
}

// CalendarService binds the host's existing happening editor.
// Preview projects the patch on its current revision. Save rechecks both
// membership and revision in the same transaction as the write.
type CalendarService struct {
	Get     func(ctx context.Context, owner, spaceID, happeningID string) (HappeningView, error)
	Preview func(ctx context.Context, owner string, patch HappeningPatch) (HappeningView, error)
	Save    func(ctx context.Context, owner string, patch HappeningPatch) (HappeningView, error)
}

type HappeningSchedule struct {
	StartDate string `json:"start_date"`
	StartTime string `json:"start_time"`
	EndDate   string `json:"end_date"`
	EndTime   string `json:"end_time"`
}

type HappeningView struct {
	Title         string
	Summary       string
	Description   string
	Revision      string
	Scope         string
	Reason        string
	CanEdit       bool
	CanReschedule bool
	Schedule      *HappeningSchedule
}

type HappeningPatch struct {
	SpaceID     string             `json:"space_id"`
	HappeningID string             `json:"happening_id"`
	Revision    string             `json:"revision"`
	Scope       string             `json:"scope"`
	Title       *string            `json:"title,omitempty"`
	Summary     *string            `json:"summary,omitempty"`
	Description *string            `json:"description,omitempty"`
	Schedule    *HappeningSchedule `json:"schedule,omitempty"`
}

// SavedEventService enriches an already saved event through the host's keyed
// Calendarius operations. SealCreate accepts only the original create response.
// Load offers only active family members visible with Contacts read. Member
// contacts with linked accounts must still be active members of this Space.
// Save and Result must recheck the grant and membership in the transaction.
// Save revalidates every selected member there before adding a participant.
// Return ErrSavedEventMemberStale only when no part of the change applied.
// Result reads only the receipt and reports whether the exact change applied.
type SavedEventService struct {
	SealCreate func(ctx context.Context, owner, spaceID, requestID string, response json.RawMessage) (string, error)
	Load       func(ctx context.Context, access SavedEventAccess, key SavedEventKey) (SavedEventView, error)
	Save       func(ctx context.Context, access SavedEventAccess, change SavedEventChange) error
	Result     func(ctx context.Context, access SavedEventAccess, change SavedEventChange) (bool, error)
}

// CurrencySetupService binds an optional preference action to native browser
// sign-in. Authenticate must reject assistant grants and delegated identities.
type CurrencySetupService struct {
	Authenticate    func(ctx context.Context, browserBearer string) (context.Context, string, error)
	Load            func(ctx context.Context, owner string) (CurrencySetupView, error)
	Confirm         func(ctx context.Context, owner, revision, currency string) error
	CountryCurrency func(country string) (string, bool)
}

// CurrencySetupView contains only the preference and revision needed by the
// trusted consent page. Confirm must compare owner and revision in its write.
type CurrencySetupView struct {
	PrimaryCurrency   string `json:"primary_currency,omitempty"`
	SuggestedCurrency string `json:"suggested_currency,omitempty"`
	Revision          string `json:"revision"`
}

// SavedEventAccess is trusted host-side state. Recheck reads the exact grant
// in the supplied transaction. The host must also check live Space membership.
type SavedEventAccess struct {
	Owner        string
	SpaceID      string
	ContactsRead bool
	// ReviewContactIDs requests keyed eligibility without a full display read.
	// Validate selected contacts for a review or receipt miss in that transaction.
	// An empty non-nil slice checks cost eligibility alone, including country
	// suggestions. Nil requests the normal display with eligible suggestions.
	ReviewContactIDs []string
	// SavedConfirmation is populated only for a post-save Load with an
	// authenticated confirmation. Verify its receipt before projecting the
	// exact reviewed cost and event occurrence.
	SavedConfirmation *SavedEventChange
	Recheck           func(ctx context.Context, tx dal.ReadTransaction, requireContacts bool) error
	// VerifyCreateToken accepts only the token authenticated for this call.
	VerifyCreateToken func(string) error
	// VerifyConfirmation is set for Save and Result. Invoke it with the
	// translated facade request to confirm its exact reviewed fields.
	VerifyConfirmation func(SavedEventChange) error
}

type SavedEventKey struct {
	SpaceID     string `json:"space_id"`
	EventID     string `json:"event_id"`
	CreateToken string `json:"create_token"`
}

// SavedEventParticipant represents an eligible active family member, including
// an unlinked contact with the family-membership role.
type SavedEventParticipant struct {
	ContactID            string `json:"contact_id"`
	DisplayName          string `json:"display_name"`
	AlreadyParticipating bool   `json:"already_participating,omitempty"`
}

type SavedEventReview struct {
	Version          int64     `json:"version"`
	PriceRevision    int64     `json:"price_revision"`
	StateFingerprint string    `json:"state_fingerprint"`
	ExpiresAt        time.Time `json:"expires_at"`
}

type SavedEventView struct {
	Title              string                  `json:"title"`
	LocalStartDate     string                  `json:"local_start_date"`
	Series             bool                    `json:"series,omitempty"`
	CanAddExpectedCost bool                    `json:"can_add_expected_cost,omitempty"`
	ContactsRequired   bool                    `json:"contacts_required,omitempty"`
	Participants       []SavedEventParticipant `json:"participants,omitempty"`
	Review             SavedEventReview        `json:"review"`
	Estimate           *SavedEventEstimate     `json:"estimate,omitempty"`
	SuggestedCurrency  string                  `json:"suggested_currency,omitempty"`
	// CurrencySource is space_primary, user_primary, space_country or user_country.
	CurrencySource string `json:"currency_source,omitempty"`
	NeedsCountry   bool   `json:"needs_country,omitempty"`
}

type SavedEventExpectedCost struct {
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
}

type SavedEventEstimate struct {
	SavedEventExpectedCost
	LocalStartDate string `json:"local_start_date"`
}

type SavedEventChange struct {
	SavedEventKey
	Review       SavedEventReview        `json:"review"`
	RequestID    string                  `json:"request_id"`
	ContactIDs   []string                `json:"contact_ids,omitempty"`
	ExpectedCost *SavedEventExpectedCost `json:"expected_cost,omitempty"`
}

// BudgetService supplies complete keyed monthly summaries. An empty complete,
// available result may mean there are no rows. A failed or partial lookup is
// unavailable and must never be shown as an empty budget.
type BudgetService struct {
	Summary func(ctx context.Context, owner, spaceID, month, contactID string) (BudgetSummary, error)
}

type BudgetSummary struct {
	Available bool        `json:"available"`
	Complete  bool        `json:"complete"`
	Rows      []BudgetRow `json:"rows,omitempty"`
}

type BudgetRow struct {
	Currency       string `json:"currency"`
	Activity       string `json:"activity"`
	ExpectedMinor  string `json:"expected_minor"`
	ConfirmedMinor string `json:"confirmed_minor"`
	DecimalPlaces  int    `json:"decimal_places"`
}

func (c Config) contactsReady() bool {
	s := c.Contacts
	return s != nil && s.Search != nil && s.Get != nil && s.Save != nil
}

func (c Config) calendarReady() bool {
	s := c.Calendar
	return s != nil && s.Get != nil && s.Preview != nil && s.Save != nil
}

func (c Config) savedEventsReady() bool {
	s := c.SavedEvents
	return s != nil && s.SealCreate != nil && s.Load != nil && s.Save != nil && s.Result != nil
}

func (c Config) calendarPermissionReady() bool {
	return c.calendarReady() || c.savedEventsReady()
}

func (c Config) budgetReady() bool {
	return c.Budget != nil && c.Budget.Summary != nil
}
