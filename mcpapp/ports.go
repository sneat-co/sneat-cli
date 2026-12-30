package mcpapp

import (
	"context"
	"errors"
)

// ErrEditStale is the adapter's signal that the reviewed revision has changed.
var ErrEditStale = errors.New("the item changed; reload it and review again")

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

func (c Config) budgetReady() bool {
	return c.Budget != nil && c.Budget.Summary != nil
}
