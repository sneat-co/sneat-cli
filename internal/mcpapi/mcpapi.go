// Package mcpapi connects the MCP server to the Sneat API. It turns the tools'
// types into requests, and the API's failures into the kinds that the server
// explains to an assistant.
package mcpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/sneat-co/calendarius/backend/dbo4calendarius"
	"github.com/sneat-co/calendarius/backend/dto4calendarius"
	"github.com/sneat-co/listus/backend/const4listus"
	"github.com/sneat-co/listus/backend/dbo4listus"
	"github.com/sneat-co/listus/backend/dto4listus"
	"github.com/sneat-co/sneat-cli/internal/mcpserver"
	"github.com/sneat-co/sneat-cli/internal/sneatapi"
	"github.com/sneat-co/sneat-cli/internal/sneatauth"
	"github.com/sneat-co/sneat-cli/internal/tokensrc"
	"github.com/sneat-co/sneat-core-modules/spaceus/dto4spaceus"
	"github.com/sneat-co/sneat-go-core/coretypes"
)

// API implements mcpserver.API over HTTP.
type API struct{ client *sneatapi.Client }

var _ mcpserver.API = API{}

// New returns an API that calls client.
func New(client *sneatapi.Client) API { return API{client: client} }

// failure reports err as the kind of failure that it is. It returns nil for nil.
func failure(err error) error {
	if err == nil {
		return nil
	}
	// Without a token there is no request.
	_, notSent := errors.AsType[*sneatapi.TokenError](err)
	return &mcpserver.APIError{Kind: kindOf(err), NotSent: notSent, Err: err}
}

func kindOf(err error) mcpserver.Kind {
	if e, ok := errors.AsType[*sneatapi.TokenError](err); ok {
		if errors.Is(e, tokensrc.ErrAccountChanged) {
			return mcpserver.KindAccountChanged
		}
		if errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
			return mcpserver.KindUnavailable
		}
		if _, ok := errors.AsType[*tokensrc.RefreshError](e); ok {
			// Only a refusal says that the sign-in is no good. After an outage
			// or a limit at the token service it can still be used.
			if refused, ok := errors.AsType[*sneatauth.StatusError](e); !ok || !refused.SignInEnded() {
				return mcpserver.KindUnavailable
			}
		}
		return mcpserver.KindSignIn
	}
	if _, ok := errors.AsType[*sneatapi.TooLargeError](err); ok {
		return mcpserver.KindTooLarge
	}
	if _, ok := errors.AsType[*sneatapi.AnswerError](err); ok {
		return mcpserver.KindBadAnswer
	}
	e, ok := errors.AsType[*sneatapi.StatusError](err)
	if !ok {
		return mcpserver.KindUnavailable // no answer, or one that was cut off
	}
	if e.NoSuchCall() {
		return mcpserver.KindNotOffered
	}
	switch e.StatusCode {
	case http.StatusBadRequest:
		return mcpserver.KindInvalid
	case http.StatusUnauthorized, http.StatusForbidden:
		return mcpserver.KindNoAccess
	case http.StatusNotFound:
		return mcpserver.KindNotFound
	case http.StatusConflict:
		return mcpserver.KindConflict
	}
	if e.StatusCode >= 500 {
		return mcpserver.KindUnavailable
	}
	return mcpserver.KindRefused
}

func badAnswer(what string) error {
	return &mcpserver.APIError{Kind: mcpserver.KindBadAnswer, Err: errors.New(what)}
}

// Spaces lists the user's Spaces. It names no Space, so a refusal can only be
// about the sign-in.
func (a API) Spaces(ctx context.Context) ([]mcpserver.Space, error) {
	spaces, err := a.client.MySpaces(ctx)
	if err != nil {
		kind := kindOf(err)
		if kind == mcpserver.KindNoAccess {
			kind = mcpserver.KindSignIn
		}
		return nil, &mcpserver.APIError{Kind: kind, Err: err}
	}
	out := make([]mcpserver.Space, len(spaces))
	for i, v := range spaces {
		out[i] = mcpserver.Space{ID: v.ID, Type: v.Type, Title: v.Title, TimeZone: v.TimeZone}
	}
	return out, nil
}

