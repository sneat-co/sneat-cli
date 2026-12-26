package sneatapi

import (
	"net/url"
	"strconv"
)

// pageLimit is the largest page that the API returns.
const pageLimit = 100

// AlreadyApplied is part of the answer to a request that had been applied
// before, under the same request ID.
type AlreadyApplied struct {
	AppliedAt string `json:"appliedAt"`
	// ResultIDs are the items, events or assets that the first request added
	// or changed. Some may have been removed since.
	ResultIDs []string `json:"resultIDs"`
}

// pageQuery adds the page to the parameters of a call.
func pageQuery(q url.Values, cursor string) string {
	q.Set("limit", strconv.Itoa(pageLimit))
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	return q.Encode()
}
