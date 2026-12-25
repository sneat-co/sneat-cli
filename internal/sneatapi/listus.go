package sneatapi

import (
	"context"
	"net/http"
	"net/url"

	"github.com/sneat-co/listus/backend/const4listus"
	"github.com/sneat-co/listus/backend/dto4listus"
)

func listusPath(p string) string {
	return sneataiPath(p)
}

// CreateListItems POSTs listus/list_items_create -- used for todo/to-buy
// item creation (⛔ HTTP only, never a direct Firestore write).
func (c *Client) CreateListItems(ctx context.Context, req dto4listus.CreateListItemsRequest) (dto4listus.CreateListItemResponse, error) {
	var out dto4listus.CreateListItemResponse
	err := c.do(ctx, http.MethodPost, listusPath("/v0/listus/list_items_create"), req, &out)
	return out, err
}

// SetListItemsIsDone POSTs listus/list_items_set_is_done -- used for todo
// complete/reopen (IsDone true/false is the same endpoint both ways, which
// is also how Undo of a completion is implemented: call it again with
// IsDone flipped).
func (c *Client) SetListItemsIsDone(ctx context.Context, req dto4listus.ListItemsSetIsDoneRequest) error {
	return c.do(ctx, http.MethodPost, listusPath("/v0/listus/list_items_set_is_done"), req, nil)
}

// DeleteListItems calls DELETE listus/list_items_delete.
func (c *Client) DeleteListItems(ctx context.Context, req dto4listus.ListItemIDsRequest) error {
	return c.do(ctx, http.MethodDelete, listusPath("/v0/listus/list_items_delete"), req, nil)
}

// ListBrief is one list of a Space.
type ListBrief struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Title      string `json:"title"`
	Emoji      string `json:"emoji"`
	ItemsCount int    `json:"itemsCount"`
}

// Lists GETs listus/lists: the lists of a Space.
func (c *Client) Lists(ctx context.Context, spaceID string) ([]ListBrief, error) {
	var out struct {
		Lists []ListBrief `json:"lists"`
	}
	err := c.do(ctx, http.MethodGet, "listus/lists?"+url.Values{"spaceID": {spaceID}}.Encode(), nil, &out)
	return out.Lists, err
}

// ListItem is one item of a ListPage.
type ListItem struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Emoji    string  `json:"emoji"`
	IsDone   bool    `json:"isDone"`
	Quantity float64 `json:"quantity"`
	Unit     string  `json:"unit"`
}

// ListPage is one page of a list, in list order.
type ListPage struct {
	ID         string     `json:"id"`
	Type       string     `json:"type"`
	Title      string     `json:"title"`
	Items      []ListItem `json:"items"`
	Total      int        `json:"total"`
	NextCursor string     `json:"nextCursor"`
}

// List GETs one page of listus/list.
func (c *Client) List(ctx context.Context, spaceID, listID, cursor string) (out ListPage, err error) {
	q := url.Values{"spaceID": {spaceID}, "listID": {listID}}
	err = c.do(ctx, http.MethodGet, "listus/list?"+pageQuery(q, cursor), nil, &out)
	return
}

// AddListItemsRequest is a CreateListItemsRequest that is safe to repeat.
type AddListItemsRequest struct {
	dto4listus.CreateListItemsRequest
	RequestID string `json:"requestID,omitempty"`
}

// AddListItemsResponse is the answer to AddListItems.
type AddListItemsResponse struct {
	Items []struct {
		ID       string                      `json:"id"`
		Title    string                      `json:"title"`
		Emoji    string                      `json:"emoji"`
		Status   const4listus.ListItemStatus `json:"status"`
		Quantity float64                     `json:"quantity"`
		Unit     string                      `json:"unit"`
	} `json:"items"`
	// AlreadyOpen are the IDs of the items that were open on the list before.
	AlreadyOpen    []string        `json:"alreadyOpen"`
	AlreadyApplied *AlreadyApplied `json:"alreadyApplied"`
}

// AddListItems POSTs listus/list_items_create with a request ID.
func (c *Client) AddListItems(ctx context.Context, req AddListItemsRequest) (out AddListItemsResponse, err error) {
	err = c.do(ctx, http.MethodPost, listusPath("/v0/listus/list_items_create"), req, &out)
	return
}

// MarkListItemsRequest is a ListItemsSetIsDoneRequest that is safe to repeat.
type MarkListItemsRequest struct {
	dto4listus.ListItemsSetIsDoneRequest
	RequestID string `json:"requestID,omitempty"`
}

// MarkListItemsResponse is the answer to MarkListItems. It is empty if the
// server answers without content.
type MarkListItemsResponse struct {
	// Items are the requested items that are on the list. Unknown IDs are
	// left out.
	Items          []ListItem      `json:"items"`
	AlreadyApplied *AlreadyApplied `json:"alreadyApplied"`
}

// MarkListItems POSTs listus/list_items_set_is_done with a request ID.
func (c *Client) MarkListItems(ctx context.Context, req MarkListItemsRequest) (out MarkListItemsResponse, err error) {
	err = c.do(ctx, http.MethodPost, listusPath("/v0/listus/list_items_set_is_done"), req, &out)
	return
}
