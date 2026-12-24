package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"slices"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
)

// Params is [New]'s input.
type Params struct {
	fx.In

	// Logger logs each file as it starts and completes, a wait for a database's lock, and databases already up to date,
	// never a file's SQL. Absent, nothing is logged.
	Logger *slog.Logger `optional:"true"`

	// TracerProvider and MeterProvider record a span per run of a set, its duration, the files it applied and how each
	// database of a list ended. Each one absent is a no-op, never OpenTelemetry's global.
	TracerProvider trace.TracerProvider `optional:"true"`
	MeterProvider  metric.MeterProvider `optional:"true"`
}

// Migrator applies sets of migration files to databases. It holds no database, so building it connects to nothing. It's
// safe for concurrent use.
type Migrator struct {
	settings Settings
	logger   *slog.Logger
	instr    *instruments
}

// Result is what a run of a set did.
type Result struct {
	// Applied is the versions the run applied and recorded, in the order it did. A run that fails part way has them too.
	Applied []int64
}

// batch is the sets given to one database, checked, and the lock their dialect takes.
type batch struct {
	sets   []checkedSet
	locker Locker
}

// handle is a database a set runs on, with its name when it has one, the logger a run on it writes to, and the level an
// "up to date" line is logged at.
type handle struct {
	db     *sql.DB
	name   string
	logger *slog.Logger
	idle   slog.Level
}

// New returns a [Migrator] built with s. It checks s, failing for a negative [Settings.LockWait] under its field path.
func New(s Settings, p Params) (*Migrator, error) {
	if err := s.check(); err != nil {
		return nil, fmt.Errorf("validating settings: %w", err)
	}

	instr, err := newInstruments(p.TracerProvider, p.MeterProvider)
	if err != nil {
		return nil, err
	}

	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &Migrator{settings: s, logger: logger, instr: instr}, nil
}

// Up applies every file of set that db hasn't recorded, in version order, holding the database's lock while it has
// something to apply, and returns the versions it applied. A database at the set's newest version, or a newer one, is
// left as it is, without waiting for the lock.
//
// The set is refused before db is used for anything [Set.Check] reports, and with [ErrNoLocker] for a dialect without a
// lock. The run fails with [ErrLockWait] when the lock doesn't come free in [Settings.LockWait]; when a pending file
// doesn't parse, or is older than the newest version recorded, with nothing applied; and with a [*MigrationError] when
// a file fails, keeping the files before it, or begins a transaction and never commits it ([ErrNotCommitted]). Every
// version recorded before a failure is in the result beside the error.
//
// ctx covers the whole run: its end stops a file part way. Up needs one connection, and doesn't close db.
func (m *Migrator) Up(ctx context.Context, db *sql.DB, set Set) (Result, error) {
	b, err := m.check([]Set{set})
	if err != nil {
		return Result{}, err
	}

	return m.up(ctx, handle{db: db, logger: m.logger, idle: slog.LevelInfo}, b.sets[0], b.locker)
}

// check checks the sets given to one database, as checkSets does, and that their dialect has a lock.
func (m *Migrator) check(sets []Set) (batch, error) {
	checked, err := checkSets(sets)
	if err != nil {
		return batch{}, err
	}

	locker, err := m.settings.locker(checked[0].dialect)
	if err != nil {
		return batch{}, err
	}

	return batch{sets: checked, locker: locker}, nil
}

// up runs set on h, recording the run.
func (m *Migrator) up(ctx context.Context, h handle, set checkedSet, locker Locker) (Result, error) {
	return m.instr.run(ctx, set.name, h.name, func(ctx context.Context) (Result, error) {
		return m.apply(ctx, h, set, locker)
	})
}

// apply applies set's pending files to h.
func (m *Migrator) apply(ctx context.Context, h handle, set checkedSet, locker Locker) (Result, error) {
	attrs := []any{slog.String("set", set.name)}

	if h.name != "" {
		attrs = append(attrs, slog.String("database", h.name))
	}

	logger := h.logger.With(attrs...)
	files := &progress{logger: logger}

	provider, err := goose.NewProvider(database.Dialect(set.dialect), h.db, set.fsys,
		goose.WithDisableGlobalRegistry(true),
		goose.WithTableName(set.table),
		goose.WithSessionLocker(&sessionLocker{
			locker: locker,
			wait:   m.settings.lockWait(),
			logger: logger,
			store:  set.store,
			files:  files,
		}),
		goose.WithSlog(slog.New(files)),
		goose.WithVerbose(true),
	)
	if err != nil {
		return Result{}, fmt.Errorf("migrating set %q: %w", set.name, err)
	}

	past := history{db: h.db, store: set.store}

	err = createTable(ctx, provider, past)
	if err != nil {
		return failed(ctx, set, files, err)
	}

	res, err := upResult(ctx, provider, set, files)

	switch {
	case len(res.Applied) > 0:
		return confirm(ctx, logger, provider, past, set, res, err)
	case err == nil:
		logUpToDate(ctx, logger, h.idle, past)
	}

	return res, err
}

