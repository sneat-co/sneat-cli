package mcpapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-core-modules/spaceus/facade4spaceus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/sneat-go-core/models/dbmodels"
)

type requestedTool struct {
	Name      string `json:"name"`
	Arguments struct {
		SpaceID string `json:"space_id"`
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
		Method string        `json:"method"`
		Params requestedTool `json:"params"`
	}
	if json.Unmarshal(data, &rpc) != nil || rpc.Method != "tools/call" {
		return requestedTool{}, nil
	}
	return rpc.Params, nil
}

type grantedAccess struct {
	general map[string]string
	debtus  map[string]string
}

func (c Config) permissions(grant Grant) grantedAccess {
	write := slices.Contains(strings.Fields(grant.Scope), writeScope)
	out := grantedAccess{general: map[string]string{}, debtus: map[string]string{}}
	for id, access := range grant.Spaces {
		if access == "read" || access == "write" && write {
			out.general[id] = access
		}
	}
	if c.RegisterDebtus != nil {
		for id, access := range grant.Debtus {
			if access == "read" || access == "write" && write {
				out.debtus[id] = access
			}
		}
	}
	return out
}

func (p grantedAccess) allows(name, id string) bool {
	switch name {
	case "debtus_balance", "debtus_history", "debtus_contacts":
		return p.debtus[id] != ""
	case "debtus_draft", "debtus_review", "debtus_confirm":
		return p.debtus[id] == "write"
	case "lists_list", "list_get", "events_list", "assets_list", "asset_get":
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
	ids := make([]string, 0, len(p.general)+len(p.debtus))
	for id := range p.general {
		ids = append(ids, id)
	}
	for id := range p.debtus {
		if p.general[id] == "" {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func (c Config) selectSpaces(ctx context.Context, owner string, p grantedAccess, in requestedTool) ([]Space, error) {
	lookup := c.Space
	if lookup == nil {
		lookup = currentSpace
	}
	ids := p.selected(in)
	spaces := make([]Space, 0, len(ids))
	for _, id := range ids {
		space, err := lookup(ctx, owner, id)
		if errors.Is(err, errInvalid) {
			continue
		}
		if err != nil {
			return nil, err
		}
		space.Access, space.Debtus = p.general[id], p.debtus[id]
		if space.Access == "" {
			space.Access = "none"
		}
		spaces = append(spaces, space)
	}
	return spaces, nil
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
	space := Space{ID: id, Type: string(entry.Data.Type), Title: entry.Data.Title}
	if zone := entry.Data.Timezone; zone != nil {
		space.TimeZone = zone.Iana
	}
	return space, nil
}
