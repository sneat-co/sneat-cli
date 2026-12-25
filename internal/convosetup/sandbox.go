package convosetup

import (
	"context"
	"fmt"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/contactus/backend/convodev4contactus"
	"github.com/sneat-co/sneat-core-modules/spaceus/dbo4spaceus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
)

// SetupSandboxWithDB returns a context through which facade.GetSneatDB resolves
// the given DALgo DB (memory, OpenVaultDB, or any other driver), and seeds the
// sandbox space unless it already exists — persistent stores keep it between CLI
// runs. Facades stay storage-agnostic: only this wiring knows which driver backs
// the sandbox.
func SetupSandboxWithDB(db dal.DB, spaceID coretypes.SpaceID, userIDs ...string) (ctx context.Context, out dal.DB, err error) {
	spaceKey := dbo4spaceus.NewSpaceKey(spaceID)
	exists, err := db.Exists(context.Background(), spaceKey)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to check sandbox space existence: %w", err)
	}
	if !exists {
		if err = convodev4contactus.SeedSpace(db, spaceID, userIDs...); err != nil {
			return nil, nil, err
		}
	}
	return facade.WithSneatDB(context.Background(), db), db, nil
}
