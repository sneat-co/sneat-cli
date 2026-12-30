package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxItems is how many records one call may change.
const maxItems = 100

// forChanges is in the description of every tool that changes something. An
// assistant that gave up waiting has no result to read this from.
const forChanges = " One call takes at most 7 KB of text. If the call ends without an answer, check for the change on the original connection, in the same Space and on the same target. Repeat only if the change is absent, with the original input."

// SpaceTargetHint keeps the tool descriptions consistent with the server instructions.
const SpaceTargetHint = " Reuse the authorized space_id from this conversation and connection. Follow the explicit destination, the verified Space of a referenced item or draft, the conversational switch for new operations, then the configured default_space_id (including Personal). Use a sole eligible Family Space if no default was configured. Discover once with spaces_list if unresolved. Ask if the choice conflicts with the referenced item or draft, is ambiguous, or is unavailable or denied."

type spaceInput struct {
	SpaceID string `json:"space_id" jsonschema:"Exact authorized Space ID known in this conversation and connection. Discover with spaces_list if unresolved."`
}

type listGetInput struct {
	SpaceID string `json:"space_id" jsonschema:"exact authorized Space ID for this list in the current connection"`
	ListID  string `json:"list_id" jsonschema:"from lists_list"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"next_cursor of the page before"`
}

type listItemsAddInput struct {
	OperationID string        `json:"operation_id,omitempty" jsonschema:"Generate a fresh lowercase UUID for each new action. Reuse it for retries of that same action only."`
	SpaceID     string        `json:"space_id" jsonschema:"exact authorized Space ID for this list in the current connection"`
	ListID      string        `json:"list_id" jsonschema:"from lists_list"`
	Items       []NewListItem `json:"items" jsonschema:"at most 100"`
}

type listItemsSetDoneInput struct {
	OperationID string   `json:"operation_id,omitempty" jsonschema:"Generate a fresh lowercase UUID for each new action. Reuse it for retries of that same action only."`
	SpaceID     string   `json:"space_id" jsonschema:"exact authorized Space ID for this list in the current connection"`
	ListID      string   `json:"list_id" jsonschema:"from lists_list"`
	ItemIDs     []string `json:"item_ids" jsonschema:"item_id values from list_get, at most 100"`
	Done        bool     `json:"done" jsonschema:"true marks them done, false opens them again"`
}

type assetsListInput struct {
	SpaceID string `json:"space_id" jsonschema:"Exact authorized Space ID known in this conversation and connection. Discover with spaces_list if unresolved."`
	Cursor  string `json:"cursor,omitempty" jsonschema:"next_cursor of the page before"`
}

type assetGetInput struct {
	SpaceID string `json:"space_id" jsonschema:"exact authorized Space ID for this asset in the current connection"`
	AssetID string `json:"asset_id" jsonschema:"from assets_list"`
}

type assetSaveInput struct {
	OperationID string `json:"operation_id,omitempty" jsonschema:"Generate a fresh lowercase UUID for each new action. Reuse it for retries of that same action only."`
	SpaceID     string `json:"space_id" jsonschema:"exact authorized Space ID for the asset or the selected creation destination in the current connection"`
	AssetID     string `json:"asset_id,omitempty" jsonschema:"the asset to change. Leave it out to add a new one"`
	Revision    string `json:"revision,omitempty" jsonschema:"from asset_get, needed to change an asset"`
	AssetFields
}

type spacesListOutput struct {
	DefaultSpaceID          string  `json:"default_space_id,omitempty" jsonschema:"The default for operations without an explicit destination, verified item or draft Space, or conversational preference. Check the required permission in that Space."`
	DefaultSpaceUnavailable bool    `json:"default_space_unavailable,omitempty" jsonschema:"The saved default is no longer available. Ask which Space to use only when the request relies on that default."`
	Spaces                  []Space `json:"spaces"`
}

type listsListOutput struct {
	Lists []List `json:"lists"`
}

type listItemsAddOutput struct {
	AddedListItems
	OtherAmounts []otherAmount `json:"other_amounts,omitempty" jsonschema:"items whose amount on the list is not the one you sent"`
	Note         string        `json:"note,omitempty" jsonschema:"tell the person this"`
	Link         string        `json:"link,omitempty" jsonschema:"the list in the Sneat App"`
}

// otherAmount is an item that was on the list and kept its amount.
type otherAmount struct {
	ItemID       string  `json:"item_id"`
	SentQuantity float64 `json:"sent_quantity"`
	SentUnit     string  `json:"sent_unit,omitempty"`
	Quantity     float64 `json:"quantity" jsonschema:"the quantity on the list. 0 if there is none"`
	Unit         string  `json:"unit,omitempty" jsonschema:"the unit on the list"`
}

