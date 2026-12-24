package migrate_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"

	"go.saifmahmud.name/pkg/migrate"
)

// outboxFiles is a library's embedded migrations, under a folder of the library's own choosing.
//
//go:embed testdata/outbox/*.sql
var outboxFiles embed.FS

// outboxMigrations is what such a library exports: its migrations, at the top level.
func outboxMigrations() (fs.FS, error) {
	return fs.Sub(outboxFiles, "testdata/outbox")
}

// files returns a Set's Files over an in-memory folder holding contents by path.
func files(contents map[string]string) func() (fs.FS, error) {
	fsys := make(fstest.MapFS, len(contents))

	for path, content := range contents {
		fsys[path] = &fstest.MapFile{Data: []byte(content)}
	}

	return func() (fs.FS, error) { return fsys, nil }
}

// named returns a Set's Files over an in-memory folder holding the paths given, all empty.
func named(paths ...string) func() (fs.FS, error) {
	contents := make(map[string]string, len(paths))

	for _, path := range paths {
		contents[path] = ""
	}

	return files(contents)
}

// lockedFS is an in-memory folder whose subfolder locked can't be read, as another user's can't.
type lockedFS struct {
	fstest.MapFS

	locked string
}

// ReadDir reads the folder name, unless it's the locked one.
func (f lockedFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == f.locked {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}

	return f.MapFS.ReadDir(name)
}

// folder returns a Set's Files over the folder dir on disk.
func folder(dir string) func() (fs.FS, error) {
	return func() (fs.FS, error) { return os.DirFS(dir), nil }
}

// set returns a Postgres set called name holding one valid file.
func set(name string) migrate.Set {
	return migrate.Set{Name: name, Dialect: migrate.Postgres, Files: named("1_a.sql")}
}

// writeFile writes content to the file name in dir.
func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()

	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
}

// configMap lays dir out as Kubernetes mounts a ConfigMap holding contents by path: the files in a hidden folder named
// for the time, a ..data link to it, and a link through ..data per file or folder at its top level.
func configMap(t *testing.T, dir string, contents map[string]string) {
	t.Helper()

	const revision = "..2026_12_23_10_00_00.123456789"

	require.NoError(t, os.Mkdir(filepath.Join(dir, revision), 0o700))

	for name, content := range contents {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, revision, filepath.Dir(name)), 0o700))
		writeFile(t, filepath.Join(dir, revision), name, content)
	}

	entries, err := os.ReadDir(filepath.Join(dir, revision))
	require.NoError(t, err)

	link(t, revision, filepath.Join(dir, "..data"))

	for _, entry := range entries {
		link(t, filepath.Join("..data", entry.Name()), filepath.Join(dir, entry.Name()))
	}
}

// link makes a symbolic link at path to target.
func link(t *testing.T, target, path string) {
	t.Helper()

	require.NoError(t, os.Symlink(target, path))
}

// logBuffer holds what a test's logger wrote.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// newLog returns a logger accepting level and above, and what it writes.
func newLog(level slog.Level) (*slog.Logger, *logBuffer) {
	log := &logBuffer{}

	return slog.New(slog.NewJSONHandler(log, &slog.HandlerOptions{Level: level})), log
}

// Write appends p.
func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.buf.Write(p)
}

// String returns every record as written.
func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.buf.String()
}

// records returns the records' attributes, level and message by key, without their times.
func (l *logBuffer) records(t *testing.T) []map[string]any {
	t.Helper()

	var got []map[string]any

	for line := range strings.Lines(l.String()) {
		var record map[string]any

		require.NoError(t, json.Unmarshal([]byte(line), &record))
		delete(record, slog.TimeKey)

		got = append(got, record)
	}

	return got
}

// messages returns the records' messages.
func (l *logBuffer) messages(t *testing.T) []string {
	t.Helper()

	var got []string

	for _, record := range l.records(t) {
		got = append(got, record[slog.MessageKey].(string))
	}

	return got
}

// connectFunc opens a pool on a database, whose connections call h's hooks unless h is nil. The caller closes the pool,
// then calls release, for what the pool doesn't close with it, unless it's nil.
type connectFunc func(t *testing.T, h *hooks) (db *sql.DB, release func())

// testDB is a database system the suite runs on.
type testDB struct {
	dialect migrate.Dialect

	// lockers is the lock choice a set for the system needs, nil for a built-in lock.
	lockers map[migrate.Dialect]migrate.Locker

	// create makes a new, empty database.
	create func(t *testing.T) connectFunc

	// tables is the query listing a database's tables.
	tables string

	// isDriverError reports whether err holds an error of the driver's own type.
	isDriverError func(err error) bool
}

// database is a new, empty database of a test's own.
type database struct {
	testDB

	connect connectFunc
}

// newDatabase makes a database for the test.
func (s testDB) newDatabase(t *testing.T) database {
	t.Helper()

	return database{testDB: s, connect: s.create(t)}
}

// set returns a set of the system's dialect over files, content by name.
func (s testDB) set(name string, contents map[string]string) migrate.Set {
	return migrate.Set{Name: name, Dialect: s.dialect, Files: files(contents)}
}

