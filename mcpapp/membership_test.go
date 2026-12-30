package mcpapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/modelcontextprotocol/go-sdk/mcp"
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

func TestBatchedMembershipChecksKeyedLiveRecords(t *testing.T) {
	db := sneatcoretesting.NewMemoryDB()
	for _, item := range []struct {
		id     coretypes.SpaceID
		status dbmodels.Status
		member string
	}{
		{"live", dbmodels.StatusActive, "owner"},
		{"archived", dbmodels.StatusArchived, "owner"},
		{"other", dbmodels.StatusActive, "stranger"},
	} {
		entry := dbo4spaceus.NewSpaceEntry(item.id)
		entry.Data.Type, entry.Data.Status, entry.Data.UserIDs = coretypes.SpaceTypeFamily, item.status, []string{item.member}
		entry.Data.CreatedAt, entry.Data.CreatedBy = time.Now().UTC(), item.member
		entry.Data.UpdatedAt, entry.Data.UpdatedBy = entry.Data.CreatedAt, item.member
		entry.Data.Version = 1
		if err := db.RunReadwriteTransaction(t.Context(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Insert(ctx, entry.Record)
		}); err != nil {
			t.Fatal(err)
		}
	}
	observed := &batchReader{DB: db}
	ctx := facade.WithSneatDB(t.Context(), observed)
	got, err := currentSpaces(ctx, "owner", []string{"live", "archived", "other", "missing", "../escape"})
	if err != nil || len(got) != 1 || got[0].ID != "live" || !reflect.DeepEqual(observed.ids, []string{"live", "archived", "other", "missing"}) {
		t.Fatalf("batch got %+v err=%v and keys %v", got, err, observed.ids)
	}
	failure := errors.New("backend unavailable")
	observed.batchErr = failure
	if _, err := currentSpaces(ctx, "owner", []string{"live"}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	observed.batchErr, observed.recordErr = nil, failure
	if _, err := currentSpaces(ctx, "owner", []string{"live"}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	observed.recordErr = nil
	absent := dal.NewErrNotFoundByKey(dbo4spaceus.NewSpaceKey("missing"), nil)
	denied := errors.New("permission denied")
	for _, tc := range []struct {
		name      string
		batchErr  error
		recordErr error
		ok        bool
	}{
		{"joined keyed miss", errors.Join(absent), nil, true},
		{"backend and miss", errors.Join(absent, failure), nil, false},
		{"permission and miss", errors.Join(absent, denied), nil, false},
		{"wrong key", errors.Join(dal.NewErrNotFoundByKey(dbo4spaceus.NewSpaceKey("live"), nil)), nil, false},
		{"unkeyed batch miss", record.ErrRecordNotFound, nil, false},
		{"backend in one record", nil, failure, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := &batchReader{DB: db, joinedErr: tc.batchErr, recordErr: tc.recordErr}
			got, err := currentSpaces(facade.WithSneatDB(t.Context(), reader), "owner", []string{"live", "missing"})
			if tc.ok {
				if err != nil || len(got) != 1 || got[0].ID != "live" {
					t.Fatalf("lost authorized Space: %+v %v", got, err)
				}
			} else if err == nil || len(got) != 0 {
				t.Fatalf("returned membership with an ambiguous batch: %+v %v", got, err)
			}
		})
	}
	if got, err := currentSpaces(ctx, "owner", []string{"../invalid"}); err != nil || len(got) != 0 {
		t.Fatalf("invalid keys reached batch: %+v %v", got, err)
	}
	badContext := facade.WithSneatDBProvider(t.Context(), func(context.Context) (dal.DB, error) { return nil, failure })
	if _, err := currentSpaces(badContext, "owner", []string{"live"}); !errors.Is(err, failure) {
		t.Fatal(err)
	}

	c := fixture()
	c.Space = nil
	p := grantedAccess{general: map[string]string{"live": "read", "other": "read"}}
	areas, err := c.selectSpaces(facade.WithSneatDB(t.Context(), db), "owner", p, requestedTool{Name: "spaces_list"})
	if err != nil || len(areas) != 1 || areas[0].ID != "live" {
		t.Fatalf("%v %v", areas, err)
	}
}

type batchReader struct {
	dal.DB
	ids                            []string
	batchErr, recordErr, joinedErr error
}

func (b *batchReader) GetMulti(ctx context.Context, rows []record.Record) error {
	for _, row := range rows {
		b.ids = append(b.ids, row.Key().ID.(string))
	}
	if b.batchErr != nil {
		return b.batchErr
	}
	err := b.DB.GetMulti(ctx, rows)
	if b.recordErr != nil {
		rows[0].SetError(b.recordErr)
	}
	if b.joinedErr != nil {
		return fmt.Errorf("db.getMulti(): %w", b.joinedErr)
	}
	return err
}

type limitedInput struct{ size, remaining int }

func (b *limitedInput) Read(p []byte) (int, error) {
	n := min(len(p), b.remaining)
	clear(p[:n])
	b.remaining -= n
	return n, nil
}

func (*limitedInput) Close() error { return nil }

func TestOversizedToolRequestStopsReadingAtLimit(t *testing.T) {
	c := fixture()
	access := redeem(t, c, request{Query: query().Encode(), Spaces: map[string]string{"one": "read"}})
	body := &limitedInput{size: 10 * maxRequestBytes, remaining: 10 * maxRequestBytes}
	r := httptest.NewRequest(http.MethodPost, "/mcp", body)
	r.Header.Set("X-Forwarded-Host", "mcp.sneat.app")
	r.Header.Set(originHeader, fakeOrigin)
	r.Header.Set("Authorization", "Bearer "+access)
	w := httptest.NewRecorder()
	c.ServeHTTP(w, r)
	if w.Code != 413 || body.size-body.remaining != maxRequestBytes+1 {
		t.Fatalf("body read %d of %d, status %d", body.size-body.remaining, body.size, w.Code)
	}
}

func TestAmbiguousRoutingAndMixedFamilyGrant(t *testing.T) {
	c := fixture()
	c.RegisterDebtus = func(*mcp.Server, string, map[string]string, []byte, map[string]string) {}
	var batches [][]string
	c.SpacesByID = func(_ context.Context, _ string, ids []string) ([]Space, error) {
		batches = append(batches, append([]string{}, ids...))
		return []Space{{ID: "one", Title: "Home", Type: "family"}, {ID: "two", Title: "Personal", Type: "personal"}}, nil
	}
	c.Invoke = func(string, *http.Request) (any, int) { t.Fatal("invoked without correct live grant"); return nil, 403 }
	access := redeem(t, c, request{Query: query().Encode(), Spaces: map[string]string{"two": "read"}, Debtus: map[string]string{"one": "write"}})
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"lists_list","Name":"spaces_list","arguments":{"space_id":"one"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"lists_list","name":"spaces_list","arguments":{"space_id":"one"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"lists_list","arguments":{"space_id":"two","Space_ID":"one"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"lists_list","Arguments":{"space_id":"two"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","Params":{"name":"spaces_list","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":9,"Method":"tools/call","params":{"name":"spaces_list","arguments":{}}}`,
	} {
		requestTo(t, c, "/mcp", access, body, 400)
	}
	requestTo(t, c, "/mcp", access, listTools, 200)
	requestTo(t, c, "/mcp", access, rpc("lists_list", `{"space_id":"one"}`), 200)
	if len(batches) != 0 {
		t.Fatalf("ambiguous request, discovery, or denied call read membership: %v", batches)
	}
	res := requestTo(t, c, "/mcp", access, rpc("spaces_list", "{}"), 200)
	if !reflect.DeepEqual(batches, [][]string{{"one", "two"}}) || strings.Contains(res, `"default_space_id"`) ||
		!strings.Contains(res, `"access":"none"`) {
		t.Fatalf("mixed grant default or batch incorrect: %s %v", res, batches)
	}
	requestTo(t, c, "/mcp", access, rpc("lists_list", `{"space_id":"two"}`), 503)

	p := grantedAccess{general: map[string]string{}}
	for i := range 101 {
		p.general[strconv.Itoa(i)] = "read"
	}
	if _, err := c.selectSpaces(t.Context(), "user", p, requestedTool{Name: "spaces_list"}); !errors.Is(err, errInvalid) {
		t.Fatal("allowed corrupt over-limit grant")
	}
	c.SpacesByID = func(context.Context, string, []string) ([]Space, error) {
		return []Space{{ID: "two"}, {ID: "two"}}, nil
	}
	requestTo(t, c, "/mcp", access, rpc("spaces_list", "{}"), 503)
}