type listItemsSetDoneOutput struct {
	Items    []ListItem `json:"items" jsonschema:"the items as they are on the list now"`
	NotFound []string   `json:"not_found,omitempty" jsonschema:"the item_ids that are not on the list now"`
	Note     string     `json:"note,omitempty" jsonschema:"tell the person this"`
	AlreadyApplied
	Link string `json:"link,omitempty" jsonschema:"the list in the Sneat App"`
}

type eventCreateOutput struct {
	CreatedEvent
	Link            string                       `json:"link,omitempty" jsonschema:"the event in the Sneat App"`
	Access          string                       `json:"access,omitempty" jsonschema:"Hosted permission for the event's Space."`
	SpaceTitle      string                       `json:"space_title,omitempty" jsonschema:"The event's Space name, written by a person."`
	SavedEventSetup *SavedEventSetupAvailability `json:"saved_event_setup,omitempty" jsonschema:"Which optional fields the event card can accept. Omitted if neither is available."`
}

// SavedEventSetupAvailability is the model-visible summary of available card fields.
type SavedEventSetupAvailability struct {
	Participants bool `json:"participants"`
	ExpectedCost bool `json:"expected_cost"`
}

// The hints say what a tool can do at worst. No tool reaches beyond Sneat.
var (
	no       = false
	yes      = true
	readOnly = mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no}
	// adds: the tool only adds records.
	adds = mcp.ToolAnnotations{DestructiveHint: &no, OpenWorldHint: &no}
	// changes: the tool replaces what was there. MCP calls everything that is
	// not purely additive destructive.
	changes           = mcp.ToolAnnotations{DestructiveHint: &yes, OpenWorldHint: &no}
	changesIdempotent = mcp.ToolAnnotations{DestructiveHint: &yes, IdempotentHint: true, OpenWorldHint: &no}
)

// addTools adds every tool to m and returns their names.
func (s *server) addTools(m *mcp.Server, spaceListGuidance string) map[string]bool {
	names := make(map[string]bool)
	add(m, s.hosted, names, "spaces_list", "List Spaces", readOnly,
		"Discover the Spaces and capabilities available to this connection. Use this when the target Space or required capability is unresolved, or the person asks to see their Spaces. Reuse an authorized exact space_id for later calls in this conversation and connection."+spaceListGuidance,
		s.spacesList)
	add(m, s.hosted, names, "lists_list", "List lists", readOnly,
		"Lists the lists of a Space, such as groceries, tasks, books and films."+SpaceTargetHint,
		s.listsList)
	add(m, s.hosted, names, "list_get", "Read a list", readOnly,
		"Reads a list, 100 items at a time. If the result has a next_cursor, the list goes on: call again to read the rest."+SpaceTargetHint,
		s.listGet)
	add(m, s.hosted, names, "list_items_add", "Add items to a list", adds,
		"Adds items to a list. An existing item is reopened if completed or named in already_open if already open. Reopening a priced item with a supplied quantity can change its quantity, and changing the unit clears its price. Omit quantity and unit to reopen using the stored amount. The other members of the Space see the items."+forChanges+SpaceTargetHint,
		s.listItemsAdd)
	add(m, s.hosted, names, "list_items_set_done", "Mark list items", changesIdempotent,
		"Marks items of a list as done, for example bought, or opens them again."+forChanges+SpaceTargetHint,
		s.listItemsSetDone)
	add(m, s.hosted, names, "events_list", "List events", readOnly,
		"Lists what is on in a Space from one date to another. For a general calendar request without dates, use one call with from set to today and to set to seven calendar days after today in the Space's calendar time zone. Use the user's exact date range when supplied. A repeating event appears once for each time it takes place. A cancelled one is included with the status cancelled."+SpaceTargetHint,
		s.eventsList)
	add(m, s.hosted, names, "event_create", "Create an event", adds,
		"Creates an event in the calendar of a Space, once or every week. The other members see it. Events without a time are not possible. If the person gave no end, ask, or use one hour and say so. There is no tool to cancel an event, so check the date, the time and the time zone first."+forChanges+SpaceTargetHint,
		s.eventCreate)
	add(m, s.hosted, names, "assets_list", "List assets", readOnly,
		"Lists what a Space owns, such as cars, homes, appliances and documents, with the dates when an insurance or a certificate ends. An insurance can also be a document of its own, with document_expires_on and covers_asset_id. Notes and descriptions come only from asset_get."+SpaceTargetHint,
		s.assetsList)
	add(m, s.hosted, names, "asset_get", "Read an asset", readOnly,
		"Reads one asset with its notes and its revision, which asset_save needs."+SpaceTargetHint,
		s.assetGet)
	add(m, s.hosted, names, "asset_save", "Save an asset", changes,
		"Adds an asset, or changes one. To add, leave out asset_id and give at least name and category. To change, first call asset_get, then give asset_id, its revision and only the fields to change. An empty text clears an optional field."+forChanges+SpaceTargetHint,
		s.assetSave)
	add(m, s.hosted, names, "space_github_status", "Check GitHub saving status", readOnly,
		spaceGitHubStatusDescription,
		s.spaceGitHubStatus)
	return names
}

