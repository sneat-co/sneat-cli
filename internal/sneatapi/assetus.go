package sneatapi

import (
	"context"
	"net/http"
	"net/url"
)

// AssetFields are the fields of an asset that a client may set. A nil field is
// not sent. An empty text clears an optional field.
type AssetFields struct {
	Name              *string `json:"name,omitempty"`
	Category          *string `json:"category,omitempty"`
	Type              *string `json:"type,omitempty"`
	Condition         *string `json:"condition,omitempty"`
	Description       *string `json:"description,omitempty"`
	Location          *string `json:"location,omitempty"`
	Notes             *string `json:"notes,omitempty"`
	DateOfPurchase    *string `json:"dateOfPurchase,omitempty"`
	DateInsuredTill   *string `json:"dateInsuredTill,omitempty"`
	DateCertifiedTill *string `json:"dateCertifiedTill,omitempty"`
}

// CreateAssetRequest is the body of assetus/create_asset.
type CreateAssetRequest struct {
	SpaceID   string `json:"spaceID"`
	RequestID string `json:"requestID,omitempty"`
	AssetFields
}

// PatchAssetRequest is the body of assetus/patch_asset.
type PatchAssetRequest struct {
	SpaceID string `json:"spaceID"`
	AssetID string `json:"assetID"`
	// Revision is the one the change is based on. An old one gets 409.
	Revision  string `json:"revision"`
	RequestID string `json:"requestID,omitempty"`
	AssetFields
}

// AssetRecord is the part of a stored asset that this client reads.
type AssetRecord struct {
	Name              string `json:"name"`
	Description       string `json:"description"`
	Category          string `json:"category"`
	Type              string `json:"type"`
	Status            string `json:"status"`
	Condition         string `json:"condition"`
	Location          string `json:"location"`
	Notes             string `json:"notes"`
	DateOfPurchase    string `json:"dateOfPurchase"`
	DateInsuredTill   string `json:"dateInsuredTill"`
	DateCertifiedTill string `json:"dateCertifiedTill"`
	// Extra is filled for documents, such as an insurance policy.
	Extra struct {
		ExpiresOn      string `json:"expiresOn"`
		CoversAssetID  string `json:"coversAssetID"`
		InsuredAssetID string `json:"insuredAssetID"`
	} `json:"extra"`
}

// AssetAnswer is one asset. After a repeated change Asset is nil if the asset
// was removed since.
type AssetAnswer struct {
	ID             string          `json:"id"`
	Asset          *AssetRecord    `json:"asset"`
	Revision       string          `json:"revision"`
	AlreadyApplied *AlreadyApplied `json:"alreadyApplied"`
}

// AssetsPage is one page of the assets of a Space.
type AssetsPage struct {
	Assets     []AssetAnswer `json:"assets"`
	NextCursor string        `json:"nextCursor"`
}

// Assets GETs one page of assetus/assets.
func (c *Client) Assets(ctx context.Context, spaceID, cursor string) (out AssetsPage, err error) {
	err = c.do(ctx, http.MethodGet, "assetus/assets?"+pageQuery(url.Values{"spaceID": {spaceID}}, cursor), nil, &out)
	return
}

// Asset GETs assetus/asset.
func (c *Client) Asset(ctx context.Context, spaceID, assetID string) (out AssetAnswer, err error) {
	err = c.do(ctx, http.MethodGet, "assetus/asset?"+url.Values{"spaceID": {spaceID}, "assetID": {assetID}}.Encode(), nil, &out)
	return
}

// CreateAsset POSTs assetus/create_asset.
func (c *Client) CreateAsset(ctx context.Context, req CreateAssetRequest) (out AssetAnswer, err error) {
	err = c.do(ctx, http.MethodPost, "assetus/create_asset", req, &out)
	return
}

// PatchAsset POSTs assetus/patch_asset, which changes only the fields sent.
func (c *Client) PatchAsset(ctx context.Context, req PatchAssetRequest) (out AssetAnswer, err error) {
	err = c.do(ctx, http.MethodPost, "assetus/patch_asset", req, &out)
	return
}