// migrator returns a Migrator that can run on the system.
func (s testDB) migrator(t *testing.T, p migrate.Params) *migrate.Migrator {
	t.Helper()

	return newMigrator(t, migrate.Settings{Lockers: s.lockers}, p)
}

// up applies set to db with a plain Migrator and requires it to succeed.
func (s testDB) up(t *testing.T, db *sql.DB, set migrate.Set) migrate.Result {
	t.Helper()

	res, err := s.migrator(t, migrate.Params{}).Up(t.Context(), db, set)
	require.NoError(t, err)

	return res
}

// newMigrator returns a Migrator built from s and p.
func newMigrator(t *testing.T, s migrate.Settings, p migrate.Params) *migrate.Migrator {
	t.Helper()

	m, err := migrate.New(s, p)
	require.NoError(t, err)

	return m
}

// lockers returns a Settings' Lockers giving d the lock l.
func lockers(d migrate.Dialect, l migrate.Locker) map[migrate.Dialect]migrate.Locker {
	m := make(map[migrate.Dialect]migrate.Locker)
	m[d] = l

	return m
}

// open opens a pool on the database, closed with the test and limited to one connection, so a run needing a second would
// hang.
func (d database) open(t *testing.T) *sql.DB {
	t.Helper()

	return d.openHooked(t, nil)
}

// openHooked opens a pool as open does, whose connection calls h's hooks.
func (d database) openHooked(t *testing.T, h *hooks) *sql.DB {
	t.Helper()

	db, release := d.connect(t, h)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		_ = db.Close()

		if release != nil {
			release()
		}
	})

	return db
}

// tableNames returns the names of the database's tables, sorted.
func (d database) tableNames(t *testing.T) []string {
	t.Helper()

	names := query[string](t, d.open(t), d.tables)
	slices.Sort(names)

	return names
}

// recorded returns the versions the version table called table holds, in the order they were applied, without the 0
// goose starts it with.
func (d database) recorded(t *testing.T, table string) []int64 {
	t.Helper()

	return query[int64](t, d.open(t), "SELECT version_id FROM "+table+" WHERE version_id > 0 ORDER BY id")
}

// queryer is a pool or one connection.
type queryer interface {
	QueryContext(ctx context.Context, stmt string, args ...any) (*sql.Rows, error)
}

// query returns the values of the one column stmt selects.
func query[T any](t *testing.T, db queryer, stmt string) []T {
	t.Helper()

	rows, err := db.QueryContext(t.Context(), stmt)
	require.NoError(t, err)

	defer rows.Close()

	var got []T

	for rows.Next() {
		var v T

		require.NoError(t, rows.Scan(&v))
		got = append(got, v)
	}

	require.NoError(t, rows.Err())

	return got
}

// exec runs stmt on db.
func exec(t *testing.T, db *sql.DB, stmt string) {
	t.Helper()

	_, err := db.ExecContext(t.Context(), stmt)
	require.NoError(t, err)
}

// up returns a migration file running statements.
func up(statements ...string) string {
	return "-- +goose Up\n" + strings.Join(statements, "\n") + "\n"
}

// table returns a migration file creating the table name.
func table(name string) string {
	return up(createTable(name))
}

// ownTransaction returns a migration file running statements outside goose's transaction, for them to begin their own.
func ownTransaction(statements ...string) string {
	return "-- +goose NO TRANSACTION\n" + up(statements...)
}

// createTable returns the statement creating the table name, on every system.
func createTable(name string) string {
	return "CREATE TABLE " + name + " (id INTEGER NOT NULL PRIMARY KEY, body VARCHAR(100));"
}

// sqliteDB returns SQLite in memory, which has no built-in lock and runs under -short.
func sqliteDB() testDB {
	return testDB{
		dialect: migrate.SQLite,
		lockers: lockers(migrate.SQLite, migrate.NoLock{}),
		tables:  "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'",
		create: func(t *testing.T) connectFunc {
			t.Helper()

			// An in-memory database with a name lasts while a connection to it is open, so one of its own keeps it.
			connector, err := sqlite.NewConnector("file:" + rand.Text() + "?mode=memory&cache=shared")
			require.NoError(t, err)

			keeper := sql.OpenDB(connector)

			t.Cleanup(func() { _ = keeper.Close() })

			require.NoError(t, keeper.PingContext(t.Context()))

			return func(_ *testing.T, h *hooks) (*sql.DB, func()) {
				return sql.OpenDB(h.wrap(connector)), nil
			}
		},
		isDriverError: func(err error) bool {
			_, ok := errors.AsType[*sqlite.Error](err)

			return ok
		},
	}
}

// hooks are called as a connection works, for a test to act at an exact point of a run on any system.
type hooks struct {
	// beforeExec is called with each statement about to be executed, which fails with the error it returns.
	beforeExec func(stmt string) error

	// beforeQuery is called with each query about to be run, which fails with the error it returns.
	beforeQuery func(stmt string) error

	// afterCommit is called once each transaction has committed.
	afterCommit func()
}