func add[In, Out any](
	m *mcp.Server, hosted bool, names map[string]bool, name, title string, hints mcp.ToolAnnotations, description string,
	call func(context.Context, In) (Out, error),
) {
	names[name] = true
	schema := inputSchema[In]()
	if op := schema.Properties["operation_id"]; op != nil {
		if hosted {
			op.Pattern = "^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"
			schema.Required = append(schema.Required, "operation_id")
		} else {
			delete(schema.Properties, "operation_id")
		}
	}
	meta := viewMetadata(name)
	if hosted {
		if meta == nil {
			meta = mcp.Meta{}
		}
		scopes := []string{"sneat:spaces:read"}
		if !hints.ReadOnlyHint {
			scopes = append(scopes, "sneat:spaces:write")
		}
		meta["securitySchemes"] = []map[string]any{{"type": "oauth2", "scopes": scopes}}
	}
	mcp.AddTool(m, &mcp.Tool{
		Name: name, Title: title, Description: description, Annotations: &hints, Meta: meta,
		InputSchema: schema, OutputSchema: schemaOf[Out](),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		out, err := call(ctx, in)
		return nil, out, err
	})
}

// schemaOf infers the schema of T. A Go slice can be nil, but the tools never
// take or return null for a list.
func schemaOf[T any]() *jsonschema.Schema {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		panic(err) // a type in this package has no schema: any test finds it
	}
	for _, property := range schema.Properties {
		if slices.Contains(property.Types, "array") {
			property.Type, property.Types = "array", nil
		}
	}
	return schema
}

// inputSchema adds what Go types cannot say.
func inputSchema[T any]() *jsonschema.Schema {
	schema := schemaOf[T]()
	for name, property := range schema.Properties {
		if property.Type == "array" {
			property.MinItems, property.MaxItems = new(1), new(maxItems)
		}
		if property.Type == "string" && slices.Contains(schema.Required, name) {
			property.MinLength = new(1)
		}
	}
	if days := schema.Properties["repeats_weekly_on"]; days != nil {
		days.UniqueItems = true
		days.Items.Enum = []any{"mo", "tu", "we", "th", "fr", "sa", "su"}
	}
	return schema
}

// PrioritizeSpaces returns a stable, type-based order for consent and discovery.
// Titles are untrusted. Only a single available family is a safe default.
func PrioritizeSpaces(spaces []Space) ([]Space, string) {
	ordered := append([]Space{}, spaces...)
	rank := func(s Space) int {
		switch s.Type {
		case "family":
			return 0
		case "personal", "private":
			return 1
		default:
			return 2
		}
	}
	slices.SortStableFunc(ordered, func(a, b Space) int { return rank(a) - rank(b) })
	if len(ordered) > 0 && ordered[0].Type == "family" && (len(ordered) == 1 || ordered[1].Type != "family") {
		return ordered, ordered[0].ID
	}
	return ordered, ""
}

func (s *server) spacesList(ctx context.Context, _ struct{}) (out spacesListOutput, err error) {
	out.Spaces, err = read(ctx, s, onRecord, s.api.Spaces)
	out.Spaces, out.DefaultSpaceID = PrioritizeSpaces(out.Spaces)
	s.rememberSpaces(out.Spaces)
	var general []Space
	for i := range out.Spaces {
		permissions := s.spaces[out.Spaces[i].ID]
		out.Spaces[i].Access = permissions.Access
		out.Spaces[i].Debtus = permissions.Debtus
		out.Spaces[i].Contacts = permissions.Contacts
		out.Spaces[i].Calendar = permissions.Calendar
		out.Spaces[i].Budget = permissions.Budget
		if permissions.Access == "read" || permissions.Access == "write" {
			general = append(general, out.Spaces[i])
		}
		out.Spaces[i].Link = s.link(out.Spaces[i].ID)
	}
	if s.hosted {
		switch {
		case s.defaultSpaceID == "":
			_, out.DefaultSpaceID = PrioritizeSpaces(general)
		case slices.ContainsFunc(general, func(space Space) bool { return space.ID == s.defaultSpaceID }):
			out.DefaultSpaceID = s.defaultSpaceID
		default:
			out.DefaultSpaceID = ""
			out.DefaultSpaceUnavailable = true
		}
	}
	return
}

