package convosetup

import (
	"context"
	"fmt"
	"sync"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/contactus/backend/dal4contactus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/trackus/backend/facade4trackus"
)

// ConfigureContactResolver binds Trackus's contact-resolution seam to Contactus.
//
// Trackus records a measurement against a CONTACT, not a user, so it fails with
// "trackus contact resolver is not configured" until this is bound. Each host
// owns this adapter, because neither extension may import the other's backend.
//
// The binding is a package-level global upstream, so this is deliberately
// idempotent and safe for every caller to invoke.
func ConfigureContactResolver() {
	once.Do(func() {
		facade4trackus.ConfigureContactResolver(contactusResolver{})
	})
}

var once sync.Once

// contactusResolver reads contact briefs off the Contactus space module.
type contactusResolver struct{}

func (contactusResolver) ContactIDByUser(ctx context.Context, tx dal.ReadTransaction, spaceID coretypes.SpaceID, userID string) (string, error) {
	entry := dal4contactus.NewContactusSpaceEntry(spaceID)
	if err := tx.Get(ctx, entry.Record); err != nil && !record.IsNotFound(err) {
		return "", fmt.Errorf("get contactus space: %w", err)
	}
	contactID, _ := entry.Data.GetContactBriefByUserID(userID)
	return contactID, nil
}

func (contactusResolver) HasContact(ctx context.Context, tx dal.ReadTransaction, spaceID coretypes.SpaceID, contactID string) (bool, error) {
	entry := dal4contactus.NewContactusSpaceEntry(spaceID)
	if err := tx.Get(ctx, entry.Record); err != nil && !record.IsNotFound(err) {
		return false, fmt.Errorf("get contactus space: %w", err)
	}
	_, ok := entry.Data.Contacts[contactID]
	return ok, nil
}

func (contactusResolver) ContactBriefs(ctx context.Context, db dal.ReadSession, spaceID coretypes.SpaceID) (map[string]facade4trackus.ContactBrief, error) {
	entry := dal4contactus.NewContactusSpaceEntry(spaceID)
	if err := db.Get(ctx, entry.Record); err != nil {
		return nil, fmt.Errorf("get contactus space: %w", err)
	}
	briefs := make(map[string]facade4trackus.ContactBrief, len(entry.Data.Contacts))
	for contactID, brief := range entry.Data.Contacts {
		if brief == nil {
			continue
		}
		// GetTitle, not the raw Title field: a contact created from structured
		// names carries an empty Title and its name lives in Names, so reading the
		// field directly reports a blank name for exactly those contacts.
		briefs[contactID] = facade4trackus.ContactBrief{UserID: brief.UserID, Title: brief.GetTitle()}
	}
	return briefs, nil
}
