package convosetup

import (
	"context"
	"errors"
	"testing"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
	"github.com/sneat-co/sneat-go-core/sneatmemdb"
)

type errorDB struct {
	dal.DB
	err error
}

func (e errorDB) Exists(context.Context, *record.Key) (bool, error) {
	return false, e.err
}

func TestSetupSandboxWithDB(t *testing.T) {
	const spaceID = coretypes.SpaceID("sandboxseeded")

	ctx, db, err := SetupSandboxWithDB(sneatmemdb.New(), spaceID, "user1")
	if err != nil {
		t.Fatalf("SetupSandboxWithDB on an empty DB: %v", err)
	}
	if resolved, err := facade.GetSneatDB(ctx); err != nil || resolved != db {
		t.Fatalf("the context resolves %v (err %v), want the sandbox DB", resolved, err)
	}

	// A space that already exists is kept: seeding it again would fail.
	if _, _, err = SetupSandboxWithDB(db, spaceID, "user1"); err != nil {
		t.Fatalf("SetupSandboxWithDB on a seeded DB: %v", err)
	}

	if _, _, err = SetupSandboxWithDB(errorDB{err: errors.New("exists error")}, spaceID, "user1"); err == nil {
		t.Fatal("expected an error when Exists fails")
	}
	if _, _, err = SetupSandboxWithDB(sneatcoretesting.NewInMemoryTestDB(), "badspace", ""); err == nil {
		t.Fatal("expected an error when seeding fails")
	}
}