// Lists lists the lists of a Space.
func (a API) Lists(ctx context.Context, spaceID string) ([]mcpserver.List, error) {
	lists, err := a.client.Lists(ctx, spaceID)
	out := make([]mcpserver.List, len(lists))
	for i, v := range lists {
		out[i] = mcpserver.List{ID: v.ID, Type: v.Type, Title: v.Title, Emoji: v.Emoji, ItemsCount: v.ItemsCount}
	}
	return out, failure(err)
}

// List reads one page of a list.
func (a API) List(ctx context.Context, spaceID, listID, cursor string) (mcpserver.ListPage, error) {
	page, err := a.client.List(ctx, spaceID, listID, cursor)
	out := mcpserver.ListPage{
		ID: page.ID, Type: page.Type, Title: page.Title, Total: page.Total, NextCursor: page.NextCursor,
		Items: listItems(page.Items),
	}
	return out, failure(err)
}

func listItems(items []sneatapi.ListItem) []mcpserver.ListItem {
	out := make([]mcpserver.ListItem, len(items))
	for i, v := range items {
		out[i] = mcpserver.ListItem{ID: v.ID, Title: v.Title, Emoji: v.Emoji, Done: v.IsDone, Quantity: v.Quantity, Unit: v.Unit}
	}
	return out
}

func listRequest(spaceID, listID string) dto4listus.ListRequest {
	return dto4listus.ListRequest{SpaceRequest: spaceRequest(spaceID), ListID: dbo4listus.ListKey(listID)}
}

func spaceRequest(spaceID string) dto4spaceus.SpaceRequest {
	return dto4spaceus.SpaceRequest{SpaceID: coretypes.SpaceID(spaceID)}
}

// AddListItems adds items to a list.
func (a API) AddListItems(ctx context.Context, requestID string, change mcpserver.NewListItems) (mcpserver.AddedListItems, error) {
	req := sneatapi.AddListItemsRequest{RequestID: requestID}
	req.ListRequest = listRequest(change.SpaceID, change.ListID)
	for _, item := range change.Items {
		req.Items = append(req.Items, dto4listus.CreateListItemRequest{
			ListItemBase: dbo4listus.ListItemBase{Title: item.Title, Quantity: item.Quantity, Unit: item.Unit},
		})
	}
	added, err := a.client.AddListItems(ctx, req)
	out := mcpserver.AddedListItems{
		Items:          make([]mcpserver.ListItem, len(added.Items)),
		AlreadyOpen:    added.AlreadyOpen,
		AlreadyApplied: alreadyApplied(added.AlreadyApplied),
	}
	for i, v := range added.Items {
		out.Items[i] = mcpserver.ListItem{
			ID: v.ID, Title: v.Title, Emoji: v.Emoji, Quantity: v.Quantity, Unit: v.Unit,
			Done: v.Status == const4listus.ListItemStatusDone,
		}
	}
	return out, failure(err)
}

// SetListItemsDone marks items as done or open.
func (a API) SetListItemsDone(ctx context.Context, requestID string, change mcpserver.ListItemsDone) (out mcpserver.MarkedListItems, err error) {
	req := sneatapi.MarkListItemsRequest{RequestID: requestID}
	req.ListRequest = listRequest(change.SpaceID, change.ListID)
	req.ItemIDs, req.IsDone = change.ItemIDs, change.Done
	marked, err := a.client.MarkListItems(ctx, req)
	if marked.Items != nil {
		out.Items = listItems(marked.Items)
	}
	out.AlreadyApplied = alreadyApplied(marked.AlreadyApplied)
	return out, failure(err)
}

// Events reads one page of the agenda.
func (a API) Events(ctx context.Context, query mcpserver.EventsQuery) (mcpserver.EventsPage, error) {
	page, err := a.client.Agenda(ctx, sneatapi.AgendaQuery(query))
	out := mcpserver.EventsPage{
		TimeZone: page.TimeZone, NextCursor: page.NextCursor,
		Events:     make([]mcpserver.Event, len(page.Events)),
		Unreadable: make([]mcpserver.UnreadableEvent, len(page.Unreadable)),
	}
	for i, v := range page.Events {
		out.Events[i] = mcpserver.Event{
			ID: v.EventID, SlotID: v.SlotID, Title: v.Title, Start: v.Start, End: v.End,
			AllDay: v.AllDay, Repeats: v.Repeats, Status: v.Status,
		}
	}
	for i, v := range page.Unreadable {
		out.Unreadable[i] = mcpserver.UnreadableEvent{ID: v.EventID, Title: v.Title, Reason: v.Reason}
	}
	return out, failure(err)
}

