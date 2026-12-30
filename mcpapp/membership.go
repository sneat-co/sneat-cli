package mcpapp

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-core-modules/spaceus/dbo4spaceus"
	"github.com/sneat-co/sneat-core-modules/spaceus/facade4spaceus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/sneat-go-core/models/dbmodels"
)

type requestedTool struct {
	Name      string         `json:"name"`
	Other     map[string]any `json:",embed"`
	Arguments struct {
		SpaceID string         `json:"space_id"`
		Other   map[string]any `json:",embed"`
	} `json:"arguments"`
}

// The bounded request is replayed to the MCP SDK, which still validates the
// envelope and tool schema. The Space ID is only a routing hint.
func toolCall(r *http.Request) (requestedTool, error) {
	if r.Method != http.MethodPost {
		return requestedTool{}, nil
	}
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return requestedTool{}, err
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	var rpc struct {
		Method string         `json:"method"`
		Params requestedTool  `json:"params"`
		Other  map[string]any `json:",embed"`
	}
	// Strict case matching and duplicate rejection at this boundary keep the
	// SDK's later decoding from changing the authorized method, tool or Space.
	if err := json.Unmarshal(data, &rpc); err != nil {
		return requestedTool{}, err
	}
	if hasAlias(rpc.Other, "method", "params") ||
		hasAlias(rpc.Params.Other, "name", "arguments") ||
		hasAlias(rpc.Params.Arguments.Other, "space_id") {
		return requestedTool{}, errInvalid
	}
	if rpc.Method != "tools/call" {
		return requestedTool{}, nil
	}
	return rpc.Params, nil
}

func hasAlias(other map[string]any, names ...string) bool {
	for key := range other {
		for _, name := range names {
			if strings.EqualFold(key, name) {
				return true
			}
		}
	}
	return false
}

type grantedAccess struct {
	general     map[string]string
	debtus      map[string]string
	contacts    map[string]string
	calendar    map[string]string
	budget      map[string]string
	savedEvents map[string]string
}

func (c Config) permissions(grant Grant) grantedAccess {
	write := slices.Contains(strings.Fields(grant.Scope), writeScope)
	p := grantedAccess{
		general:  accepted(grant.Spaces, true, write),
		debtus:   accepted(grant.Debtus, c.RegisterDebtus != nil, write && c.RegisterDebtus != nil),
		contacts: accepted(grant.Contacts, c.contactsReady(), write && c.contactsReady()),
		calendar: accepted(grant.Calendar, false, write && c.calendarReady()),
		budget:   accepted(grant.Budget, c.budgetReady(), false),
	}
	p.savedEvents = accepted(grant.Calendar, false, write && c.savedEventsReady())
	for space := range p.savedEvents {
		if p.general[space] != "write" {
			delete(p.savedEvents, space)
		}
	}
	return p
}

func accepted(choices map[string]string, read, write bool) map[string]string {
	levels := make(map[string]string, len(choices))
	for id, level := range choices {
		if allowsAccess(level, read, write) {
			levels[id] = level
		}
	}
	return levels
}

// DebtusToolAccess is the hosted routing contract for RegisterDebtus. It returns
// read or write for an authorized tool name and an empty string otherwise.
func DebtusToolAccess(name string) string {
	switch name {
	case "debtus_balance", "debtus_history", "debtus_contacts":
		return "read"
	case "debtus_draft", "debtus_review", "debtus_confirm":
		return "write"
	default:
		return ""
	}
}

// Registered hosted tools must specify their authorization domain here.
func (p grantedAccess) allows(name, id string) bool {
	if level := DebtusToolAccess(name); level != "" {
		return allowsAccess(p.debtus[id], level == "read", true)
	}
	switch name {
	case toolContactsSearch, toolContactOpen:
		return p.contacts[id] != ""
	case toolContactPreview, toolContactSave:
		return p.contacts[id] == "write"
	case toolHappeningOpen, toolHappeningPreview, toolHappeningSave:
		return p.calendar[id] == "write"
	case toolSavedEventOpen, toolSavedEventReview, toolSavedEventSave, toolSavedEventResult:
		return p.savedEvents[id] == "write"
	case toolBudgetSummary:
		return p.budget[id] == "read"
	case "events_list":
		return p.general[id] != "" || p.calendar[id] == "write"
	case "lists_list", "list_get", "assets_list", "asset_get", "space_github_status":
		return p.general[id] != ""
	case "list_items_add", "list_items_set_done", "event_create", "asset_save":
		return p.general[id] == "write"
	default:
		return false
	}
}

func (p grantedAccess) selected(in requestedTool) []string {
	id := in.Arguments.SpaceID
	if in.Name != "spaces_list" {
		if p.allows(in.Name, id) {
			return []string{id}
		}
		return nil
	}
	union := make(map[string]string)
	for _, set := range []map[string]string{p.general, p.debtus, p.contacts, p.calendar, p.budget} {
		maps.Copy(union, set)
	}
	return slices.Sorted(maps.Keys(union))
}

