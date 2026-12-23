package migrate

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// DatabaseGroup is the fx group tag the runner [ProvideRunner] registers collects its [Database] values from.
// [ProvideDatabase] registers into it.
const DatabaseGroup = `group:"migrate:database"`

// Spec is a database and the sets it takes. [ProvideDatabase]'s constructor returns it.
type Spec struct {
	// DB is the database. It stays the app's to close.
	DB *sql.DB

	// Sets are applied in order, so a set whose tables refer to another's comes after it. They share one dialect, and
	// have distinct names and version tables.
	Sets []Set
}

// Database is a [Spec] under the name errors, logs and spans give it.
type Database struct {
	Spec

	// Name is unique among the databases one command migrates.
	Name string
}

// plan is a [Database] whose sets passed their checks.
type plan struct {
	handle handle
	batch  batch
}

// ProvideDatabase adds the database name to [DatabaseGroup], for the runner [ProvideRunner] registers. constructor
// takes any parameters fx can supply, and returns a [Spec], optionally followed by an error; anns are applied to it, such
// as fx.ParamTags to take a named pool. It runs only in a command that builds the group, so listing a database beside
// a server's own modules opens nothing.
//
// An invalid name fails startup with [ErrInvalidName], a constructor of another shape with [ErrInvalidBuild], and a name
// given twice with fx's error.
func ProvideDatabase(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return wiring.Instance(name, constructor, newDatabase,
		fxwiring.SpecAnnotations(anns...),
		fxwiring.ResultTags(DatabaseGroup))
}

// newDatabase returns spec under name.
func newDatabase(name string, spec Spec) Database {
	return Database{Name: name, Spec: spec}
}

// UpAll applies each database's sets, as [Migrator.Up] does: databases in name order, and a database's sets in the order
// given. A set that fails stops its database's later sets, which may build on it, but not the other databases. Every
// failure is returned, joined, each naming its database.
//
// Everything is checked before any database is used, and every problem reported, joined: each set, as [Set.Check] does,
// sets sharing a database but not a dialect ([ErrMixedDialects]) or with one name or table ([ErrDuplicateSet]), a dialect
// without a lock ([ErrNoLocker]), and no databases, or one without sets ([ErrNothingToMigrate]).
//
// Once ctx ends no further set starts, and the error matches ctx's and names every database left.
func (m *Migrator) UpAll(ctx context.Context, databases []Database) error {
	plans, err := m.plan(databases)
	if err != nil {
		return err
	}

	var errs []error

	for i, p := range plans {
		if ctx.Err() != nil {
			var left []string

			for _, rest := range plans[i:] {
				left = append(left, rest.handle.name)
			}

			errs = append(errs, fmt.Errorf("not migrated: %s: %w", strings.Join(left, ", "), endedError(ctx)))

			break
		}

		err = m.upSets(ctx, p.handle, p.batch)
		if err != nil {
			errs = append(errs, fmt.Errorf("database %q: %w", p.handle.name, err))
		}
	}

	return errors.Join(errs...)
}

// plan checks databases, as [Migrator.UpAll] says, and returns them in name order.
func (m *Migrator) plan(databases []Database) ([]plan, error) {
	if len(databases) == 0 {
		return nil, fmt.Errorf("%w: no databases", ErrNothingToMigrate)
	}

	var (
		plans []plan
		errs  []error
	)

	for _, d := range databases {
		b, err := m.check(d.Sets)
		if err != nil {
			errs = append(errs, fmt.Errorf("database %q: %w", d.Name, err))
		}

		plans = append(plans, plan{handle: handle{db: d.DB, name: d.Name, upToDate: slog.LevelInfo}, batch: b})
	}

	slices.SortStableFunc(plans, func(a, b plan) int { return cmp.Compare(a.handle.name, b.handle.name) })

	return plans, errors.Join(errs...)
}

// upSets applies b's sets to h in order, until one fails or ctx ends.
func (m *Migrator) upSets(ctx context.Context, h handle, b batch) error {
	for _, set := range b.sets {
		if ctx.Err() != nil {
			return fmt.Errorf("set %q not run: %w", set.name, endedError(ctx))
		}

		if _, err := m.up(ctx, h, set, b.locker); err != nil {
			return err
		}
	}

	return nil
}