// slotID names the only slot of a new event.
const slotID = "s1"

// newHappening builds what create_happening accepts. The calendar stores the
// time on the clock and, beside it, the name of the zone. It does so for single
// and for weekly events.
func newHappening(event mcpserver.NewEvent) *dbo4calendarius.HappeningBrief {
	slot := &dbo4calendarius.HappeningSlot{}
	slot.TimeZone = event.TimeZone
	slot.Start = dateTime(event.Start)
	slot.End = dateTime(event.End)
	happeningType := dbo4calendarius.HappeningTypeSingle
	slot.Repeats = dbo4calendarius.RepeatPeriodOnce
	if len(event.WeeklyOn) > 0 {
		happeningType = dbo4calendarius.HappeningTypeRecurring
		slot.Repeats = dbo4calendarius.RepeatPeriodWeekly
		slot.Weekdays = event.WeeklyOn
		slot.End.Date = "" // each occurrence ends on its own day
	} else if slot.End.Date == slot.Start.Date {
		slot.End.Date = "" // as the app stores it
	}
	return &dbo4calendarius.HappeningBrief{HappeningBase: dbo4calendarius.HappeningBase{
		Type:   happeningType,
		Status: dbo4calendarius.HappeningStatusActive,
		Title:  event.Title,
		Slots:  map[string]*dbo4calendarius.HappeningSlot{slotID: slot},
	}}
}

func dateTime(t time.Time) dbo4calendarius.DateTime {
	return dbo4calendarius.DateTime{Date: t.Format(time.DateOnly), Time: t.Format("15:04")}
}

// CreateEvent creates an event.
func (a API) CreateEvent(ctx context.Context, requestID string, event mcpserver.NewEvent) (out mcpserver.CreatedEvent, err error) {
	created, err := a.client.AddEvent(ctx, sneatapi.AddEventRequest{
		RequestID: requestID,
		CreateHappeningRequest: dto4calendarius.CreateHappeningRequest{
			SpaceRequest: spaceRequest(event.SpaceID), Happening: newHappening(event),
		},
	})
	if err != nil {
		return out, failure(err)
	}
	out.ID, out.AlreadyApplied = created.ID, alreadyApplied(created.AlreadyApplied)
	if out.ID == "" {
		if out.ID = firstResult(created.AlreadyApplied); out.ID == "" {
			return out, badAnswer("the answer names no event")
		}
		out.Removed = true
		return out, nil
	}
	out.Title = created.Dbo.Title
	if slot := created.Dbo.Slots[slotID]; slot != nil {
		out.Start, out.End, out.TimeZone, out.WeeklyOn = storedStart(slot), storedEnd(slot), slot.TimeZone, slot.Weekdays
	}
	return out, nil
}

func storedStart(slot *dbo4calendarius.HappeningSlot) string {
	return slot.Start.Date + "T" + slot.Start.Time
}

// storedEnd returns the end as the calendar reads it. An end without a date is
// on the day of the start, or on the next day if its time is earlier.
func storedEnd(slot *dbo4calendarius.HappeningSlot) string {
	date := slot.End.Date
	if date == "" {
		date = slot.Start.Date
		if day, err := time.Parse(time.DateOnly, date); err == nil && slot.End.Time < slot.Start.Time {
			date = day.AddDate(0, 0, 1).Format(time.DateOnly)
		}
	}
	return date + "T" + slot.End.Time
}

// Assets reads one page of the assets of a Space.
func (a API) Assets(ctx context.Context, spaceID, cursor string) (mcpserver.AssetsPage, error) {
	page, err := a.client.Assets(ctx, spaceID, cursor)
	out := mcpserver.AssetsPage{Assets: []mcpserver.Asset{}, NextCursor: page.NextCursor}
	for _, v := range page.Assets {
		if v.Asset != nil {
			out.Assets = append(out.Assets, asset(v))
		}
	}
	return out, failure(err)
}