func (c Config) selectSpaces(ctx context.Context, owner string, p grantedAccess, in requestedTool) ([]Space, error) {
	ids := p.selected(in)
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > maxGrantedSpaces {
		return nil, errInvalid
	}
	lookup := c.SpacesByID
	if lookup == nil {
		switch {
		case c.Space != nil:
			// Preserve the established override for existing trusted hosts.
			lookup = c.lookupIndividually
		case len(ids) == 1:
			lookup = (Config{Space: currentSpace}).lookupIndividually
		default:
			lookup = currentSpaces
		}
	}
	found, err := lookup(ctx, owner, ids)
	if err != nil {
		return nil, err
	}
	spaces := make([]Space, 0, len(found))
	seen := make(map[string]bool, len(found))
	for _, space := range found {
		if _, ok := slices.BinarySearch(ids, space.ID); !ok || seen[space.ID] {
			return nil, errInvalid
		}
		seen[space.ID] = true
		space.Access, space.Debtus = p.general[space.ID], p.debtus[space.ID]
		space.Contacts, space.Calendar, space.Budget = p.contacts[space.ID], p.calendar[space.ID], p.budget[space.ID]
		if space.Access == "" {
			space.Access = "none"
		}
		spaces = append(spaces, space)
	}
	slices.SortFunc(spaces, func(a, b Space) int { return strings.Compare(a.ID, b.ID) })
	return spaces, nil
}

func (c Config) lookupIndividually(ctx context.Context, owner string, ids []string) ([]Space, error) {
	spaces := make([]Space, 0, len(ids))
	for _, id := range ids {
		space, err := c.Space(ctx, owner, id)
		if errors.Is(err, errInvalid) {
			continue
		}
		if err != nil {
			return nil, err
		}
		spaces = append(spaces, space)
	}
	return spaces, nil
}

func currentSpaces(ctx context.Context, owner string, ids []string) ([]Space, error) {
	db, err := facade.GetSneatDB(ctx)
	if err != nil {
		return nil, err
	}
	entries := make([]dbo4spaceus.SpaceEntry, 0, len(ids))
	records := make([]record.Record, 0, len(ids))
	for _, id := range ids {
		spaceID := coretypes.SpaceID(id)
		if coretypes.ValidateSpaceID(spaceID) == nil {
			entry := dbo4spaceus.NewSpaceEntry(spaceID)
			entries = append(entries, entry)
			records = append(records, entry.Record)
		}
	}
	if len(records) == 0 {
		return nil, nil
	}
	batchErr := db.GetMulti(ctx, records)
	missing := make(map[string]bool)
	spaces := make([]Space, 0, len(entries))
	for _, entry := range entries {
		if err = entry.Record.Error(); err != nil {
			return nil, err
		}
		if !entry.Record.Exists() {
			missing[entry.Key.String()] = true
			continue
		}
		if entry.Data.Status == dbmodels.StatusActive && slices.Contains(entry.Data.UserIDs, owner) {
			spaces = append(spaces, spaceView(entry))
		}
	}
	if batchErr != nil && !onlyMissingRecords(batchErr, missing) {
		return nil, batchErr
	}
	return spaces, nil
}

// Some drivers join keyed record errors into their batch result. An errors.Is
// check on the whole join can hide a second error. Check every branch and
// require batch misses to identify a row that was marked missing.
func onlyMissingRecords(err error, missing map[string]bool) bool {
	switch e := err.(type) {
	case dal.ErrNotFoundByKey:
		key := e.Key()
		return (missing == nil || key != nil && missing[key.String()]) && onlyMissingRecords(e.Cause(), nil)
	case interface{ Unwrap() []error }:
		parts := e.Unwrap()
		for _, part := range parts {
			if !onlyMissingRecords(part, missing) {
				return false
			}
		}
		return len(parts) != 0
	case interface{ Unwrap() error }:
		return onlyMissingRecords(e.Unwrap(), missing)
	default:
		return missing == nil && err == record.ErrRecordNotFound
	}
}

func currentSpace(ctx context.Context, owner, id string) (Space, error) {
	spaceID := coretypes.SpaceID(id)
	if coretypes.ValidateSpaceID(spaceID) != nil {
		return Space{}, errInvalid
	}
	entry, err := facade4spaceus.GetSpace(facade.NewContextWithUserID(ctx, owner), spaceID)
	if errors.Is(err, facade.ErrUnauthorized) || record.IsNotFound(err) {
		return Space{}, errInvalid
	}
	if err != nil {
		return Space{}, err
	}
	if !entry.Record.Exists() || entry.Data.Status != dbmodels.StatusActive {
		return Space{}, errInvalid
	}
	return spaceView(entry), nil
}

func spaceView(entry dbo4spaceus.SpaceEntry) Space {
	space := Space{ID: string(entry.ID), Type: string(entry.Data.Type), Title: entry.Data.Title}
	if zone := entry.Data.Timezone; zone != nil {
		space.TimeZone = zone.Iana
	}
	return space
}
