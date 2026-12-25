package convosetup

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/contactus/backend/convodev4contactus"
	"github.com/sneat-co/contactus/backend/dal4contactus"
	"github.com/sneat-co/contactus/backend/dbo4contactus"
	"github.com/sneat-co/sneat-core-modules/spaceus/dto4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/contactus/contactusmodels/briefs4contactus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
	"github.com/sneat-co/trackus/backend/dbo4trackus"
	"github.com/sneat-co/trackus/backend/dto4trackus"
	"github.com/sneat-co/trackus/backend/facade4trackus"
	"github.com/strongo/strongoapp/person"
)

const (
	testSpaceID = coretypes.SpaceID("space1")
	testUserID  = "user1"
)

// The resolver must find the member contact brief a seeded space writes —
// without it every measurement fails with "trackus contact resolver is not
// configured", which is the whole reason this binding exists.
func TestContactResolverFindsASeededMemberContact(t *testing.T) {
	db := sneatcoretesting.NewMemoryDB()
	if err := convodev4contactus.SeedSpace(db, testSpaceID, testUserID); err != nil {
		t.Fatalf("SeedSpace: %v", err)
	}
	ctx := facade.WithSneatDB(context.Background(), db)

	var contactID string
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var err error
		contactID, err = contactusResolver{}.ContactIDByUser(ctx, tx, testSpaceID, testUserID)
		return err
	}); err != nil {
		t.Fatalf("ContactIDByUser: %v", err)
	}
	if contactID == "" {
		t.Fatal("no contact resolved for the seeded member — measurements would fail")
	}

	var has bool
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var err error
		has, err = contactusResolver{}.HasContact(ctx, tx, testSpaceID, contactID)
		return err
	}); err != nil {
		t.Fatalf("HasContact: %v", err)
	}
	if !has {
		t.Errorf("HasContact(%q) = false for a contact it just resolved", contactID)
	}
}

// A space with no contactus module must resolve nothing rather than error:
// "no contact yet" is an ordinary state, not a failure.
func TestContactResolverIsQuietOnAnEmptySpace(t *testing.T) {
	db := sneatcoretesting.NewMemoryDB()
	ctx := facade.WithSneatDB(context.Background(), db)
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		contactID, err := contactusResolver{}.ContactIDByUser(ctx, tx, testSpaceID, testUserID)
		if err != nil {
			return err
		}
		if contactID != "" {
			t.Errorf("contactID = %q for a space with no contactus module", contactID)
		}
		return nil
	}); err != nil {
		t.Fatalf("ContactIDByUser on an empty space: %v", err)
	}
}

// Binding must actually take effect. Asserted by its failure mode rather than a
// successful measurement: an unbound seam fails with "contact resolver is not
// configured" before it looks at anything else, so the absence of that error
// proves the binding took — without this test also having to materialise a
// tracker, which is a different concern.
func TestConfigureContactResolverBindsTheSeam(t *testing.T) {
	ConfigureContactResolver()
	ConfigureContactResolver() // callers bind defensively; twice must be harmless

	db := sneatcoretesting.NewMemoryDB()
	if err := convodev4contactus.SeedSpace(db, testSpaceID, testUserID); err != nil {
		t.Fatalf("SeedSpace: %v", err)
	}
	ctx := facade.NewContextWithUserID(facade.WithSneatDB(context.Background(), db), testUserID)

	var contactID string
	if err := db.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var err error
		contactID, err = contactusResolver{}.ContactIDByUser(ctx, tx, testSpaceID, testUserID)
		return err
	}); err != nil {
		t.Fatalf("resolve contact: %v", err)
	}

	_, err := facade4trackus.AddTrackerPoint(ctx, facade4trackus.AddEntryRequest{
		TrackerRequest: dto4trackus.TrackerRequest{
			SpaceRequest: dto4spaceus.SpaceRequest{SpaceID: testSpaceID},
			TrackerID:    "pushups",
		},
		TrackByKind:       dbo4trackus.TrackByContact,
		TrackByID:         contactID,
		TrackerPointBrief: dbo4trackus.TrackerPointBrief{IntValue: 20},
	})
	if err != nil && strings.Contains(err.Error(), "contact resolver is not configured") {
		t.Fatalf("the seam is not bound after ConfigureContactResolver: %v", err)
	}
}