func (s *server) listsList(ctx context.Context, in spaceInput) (out listsListOutput, err error) {
	out.Lists, err = read(ctx, s, onRecord, func(ctx context.Context) ([]List, error) {
		return s.api.Lists(ctx, in.SpaceID)
	})
	for i := range out.Lists {
		out.Lists[i].Link = s.listLink(in.SpaceID, out.Lists[i].ID)
	}
	return
}

func (s *server) listGet(ctx context.Context, in listGetInput) (out ListPage, err error) {
	out, err = read(ctx, s, onPage, func(ctx context.Context) (ListPage, error) {
		return s.api.List(ctx, in.SpaceID, in.ListID, in.Cursor)
	})
	out.Link = s.listLink(in.SpaceID, in.ListID)
	return
}

func (s *server) listItemsAdd(ctx context.Context, in listItemsAddInput) (out listItemsAddOutput, err error) {
	for i := range in.Items {
		item := &in.Items[i]
		item.Title, item.Unit = strings.TrimSpace(item.Title), strings.TrimSpace(item.Unit)
		switch {
		case item.Title == "":
			return out, invalid("Item %d has no title.", i+1)
		case item.Quantity < 0:
			return out, invalid("Item %d has a negative quantity.", i+1)
		case item.Unit != "" && item.Quantity == 0:
			return out, invalid("Item %d has a unit but no quantity.", i+1)
		}
	}
	out.AddedListItems, err = change(ctx, s, "list_items_add", in, onItems, func(ctx context.Context, requestID string) (AddedListItems, error) {
		return s.api.AddListItems(ctx, s.operationID(requestID, in.OperationID), NewListItems{SpaceID: in.SpaceID, ListID: in.ListID, Items: in.Items})
	})
	if err != nil {
		return out, err
	}
	out.compare(in.Items)
	out.Link = s.listLink(in.SpaceID, in.ListID)
	return
}

// compare looks for differences between the items sent and the items on the
// list. The first answer has one item for each one sent, in the same order. A
// later one has only those that are still there.
func (out *listItemsAddOutput) compare(sent []NewListItem) {
	if len(out.Items) != len(sent) {
		out.Note = fmt.Sprintf("The items were added. The list shows %d of the %d now. Do not add the others again without asking the person.", len(out.Items), len(sent))
		return
	}
	for i, stored := range out.Items {
		if v := sent[i]; v.Quantity != 0 && (v.Quantity != stored.Quantity || v.Unit != stored.Unit) {
			out.OtherAmounts = append(out.OtherAmounts, otherAmount{
				ItemID: stored.ID, SentQuantity: v.Quantity, SentUnit: v.Unit, Quantity: stored.Quantity, Unit: stored.Unit,
			})
		}
	}
	if len(out.OtherAmounts) > 0 {
		out.Note = "The amounts sent for the items in other_amounts were not saved. These items were on the list already and kept their amounts."
	}
}

func (s *server) listItemsSetDone(ctx context.Context, in listItemsSetDoneInput) (out listItemsSetDoneOutput, err error) {
	if slices.Contains(in.ItemIDs, "") {
		return out, invalid("An item_id is empty.")
	}
	marked, err := change(ctx, s, "list_items_set_done", in, onItems, func(ctx context.Context, requestID string) (MarkedListItems, error) {
		return s.api.SetListItemsDone(ctx, s.operationID(requestID, in.OperationID), ListItemsDone{SpaceID: in.SpaceID, ListID: in.ListID, ItemIDs: in.ItemIDs, Done: in.Done})
	})
	out = listItemsSetDoneOutput{
		Items: append([]ListItem{}, marked.Items...), AlreadyApplied: marked.AlreadyApplied,
		Link: s.listLink(in.SpaceID, in.ListID),
	}
	if marked.Items == nil {
		return out, err
	}
	for _, id := range in.ItemIDs {
		if !slices.ContainsFunc(marked.Items, func(item ListItem) bool { return item.ID == id }) {
			out.NotFound = append(out.NotFound, id)
		}
	}
	if len(out.NotFound) > 0 {
		out.Note = "The items in not_found are not on this list, so they were not marked."
		if out.At != "" {
			out.Note = "This change had been made before. The items in not_found are not on the list now. They may have been marked and then removed."
		}
	}
	return out, err
}