// Asset reads one asset.
func (a API) Asset(ctx context.Context, spaceID, assetID string) (out mcpserver.Asset, err error) {
	answer, err := a.client.Asset(ctx, spaceID, assetID)
	if err != nil {
		return out, failure(err)
	}
	if answer.Asset == nil {
		return out, badAnswer("the answer holds no asset")
	}
	return asset(answer), nil
}

// CreateAsset adds an asset.
func (a API) CreateAsset(ctx context.Context, requestID, spaceID string, fields mcpserver.AssetFields) (mcpserver.SavedAsset, error) {
	return saved(a.client.CreateAsset(ctx, sneatapi.CreateAssetRequest{
		SpaceID: spaceID, RequestID: requestID, AssetFields: sneatapi.AssetFields(fields),
	}))
}

// PatchAsset changes the given fields of an asset.
func (a API) PatchAsset(ctx context.Context, requestID string, patch mcpserver.AssetPatch) (mcpserver.SavedAsset, error) {
	return saved(a.client.PatchAsset(ctx, sneatapi.PatchAssetRequest{
		SpaceID: patch.SpaceID, AssetID: patch.AssetID, Revision: patch.Revision, RequestID: requestID,
		AssetFields: sneatapi.AssetFields(patch.AssetFields),
	}))
}

// GitHubSavingStatus reads a Space's GitHub saving status. It names no record,
// so any 404 means an older server without this endpoint.
func (a API) GitHubSavingStatus(ctx context.Context, spaceID string) (out mcpserver.GitHubSavingStatus, err error) {
	status, err := a.client.RepoSaving(ctx, spaceID)
	if err != nil {
		kind := kindOf(err)
		if kind == mcpserver.KindNotFound {
			kind = mcpserver.KindNotOffered
		}
		_, notSent := errors.AsType[*sneatapi.TokenError](err)
		return out, &mcpserver.APIError{Kind: kind, NotSent: notSent, Err: err}
	}
	if status.State == "" {
		return out, badAnswer("the answer has no state")
	}
	out = mcpserver.GitHubSavingStatus{
		State:         status.State,
		CanManage:     status.CanManage,
		LastSavedAt:   status.LastSavedAt,
		LastCommitURL: status.LastCommitURL,
		Waiting:       status.Waiting,
		Reason:        status.Reason,
	}
	if status.Repository != nil {
		out.Repository = &mcpserver.GitHubSavingRepository{
			FullName: status.Repository.FullName,
			URL:      status.Repository.URL,
		}
	}
	return out, nil
}

func saved(answer sneatapi.AssetAnswer, err error) (out mcpserver.SavedAsset, _ error) {
	if err != nil {
		return out, failure(err)
	}
	out.AlreadyApplied = alreadyApplied(answer.AlreadyApplied)
	if answer.Asset != nil {
		out.Asset = new(asset(answer))
		return out, nil
	}
	if firstResult(answer.AlreadyApplied) == "" {
		return out, badAnswer("the answer holds no asset")
	}
	out.Removed = true
	return out, nil
}

func asset(v sneatapi.AssetAnswer) mcpserver.Asset {
	covers := v.Asset.Extra.CoversAssetID
	if covers == "" {
		covers = v.Asset.Extra.InsuredAssetID // the older name of the same link
	}
	return mcpserver.Asset{
		ID: v.ID, Name: v.Asset.Name, Description: v.Asset.Description,
		Category: v.Asset.Category, Type: v.Asset.Type, Status: v.Asset.Status, Condition: v.Asset.Condition,
		Location: v.Asset.Location, Notes: v.Asset.Notes,
		DateOfPurchase: v.Asset.DateOfPurchase, DateInsuredTill: v.Asset.DateInsuredTill, DateCertifiedTill: v.Asset.DateCertifiedTill,
		ExpiresOn: v.Asset.Extra.ExpiresOn, CoversAssetID: covers, Revision: v.Revision,
	}
}

func alreadyApplied(v *sneatapi.AlreadyApplied) (out mcpserver.AlreadyApplied) {
	if v != nil {
		out.At = v.AppliedAt
	}
	return
}

func firstResult(v *sneatapi.AlreadyApplied) string {
	if v == nil || len(v.ResultIDs) == 0 {
		return ""
	}
	return v.ResultIDs[0]
}