// upResult runs provider and returns what goose says it did.
func upResult(ctx context.Context, provider *goose.Provider, set checkedSet, files *progress) (Result, error) {
	results, err := provider.Up(ctx)

	// goose returns results beside an error only when every file is applied and it then fails to close the connection,
	// which it does on finding it closed: a connection lost as the lock was released, which the locker has logged.
	if err != nil && (len(results) == 0 || !errors.Is(err, sql.ErrConnDone)) {
		return failed(ctx, set, files, err)
	}

	return Result{Applied: versions(results)}, nil
}

// confirm returns res and err, a run's result and error as goose tells them, corrected by what the database has kept.
// goose records a file's version inside a transaction the file began and never committed, which is rolled back when the
// run ends, so it reports files as applied that aren't. The first of them is then the run's error, before any other.
func confirm(
	ctx context.Context,
	logger *slog.Logger,
	provider *goose.Provider,
	h history,
	set checkedSet,
	res Result,
	err error,
) (Result, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), endTimeout)
	defer cancel()

	recorded, readErr := h.recorded(ctx)
	if readErr != nil {
		logger.LogAttrs(ctx, slog.LevelWarn, "reading back the applied migrations failed, so they're unconfirmed",
			slog.Any("error", readErr))

		return res, err
	}

	lost := slices.IndexFunc(res.Applied, func(version int64) bool { return !recorded[version] })

	if lost < 0 {
		return res, err
	}

	failure := &MigrationError{Set: set.name, Version: res.Applied[lost], Err: ErrNotCommitted}

	for _, source := range provider.ListSources() {
		if source.Version == failure.Version {
			failure.File = path.Base(source.Path)
		}
	}

	kept := slices.DeleteFunc(res.Applied, func(version int64) bool { return !recorded[version] })

	if err != nil {
		return Result{Applied: kept}, errors.Join(failure, err)
	}

	return Result{Applied: kept}, failure
}

// createTable creates the set's version table under the lock when the database has none. Left to [goose.Provider.Up],
// goose creates it before it locks, so a run that gives up waiting would leave a table behind, and on MySQL, which commits
// the table before its first row, a second run could find it without one. On a dialect goose can't look tables up for,
// creating it is left to goose, which retries.
func createTable(ctx context.Context, provider *goose.Provider, h history) error {
	exists, err := h.exists(ctx)

	switch {
	case errors.Is(err, errors.ErrUnsupported):
		return nil
	case err != nil:
		return err
	case exists:
		return nil
	}

	// GetDBVersion takes the lock, then creates the table if it's still missing.
	_, err = provider.GetDBVersion(ctx)

	return err
}

// failed returns the result and error of a run of set on ctx that goose failed with err. goose reports the files
// applied before a failed one, but none when it fails after the last, as when the context ends before it reads the
// version it reached, so those are the ones files saw complete.
func failed(ctx context.Context, set checkedSet, files *progress, err error) (Result, error) {
	partial, ok := errors.AsType[*goose.PartialError](err)

	if !ok {
		return Result{Applied: files.applied}, fmt.Errorf("migrating set %q: %w", set.name, stoppedError(ctx, err))
	}

	return Result{Applied: versions(partial.Applied)}, &MigrationError{
		Set:     set.name,
		File:    path.Base(partial.Failed.Source.Path),
		Version: partial.Failed.Source.Version,
		Err:     stoppedError(ctx, partial.Err),
	}
}

// stoppedError returns err, which something running on ctx returned, matching ctx's error and cause too once ctx has
// ended. A driver whose connection that end closed can report only the closed connection.
func stoppedError(ctx context.Context, err error) error {
	if ctx.Err() == nil || errors.Is(err, ctx.Err()) && errors.Is(err, context.Cause(ctx)) {
		return err
	}

	return fmt.Errorf("%w: %w", endedError(ctx), err)
}

// logUpToDate says at level that a run had nothing to apply, and the version its database is at. The run has succeeded
// by then, so failing to read the version only leaves it out.
func logUpToDate(ctx context.Context, logger *slog.Logger, level slog.Level, h history) {
	if !logger.Enabled(ctx, level) {
		return
	}

	var attrs []slog.Attr

	if version, err := h.version(ctx); err == nil {
		attrs = append(attrs, slog.Int64("version", version))
	}

	logger.LogAttrs(ctx, level, "up to date", attrs...)
}

// versions returns the versions of results, in order.
func versions(results []*goose.MigrationResult) []int64 {
	var got []int64

	for _, r := range results {
		got = append(got, r.Source.Version)
	}

	return got
}