// wrap returns c, calling h's hooks unless h is nil.
func (h *hooks) wrap(c driver.Connector) driver.Connector {
	if h == nil {
		return c
	}

	return &hookedConnector{Connector: c, hooks: h}
}

// hookedConnector opens connections that call its hooks.
type hookedConnector struct {
	driver.Connector

	hooks *hooks
}

// Connect opens a connection that calls the hooks.
func (c *hookedConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}

	return &hookedConn{Conn: conn, hooks: c.hooks}, nil
}

// hookedConn is a connection that calls its hooks, passing on the optional interfaces every driver under test has.
type hookedConn struct {
	driver.Conn

	hooks *hooks
}

// BeginTx begins a transaction whose commit calls the hook.
func (c *hookedConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}

	return &hookedTx{Tx: tx, hooks: c.hooks}, nil
}

// PrepareContext prepares stmt.
func (c *hookedConn) PrepareContext(ctx context.Context, stmt string) (driver.Stmt, error) {
	return c.Conn.(driver.ConnPrepareContext).PrepareContext(ctx, stmt)
}

// ExecContext calls the hook, then executes stmt.
func (c *hookedConn) ExecContext(ctx context.Context, stmt string, args []driver.NamedValue) (driver.Result, error) {
	if c.hooks.beforeExec != nil {
		if err := c.hooks.beforeExec(stmt); err != nil {
			return nil, err
		}
	}

	return c.Conn.(driver.ExecerContext).ExecContext(ctx, stmt, args)
}

// QueryContext calls the hook, then runs the query stmt.
func (c *hookedConn) QueryContext(ctx context.Context, stmt string, args []driver.NamedValue) (driver.Rows, error) {
	if c.hooks.beforeQuery != nil {
		if err := c.hooks.beforeQuery(stmt); err != nil {
			return nil, err
		}
	}

	return c.Conn.(driver.QueryerContext).QueryContext(ctx, stmt, args)
}

// hookedTx is a transaction that calls its hook once committed.
type hookedTx struct {
	driver.Tx

	hooks *hooks
}

// Commit commits, then calls the hook.
func (tx *hookedTx) Commit() error {
	if err := tx.Tx.Commit(); err != nil {
		return err
	}

	if tx.hooks.afterCommit != nil {
		tx.hooks.afterCommit()
	}

	return nil
}

// unusedDB returns a pool, and whether anything has connected through it.
func unusedDB(t *testing.T) (*sql.DB, *atomic.Bool) {
	t.Helper()

	c := &unusedConnector{}
	db := sql.OpenDB(c)

	t.Cleanup(func() { _ = db.Close() })

	return db, &c.used
}

// unusedConnector records whether it was asked to connect, and refuses.
type unusedConnector struct {
	used atomic.Bool
}

// Connect records that it was asked, and refuses.
func (c *unusedConnector) Connect(context.Context) (driver.Conn, error) {
	c.used.Store(true)

	return nil, errors.New("this database isn't to be used")
}

// Driver returns nil: nothing asks for it.
func (*unusedConnector) Driver() driver.Driver {
	return nil
}

// serverDB is a testDB on a server, with what a test needs to act on its sessions.
type serverDB struct {
	testDB

	// builtin is the lock the system has built in.
	builtin migrate.Locker

	// session is the query for the calling session's ID, and others the one for the IDs of every other session on the
	// calling session's database.
	session string
	others  string

	// kill is the format of the statement ending the session of an ID.
	kill string

	// sleep is the statement that takes a minute, longer than any test waits.
	sleep string
}

// hold takes the database's built-in lock on a session of its own, and returns that session's connection, released with
// the test.
func (s serverDB) hold(t *testing.T, d database) *sql.Conn {
	t.Helper()

	conn, err := d.open(t).Conn(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	locked, err := s.builtin.TryLock(t.Context(), conn)
	require.NoError(t, err)
	require.True(t, locked)

	return conn
}

// startRun runs set on a new pool on d in the background, and returns what the run logs and a function waiting for its
// result.
func (s serverDB) startRun(t *testing.T, d database, set migrate.Set) (*logBuffer, func() (migrate.Result, error)) {
	t.Helper()

	type outcome struct {
		res migrate.Result
		err error
	}

	logger, log := newLog(slog.LevelInfo)
	m := s.migrator(t, migrate.Params{Logger: logger})
	db := d.open(t)
	done := make(chan outcome, 1)

	go func() {
		res, err := m.Up(t.Context(), db, set)

		done <- outcome{res, err}
	}()

	return log, func() (migrate.Result, error) {
		select {
		case got := <-done:
			return got.res, got.err
		case <-time.After(30 * time.Second):
			return migrate.Result{}, errors.New("the run didn't end")
		}
	}
}

// waiting waits until a run says in log that it waits for the lock.
func waiting(t *testing.T, log *logBuffer) {
	t.Helper()

	require.Eventually(t, func() bool {
		return slices.Contains(log.messages(t), "waiting for the migration lock")
	}, 10*time.Second, 10*time.Millisecond)
}
