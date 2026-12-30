package mcpapp

import (
	"context"
	"reflect"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
)

const grants = "authMCPGrants"

// GrantStore uses the host's private authentication database. The grant
// random ID alone cannot authorize an operation.
type GrantStore struct{ DB dal.DB }

func root() *record.Key { return record.NewKeyWithID("ext", "auth") }
func row(id string, g *Grant) record.Record {
	return record.NewRecordWithData(record.NewKeyWithParentAndID(root(), grants, id), g).SetError(nil)
}

func (s GrantStore) Create(ctx context.Context, id string, g Grant) error {
	return s.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error { return tx.Insert(ctx, row(id, &g)) })
}
func (s GrantStore) Get(ctx context.Context, id string) (g Grant, err error) {
	err = s.DB.Get(ctx, row(id, &g))
	return
}

// GetInTransaction binds the permission read to the same transaction as the
// saved event. A revocation racing that transaction invalidates its read.
func (s GrantStore) GetInTransaction(ctx context.Context, tx dal.ReadTransaction, id string) (g Grant, err error) {
	err = tx.Get(ctx, row(id, &g))
	return
}
func (s GrantStore) Update(ctx context.Context, id string, change func(*Grant) error) error {
	return s.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		var g Grant
		rec := row(id, &g)
		if err := tx.Get(ctx, rec); err != nil {
			return err
		}
		if err := change(&g); err != nil {
			return err
		}
		return tx.Set(ctx, row(id, &g))
	})
}
func (s GrantStore) List(ctx context.Context, uid, after string) ([]Connection, error) {
	q := dal.From(dal.NewCollectionRef(grants, "", root())).NewQuery().
		Where(dal.WhereField("Owner", dal.Equal, uid)).OrderBy(dal.Ascending(dal.DocumentID())).Limit(50)
	if after != "" {
		cursor, err := dal.NewDocumentIDCursor(after)
		if err != nil {
			return nil, err
		}
		q = q.StartAfter(cursor)
	}
	query := q.SelectIntoRecord(func() record.Record {
		return record.NewRecordWithIncompleteKey(grants, reflect.String, new(Grant)).SetError(nil)
	})
	records, err := dal.ExecuteQueryAndReadAllToRecords(ctx, query, s.DB, dal.WithLimit(50))
	if err != nil {
		return nil, err
	}
	return project(uid, records)
}

func project(uid string, records []record.Record) ([]Connection, error) {
	page := make([]Connection, 0, len(records))
	for _, rec := range records {
		g := rec.Data().(*Grant)
		if g.Owner != uid {
			return nil, errInvalid
		}
		pending := g.AccessHash == ""
		until := g.Expires
		if pending {
			until = g.CodeUntil
		}
		page = append(page, Connection{
			Pending: pending, ID: rec.Key().ID.(string), Client: clients[g.Client].label,
			Created: g.Created, Expires: until, Revoked: g.Revoked, DefaultSpaceID: g.DefaultSpaceID,
			Spaces: g.Spaces, Debtus: g.Debtus, Contacts: g.Contacts, Calendar: g.Calendar, Budget: g.Budget,
		})
	}
	return page, nil
}
