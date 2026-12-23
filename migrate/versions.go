package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/pressly/goose/v3/database"
)

// Versions is how far a database is through a set.
type Versions struct {
	// Current is the newest version the database has recorded for the set, or 0 when the set never ran there. It's above
	// Head on a database newer code migrated, as after rolling an app back.
	Current int64

	// Head is the newest version among the set's files.
	Head int64
}

// history is a set's version table on a database, through goose's store. Reading it never changes anything, where goose's
// Provider creates a missing table whatever it's asked. db is a pool or one connection.
type history struct {
	db    database.DBTxConn
	store database.Store
}

// Versions returns how far db is through set, without the lock and without creating or changing anything. The set is
// refused before db is used for anything [Set.Check] reports. On a dialect goose can't look tables up for, such as
// [SQLite], it fails with the database's error when the set never ran on db.
func (m *Migrator) Versions(ctx context.Context, db *sql.DB, set Set) (Versions, error) {
	checked, err := set.check()
	if err != nil {
		return Versions{}, err
	}

	h := history{db: db, store: checked.store}

	exists, err := h.exists(ctx)

	switch {
	case errors.Is(err, errors.ErrUnsupported):
	case err != nil:
		return Versions{}, fmt.Errorf("reading the versions of set %q: %w", set.Name, err)
	case !exists:
		return Versions{Head: checked.head}, nil
	}

	current, err := h.version(ctx)
	if err != nil {
		return Versions{}, fmt.Errorf("reading the versions of set %q: %w", set.Name, err)
	}

	return Versions{Current: current, Head: checked.head}, nil
}

// exists reports whether the version table exists, failing with [errors.ErrUnsupported] on a dialect goose can't look
// tables up for.
func (h history) exists(ctx context.Context) (bool, error) {
	store, ok := h.store.(database.StoreExtender)

	if !ok {
		return false, errors.ErrUnsupported
	}

	return store.TableExists(ctx, h.db)
}

// repair inserts the row for version 0, which goose starts a version table with, into a table that has no row at all, as
// MySQL leaves one when the run creating it ends between the two. goose refuses every run on such a table. It's for a
// run holding the lock, on the connection holding it, since another may still be creating the table otherwise. On a
// dialect goose can't look tables up for, it does nothing.
func (h history) repair(ctx context.Context) error {
	exists, err := h.exists(ctx)

	switch {
	case errors.Is(err, errors.ErrUnsupported):
		return nil
	case err != nil:
		return err
	case !exists:
		return nil
	}

	_, err = h.store.GetLatestVersion(ctx, h.db)

	if errors.Is(err, database.ErrVersionNotFound) {
		return h.store.Insert(ctx, h.db, database.InsertRequest{Version: 0})
	}

	return err
}

// recorded returns the versions recorded.
func (h history) recorded(ctx context.Context) (map[int64]bool, error) {
	rows, err := h.store.ListMigrations(ctx, h.db)
	if err != nil {
		return nil, err
	}

	got := make(map[int64]bool, len(rows))

	for _, row := range rows {
		got[row.Version] = true
	}

	return got, nil
}

// version returns the newest version recorded, or 0 for a table with no rows. It fails when there's no table.
func (h history) version(ctx context.Context) (int64, error) {
	version, err := h.store.GetLatestVersion(ctx, h.db)

	if errors.Is(err, database.ErrVersionNotFound) {
		return 0, nil
	}

	return max(version, 0), err
}
