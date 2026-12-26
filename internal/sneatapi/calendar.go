package sneatapi

import (
	"context"
	"net/http"
	"net/url"

	"github.com/sneat-co/calendarius/backend/dbo4calendarius"
	"github.com/sneat-co/calendarius/backend/dto4calendarius"
)

// calendariusPath turns a calendarius route ("/v0/happenings/update_slot")
// into the relative path this Client's baseURL (already ending in ".../v0/")
// expects, the same way sneataiPath does for sneatai routes.
func calendariusPath(p string) string {
	return sneataiPath(p)
}

// UpdateSlot POSTs happenings/update_slot, replacing one slot's timing
// wholesale -- used for a non-recurring happening's reschedule (⛔ HTTP only,
// never a direct Firestore write).
func (c *Client) UpdateSlot(ctx context.Context, req dto4calendarius.HappeningSlotRequest) error {
	return c.do(ctx, http.MethodPost, calendariusPath("/v0/happenings/update_slot"), req, nil)
}

// AdjustSlot POSTs happenings/adjust_slot, a per-date deviation of a
// recurring happening's slot (e.g. "just this Friday moves to 16:00")
// rather than a wholesale rewrite.
func (c *Client) AdjustSlot(ctx context.Context, req dto4calendarius.HappeningSlotDateRequest) error {
	return c.do(ctx, http.MethodPost, calendariusPath("/v0/happenings/adjust_slot"), req, nil)
}

// CancelAdjustment POSTs happenings/cancel_adjustment, removing a per-date
// deviation adjust_slot staged -- the undo of AdjustSlot (B2 ruling),
// restoring that occurrence to the recurring template.
func (c *Client) CancelAdjustment(ctx context.Context, req dto4calendarius.HappeningDateSlotIDRequest) error {
	return c.do(ctx, http.MethodPost, calendariusPath("/v0/happenings/cancel_adjustment"), req, nil)
}

// CancelHappening POSTs happenings/cancel_happening.
func (c *Client) CancelHappening(ctx context.Context, req dto4calendarius.CancelHappeningRequest) error {
	return c.do(ctx, http.MethodPost, calendariusPath("/v0/happenings/cancel_happening"), req, nil)
}

// RevokeHappeningCancellation POSTs happenings/revoke_happening_cancellation
// -- the undo of CancelHappening. It takes the same CancelHappeningRequest
// shape (Date/SlotID included) CancelHappening does: calendarius's own
// facade4calendarius.RevokeHappeningCancellation needs the same Date/SlotID
// that cancelled an occurrence to un-cancel that same occurrence (S6) -- a
// prior version took the bare HappeningRequest, which could only ever
// revoke a whole-happening cancellation.
func (c *Client) RevokeHappeningCancellation(ctx context.Context, req dto4calendarius.CancelHappeningRequest) error {
	return c.do(ctx, http.MethodPost, calendariusPath("/v0/happenings/revoke_happening_cancellation"), req, nil)
}

// CreateHappening POSTs happenings/create_happening -- calendar.add_happening
// (founder ask, add-event-prompt.md scratchpad: "ability to add calendar
// events -- it's core must have feature"). Returns the created happening's
// ID so the caller (SneatExecutor.addHappening) can build an undo (permanent
// delete) and a resolvable EntityRef for the new happening.
func (c *Client) CreateHappening(ctx context.Context, req dto4calendarius.CreateHappeningRequest) (dto4calendarius.CreateHappeningResponse, error) {
	var out dto4calendarius.CreateHappeningResponse
	err := c.do(ctx, http.MethodPost, calendariusPath("/v0/happenings/create_happening"), req, &out)
	return out, err
}

// UpdateHappeningTexts POSTs happenings/update_happening_texts -- used for
// calendar.update_happening's rename-only slice (B: "Rename the sync to
// Weekly planning"). Every UpdateHappeningRequest field besides Title is a
// pointer left nil, so this call touches ONLY the title (see that DTO's own
// doc comment: an absent key is a no-op, not an erase).
func (c *Client) UpdateHappeningTexts(ctx context.Context, req dto4calendarius.UpdateHappeningRequest) error {
	return c.do(ctx, http.MethodPost, calendariusPath("/v0/happenings/update_happening_texts"), req, nil)
}

// DeleteHappening calls DELETE happenings/delete_happening -- m9's "re-add
// alongside a delete_happening intent if a later slice needs permanent
// deletion" now applies: this is addHappening's undo (a just-created
// happening has nothing to preserve, unlike CancelHappening's reversible
// mark), never something a decision or the main LLM asks for directly.
func (c *Client) DeleteHappening(ctx context.Context, req dto4calendarius.HappeningRequest) error {
	return c.do(ctx, http.MethodDelete, calendariusPath("/v0/happenings/delete_happening"), req, nil)
}

// AgendaQuery selects what is on from one date to another, both included.
type AgendaQuery struct {
	SpaceID string
	From    string
	To      string
	// TimeZone is an IANA name. If it is empty, the Space's own zone applies.
	TimeZone string
	Cursor   string
}

// AgendaEvent is one occurrence. An all-day one has dates instead of times.
type AgendaEvent struct {
	EventID string `json:"eventID"`
	SlotID  string `json:"slotID"`
	Title   string `json:"title"`
	Start   string `json:"start"`
	End     string `json:"end"`
	AllDay  bool   `json:"allDay"`
	Repeats bool   `json:"repeats"`
	Status  string `json:"status"`
}

// AgendaPage is one page of the agenda, ordered by start.
type AgendaPage struct {
	TimeZone string        `json:"timeZone"`
	Events   []AgendaEvent `json:"events"`
	// Unreadable names stored events that cannot be placed.
	Unreadable []struct {
		EventID string `json:"eventID"`
		Title   string `json:"title"`
		Reason  string `json:"reason"`
	} `json:"unreadable"`
	NextCursor string `json:"nextCursor"`
}

// Agenda GETs one page of happenings/agenda.
func (c *Client) Agenda(ctx context.Context, query AgendaQuery) (out AgendaPage, err error) {
	q := url.Values{"spaceID": {query.SpaceID}, "from": {query.From}, "to": {query.To}}
	if query.TimeZone != "" {
		q.Set("timeZone", query.TimeZone)
	}
	err = c.do(ctx, http.MethodGet, "happenings/agenda?"+pageQuery(q, query.Cursor), nil, &out)
	return
}

// AddEventRequest is a CreateHappeningRequest that is safe to repeat.
type AddEventRequest struct {
	dto4calendarius.CreateHappeningRequest
	RequestID string `json:"requestID,omitempty"`
}

// EventRecord is the part of a stored event that this client reads.
type EventRecord struct {
	Title string                                    `json:"title"`
	Slots map[string]*dbo4calendarius.HappeningSlot `json:"slots"`
}

// AddEventResponse is the answer to AddEvent. After a repeated request the ID
// is empty if the event was removed since.
type AddEventResponse struct {
	ID             string          `json:"id"`
	Dbo            EventRecord     `json:"dbo"`
	AlreadyApplied *AlreadyApplied `json:"alreadyApplied"`
}

// AddEvent POSTs happenings/create_happening with a request ID.
func (c *Client) AddEvent(ctx context.Context, req AddEventRequest) (out AddEventResponse, err error) {
	err = c.change(ctx, calendariusPath("/v0/happenings/create_happening"), req, &out)
	return
}
