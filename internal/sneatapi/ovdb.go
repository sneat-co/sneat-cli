package sneatapi

import (
	"context"
	"net/http"
	"net/url"
)

// RepoSavingRepository is the GitHub repository connected to a Space.
type RepoSavingRepository struct {
	FullName string `json:"fullName"`
	URL      string `json:"url"`
}

// RepoSavingStatus is the answer to GET ovdb/repo_saving.
type RepoSavingStatus struct {
	State         string                `json:"state"`
	CanManage     bool                  `json:"canManage"`
	Repository    *RepoSavingRepository `json:"repository,omitempty"`
	LastSavedAt   string                `json:"lastSavedAt,omitempty"`
	LastCommitURL string                `json:"lastCommitURL,omitempty"`
	Waiting       bool                  `json:"waiting"`
	Reason        string                `json:"reason,omitempty"`
}

// RepoSaving GETs ovdb/repo_saving for a Space.
func (c *Client) RepoSaving(ctx context.Context, spaceID string) (out RepoSavingStatus, err error) {
	err = c.do(ctx, http.MethodGet, "ovdb/repo_saving?"+url.Values{"spaceID": {spaceID}}.Encode(), nil, &out)
	return
}
