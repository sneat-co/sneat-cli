package mcpapp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-core-modules/spaceus/dbo4spaceus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/sneat-go-core/models/dbmodels"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

type membershipReads struct {
	dal.DB
	keys []*record.Key
}

func (db *membershipReads) Get(ctx context.Context, r record.Record) error {
	db.keys = append(db.keys, r.Key())
	return db.DB.Get(ctx, r)
}

func TestCurrentSpaceChecksTheLiveRecord(t *testing.T) {
	db := sneatcoretesting.NewMemoryDB()
	entry := dbo4spaceus.NewSpaceEntry("family_one")
	entry.Data.Type = coretypes.SpaceTypeFamily
	entry.Data.Title = "Home"
	entry.Data.Status = dbmodels.StatusActive
	entry.Data.UserIDs = []string{"owner"}
	entry.Data.CreatedAt, entry.Data.CreatedBy = time.Now().UTC(), "owner"
	entry.Data.UpdatedAt, entry.Data.UpdatedBy = entry.Data.CreatedAt, entry.Data.CreatedBy
	entry.Data.Version = 1
	entry.Data.Timezone = &dbmodels.Timezone{Iana: "Europe/Dublin"}
	if err := db.RunReadwriteTransaction(t.Context(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Insert(ctx, entry.Record)
	}); err != nil {
		t.Fatal(err)
	}
	reader := &membershipReads{DB: db}
	ctx := facade.WithSneatDB(t.Context(), reader)
	got, err := currentSpace(ctx, "owner", "family_one")
	if err != nil || got.ID != "family_one" || got.Title != "Home" || got.Type != "family" || got.TimeZone != "Europe/Dublin" ||
		len(reader.keys) != 1 || reader.keys[0].String() != entry.Key.String() {
		t.Fatalf("incorrect keyed membership: %+v %v %v", got, err, reader.keys)
	}
	var call requestedTool
	call.Name, call.Arguments.SpaceID = "lists_list", "family_one"
	spaces, err := (Config{}).selectSpaces(ctx, "owner", grantedAccess{general: map[string]string{"family_one": "read"}}, call)
	if err != nil || len(spaces) != 1 || spaces[0].ID != "family_one" || spaces[0].Access != "read" {
		t.Fatalf("default lookup failed: %v %v", spaces, err)
	}
	for _, pair := range [][2]string{{"other", "family_one"}, {"owner", "missing"}, {"owner", "../escape"}} {
		if _, err := currentSpace(ctx, pair[0], pair[1]); !errors.Is(err, errInvalid) {
			t.Fatalf("unexpected membership for %v: %v", pair, err)
		}
	}
	entry.Data.Status = dbmodels.StatusArchived
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Set(ctx, entry.Record)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := currentSpace(ctx, "owner", "family_one"); !errors.Is(err, errInvalid) {
		t.Fatalf("archived membership accepted: %v", err)
	}
	failure := errors.New("db unavailable")
	badContext := facade.WithSneatDBProvider(t.Context(), func(context.Context) (dal.DB, error) { return nil, failure })
	if _, err := currentSpace(badContext, "owner", "family_one"); !errors.Is(err, failure) {
		t.Fatalf("backend error swallowed: %v", err)
	}
}

func TestOversizedToolRequest(t *testing.T) {
	c := fixture()
	access := field(t, requestTo(t, c, "/mcp/token", "", consent(t, c), 200), "access_token")
	requestTo(t, c, "/mcp", access, rpc("lists_list", `{"space_id":"`+strings.Repeat("x", 1<<16)+`"}`), 413)
}

func TestStreamRequestHasNoToolScope(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	if call, err := toolCall(r); err != nil || call.Name != "" {
		t.Fatalf("unexpected stream scope: %v %v", call, err)
	}
}
