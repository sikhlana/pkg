package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
)

// OpenFunc opens a database for [Migrator.UpEach], or for a [Group] that lists its databases, when its turn comes, so
// it's where the app reads the database's credentials. The run closes db when it's done, then calls release unless it's
// nil, for what db doesn't close with it: a *sql.DB over a pgx pool leaves the pool open, so its OpenFunc returns
// pool.Close. With an error it returns neither; one matching [ErrSkip] leaves the database out.
type OpenFunc func(ctx context.Context) (db *sql.DB, release func(), err error)

// Target is a database found at run time, such as a tenant's.
type Target struct {
	// Name names the database in errors, logs and spans, never on a metric.
	Name string

	// Open opens the database.
	Open OpenFunc
}

// Summary is how many databases of a [Migrator.UpEach] ended which way. Those it didn't reach before its context ended
// aren't counted.
type Summary struct {
	// Migrated is the databases migrated, those already up to date included.
	Migrated int

	// Skipped is the databases whose Open returned [ErrSkip].
	Skipped int

	// Failed is the databases that couldn't be opened or migrated.
	Failed int
}

// UpEach applies sets, in order, to each of targets, as [Migrator.Up] does, one database at a time in the order given:
// it opens the database, applies the sets, and closes it. One that can't be opened or migrated counts as failed and
// doesn't stop the rest; a set that fails stops that database's later sets, which may build on it. The summary comes
// back beside an error too, which joins every failure, each naming its database.
//
// The sets are checked once, as [Migrator.UpAll] checks a group's, before anything is opened. Once ctx ends no further
// database is opened, and the error matches ctx's and says how many weren't reached.
func (m *Migrator) UpEach(ctx context.Context, sets []Set, targets []Target) (Summary, error) {
	b, err := m.check(sets)
	if err != nil {
		return Summary{}, err
	}

	return m.upTargets(ctx, m.logger, slog.LevelInfo, b, targets)
}

// upTargets applies b's sets to each of targets, as [Migrator.UpEach] says, logging to logger. The line of counts is at
// idle when no file was applied and no database failed, and at info otherwise.
func (m *Migrator) upTargets(
	ctx context.Context,
	logger *slog.Logger,
	idle slog.Level,
	b batch,
	targets []Target,
) (Summary, error) {
	var (
		summary Summary
		files   int
		errs    []error
	)

	for i, t := range targets {
		if ctx.Err() != nil {
			errs = append(errs, fmt.Errorf("databases not reached: %d: %w", len(targets)-i, endedError(ctx)))

			break
		}

		applied, err := m.upTarget(ctx, logger, t, b)
		files += applied

		switch {
		case err == nil:
			summary.Migrated++

			m.instr.target(ctx, outcomeMigrated)
		case errors.Is(err, ErrSkip):
			summary.Skipped++

			m.instr.target(ctx, outcomeSkipped)
			logger.LogAttrs(ctx, slog.LevelWarn, "database skipped",
				slog.String("database", t.Name), slog.Any("error", err))
		default:
			summary.Failed++

			m.instr.target(ctx, outcomeFailed)

			errs = append(errs, fmt.Errorf("database %q: %w", t.Name, err))
		}
	}

	level := slog.LevelInfo

	if files == 0 && summary.Failed == 0 {
		level = idle
	}

	logger.LogAttrs(ctx, level, "databases migrated",
		slog.Int("migrated", summary.Migrated),
		slog.Int("skipped", summary.Skipped),
		slog.Int("failed", summary.Failed),
	)

	return summary, errors.Join(errs...)
}

// upTarget opens t, applies b's sets to it, and closes it. It returns how many files it applied.
func (m *Migrator) upTarget(ctx context.Context, logger *slog.Logger, t Target, b batch) (int, error) {
	db, release, err := t.Open(ctx)
	if err != nil {
		return 0, fmt.Errorf("opening: %w", stoppedError(ctx, err))
	}

	if release != nil {
		defer release()
	}

	defer db.Close()

	return m.upSets(ctx, handle{db: db, name: t.Name, logger: logger, idle: slog.LevelDebug}, b)
}