func (s *server) eventsList(ctx context.Context, in eventsListInput) (out EventsPage, err error) {
	query, err := in.query()
	if err != nil {
		return out, err
	}
	out, err = read(ctx, s, onPage, func(ctx context.Context) (EventsPage, error) {
		return s.api.Events(ctx, query)
	})
	if f, ok := err.(*failure); ok && f.kind == KindInvalid && in.TimeZone == "" {
		f.text += " This Space may have no time zone of its own, so give a time_zone."
	}
	space := s.spaces[in.SpaceID]
	out.Access, out.SpaceTitle = space.Access, space.Title
	out.HappeningEditor = space.Calendar == "write"
	for i := range out.Events {
		out.Events[i].Link = s.link(in.SpaceID, "happening", out.Events[i].ID)
	}
	return
}

func (s *server) eventCreate(ctx context.Context, in eventCreateInput) (out eventCreateOutput, err error) {
	event, err := in.event()
	if err != nil {
		return out, err
	}
	created, err := change(ctx, s, "event_create", in, onEvent, func(ctx context.Context, requestID string) (CreatedEvent, error) {
		return s.api.CreateEvent(ctx, s.operationID(requestID, in.OperationID), event)
	})
	out.CreatedEvent = created
	space := s.spaces[in.SpaceID]
	out.Access, out.SpaceTitle = space.Access, space.Title
	if !created.Removed {
		out.Link = s.link(in.SpaceID, "happening", created.ID)
	}
	return
}

func (s *server) assetsList(ctx context.Context, in assetsListInput) (out AssetsPage, err error) {
	out, err = read(ctx, s, onPage, func(ctx context.Context) (AssetsPage, error) {
		return s.api.Assets(ctx, in.SpaceID, in.Cursor)
	})
	for i := range out.Assets {
		asset := &out.Assets[i]
		// Long texts would fill the assistant's memory. asset_get has them.
		asset.Description, asset.Notes, asset.Revision = "", "", ""
		asset.Link = s.link(in.SpaceID, "asset", asset.ID)
	}
	return
}

func (s *server) assetGet(ctx context.Context, in assetGetInput) (out Asset, err error) {
	out, err = read(ctx, s, onRecord, func(ctx context.Context) (Asset, error) {
		return s.api.Asset(ctx, in.SpaceID, in.AssetID)
	})
	out.Link = s.link(in.SpaceID, "asset", in.AssetID)
	return
}

func (s *server) assetSave(ctx context.Context, in assetSaveInput) (out SavedAsset, err error) {
	if err = in.check(); err != nil {
		return out, err
	}
	out, err = change(ctx, s, "asset_save", in, onAsset, func(ctx context.Context, requestID string) (SavedAsset, error) {
		if in.AssetID == "" {
			return s.api.CreateAsset(ctx, s.operationID(requestID, in.OperationID), in.SpaceID, in.AssetFields)
		}
		return s.api.PatchAsset(ctx, s.operationID(requestID, in.OperationID), AssetPatch{SpaceID: in.SpaceID, AssetID: in.AssetID, Revision: in.Revision, AssetFields: in.AssetFields})
	})
	if out.Asset != nil {
		out.Asset.Link = s.link(in.SpaceID, "asset", out.Asset.ID)
	}
	return
}

func (in assetSaveInput) check() error {
	given := func(field *string) bool { return field != nil && strings.TrimSpace(*field) != "" }
	for _, date := range []struct {
		name  string
		value *string
	}{
		{"date_of_purchase", in.DateOfPurchase}, {"date_insured_till", in.DateInsuredTill}, {"date_certified_till", in.DateCertifiedTill},
	} {
		if given(date.value) {
			if _, err := time.Parse(dateLayout, *date.value); err != nil {
				return invalid("%s must be a date like 2027-01-12.", date.name)
			}
		}
	}
	switch {
	case in.AssetID == "" && in.Revision != "":
		return invalid("There is a revision but no asset_id. To change an asset, give both. To add one, give neither.")
	case in.AssetID == "" && (!given(in.Name) || !given(in.Category)):
		return invalid("A new asset needs a name and a category.")
	case in.AssetID == "":
		return nil
	case in.Revision == "":
		return invalid("To change an asset, call asset_get first and send its revision.")
	case in.AssetFields == AssetFields{}:
		return invalid("There is no field to change.")
	case in.Name != nil && !given(in.Name), in.Category != nil && !given(in.Category):
		return invalid("The name and the category cannot be cleared.")
	}
	return nil
}

// HTTP clients can retry on another instance. The existing Space receipt
// checks actor, operation, input and UUID in the mutation transaction.
func (s *server) operationID(local, remote string) string {
	if s.hosted {
		return remote
	}
	return local
}