// A contact whose name is structured carries an EMPTY Title field — its name
// lives in Names. Reading brief.Title directly reported a blank name for
// exactly those contacts, which is most of them.
func TestContactBriefsFallBackToTheFullName(t *testing.T) {
	db := sneatcoretesting.NewMemoryDB()
	if err := convodev4contactus.SeedSpace(db, testSpaceID, testUserID); err != nil {
		t.Fatalf("SeedSpace: %v", err)
	}
	ctx := facade.WithSneatDB(context.Background(), db)

	// Give the seeded member structured names and no Title, the shape Contactus
	// writes when a contact is created from a first/last name.
	entry := dal4contactus.NewContactusSpaceEntry(testSpaceID)
	if err := db.Get(ctx, entry.Record); err != nil {
		t.Fatalf("get contactus space: %v", err)
	}
	var targetID string
	for id, brief := range entry.Data.Contacts {
		if brief == nil {
			continue
		}
		targetID = id
		brief.Title = ""
		brief.Names = &person.NameFields{FirstName: "Sarah", LastName: "Connor"}
		break
	}
	if targetID == "" {
		t.Fatal("seeded space has no contact briefs to exercise")
	}
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, entry.Record)
	}); err != nil {
		t.Fatalf("update contactus space: %v", err)
	}

	briefs, err := contactusResolver{}.ContactBriefs(ctx, db, testSpaceID)
	if err != nil {
		t.Fatalf("ContactBriefs: %v", err)
	}
	if got := briefs[targetID].Title; got != "Sarah Connor" {
		t.Errorf("Title = %q, want %q — a blank title means the name never reaches a tracker listing", got, "Sarah Connor")
	}
}

func TestContactResolverErrorsAndNilBrief(t *testing.T) {
	ctx := context.Background()
	testErr := errors.New("db error")
	tx := errorReadTx{err: testErr}

	// 1. ContactIDByUser error
	if _, err := (contactusResolver{}).ContactIDByUser(ctx, tx, testSpaceID, testUserID); err == nil {
		t.Fatal("expected error from ContactIDByUser")
	}

	// 2. HasContact error
	if _, err := (contactusResolver{}).HasContact(ctx, tx, testSpaceID, "c1"); err == nil {
		t.Fatal("expected error from HasContact")
	}

	// 3. ContactBriefs error
	sess := errorReadSession{err: testErr}
	if _, err := (contactusResolver{}).ContactBriefs(ctx, sess, testSpaceID); err == nil {
		t.Fatal("expected error from ContactBriefs")
	}

	// 4. ContactBriefs with nil brief (line 74)
	nilSess := nilBriefReadSession{}
	briefs, err := contactusResolver{}.ContactBriefs(ctx, nilSess, testSpaceID)
	if err != nil {
		t.Fatalf("ContactBriefs with nil brief: %v", err)
	}
	if len(briefs) != 0 {
		t.Fatalf("expected 0 briefs, got: %d", len(briefs))
	}
}

type errorReadTx struct {
	dal.ReadTransaction
	err error
}

func (m errorReadTx) Get(ctx context.Context, rec record.Record) error {
	return m.err
}

type errorReadSession struct {
	dal.ReadSession
	err error
}

func (m errorReadSession) Get(ctx context.Context, rec record.Record) error {
	return m.err
}

type nilBriefReadSession struct {
	dal.ReadSession
}

func (m nilBriefReadSession) Get(ctx context.Context, rec record.Record) error {
	data := rec.Data().(*dbo4contactus.ContactusSpaceDbo)
	data.Contacts = map[string]*briefs4contactus.ContactBrief{
		"nil_contact": nil,
	}
	return nil
}
