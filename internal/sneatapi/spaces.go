package sneatapi

import (
	"context"
	"net/http"
)

// MySpace is a Space that the signed-in user is a member of.
type MySpace struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	// Title is empty for a personal or family Space that was never named.
	Title string `json:"title"`
	// TimeZone is the IANA name of the Space's time zone, if it has one.
	TimeZone string `json:"timeZone"`
}

// MySpaces GETs spaces/my_spaces: the active Spaces of the signed-in user.
func (c *Client) MySpaces(ctx context.Context) ([]MySpace, error) {
	var out struct {
		Spaces []MySpace `json:"spaces"`
	}
	err := c.do(ctx, http.MethodGet, "spaces/my_spaces", nil, &out)
	return out.Spaces, err
}
