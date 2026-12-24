package migrate_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/migrate"
)

func TestSetCheckFiles(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		files func() (fs.FS, error)
		want  []error
		// texts are what the error names.
		texts []string
	}{
		"versioned files": {files: named("1_a.sql", "20260101000000_b.sql", "003_c.sql")},
		"no version": {
			files: named("1_a.sql", "add_orders.sql"),
			want:  []error{migrate.ErrInvalidFile},
			texts: []string{"add_orders.sql"},
		},
		"version zero": {
			files: named("1_a.sql", "0_zero.sql"),
			want:  []error{migrate.ErrInvalidFile},
			texts: []string{"0_zero.sql"},
		},
		"no name after a version": {
			files: named("2_a.sql", "1.sql"),
			want:  []error{migrate.ErrInvalidFile},
			texts: []string{" 1.sql"},
		},
		"upper-case extension": {
			files: named("2_b.sql", "1_a.SQL"),
			want:  []error{migrate.ErrInvalidFile},
			texts: []string{"1_a.SQL"},
		},
		"subfolder": {
			files: named("1_a.sql", "routines/3_trigger.sql"),
			want:  []error{migrate.ErrInvalidFile},
			texts: []string{"routines/3_trigger.sql", "fs.Sub"},
		},
		"versioned Go file": {
			files: named("1_a.sql", "2_seed.go"),
			want:  []error{migrate.ErrInvalidFile},
			texts: []string{"2_seed.go"},
		},
		"version used twice": {
			files: named("1_a.sql", "2_b.sql", "002_c.sql"),
			want:  []error{migrate.ErrDuplicateVersion},
			texts: []string{"2_b.sql", "002_c.sql"},
		},
		"other files": {files: files(map[string]string{
			"1_a.sql": "", "README.md": "", ".gitkeep": "", "helpers.go": "", "routines/notes.txt": "",
			".git/2_old.sql": "", "1_a_test.go": "",
		})},
		"every problem at once": {
			files: named("add_orders.sql", "2_a.sql", "2_b.sql", "routines/3_c.sql"),
			want:  []error{migrate.ErrInvalidFile, migrate.ErrDuplicateVersion},
			texts: []string{"add_orders.sql", "2_a.sql", "2_b.sql", "routines/3_c.sql"},
		},
		"empty folder":     {files: named(), want: []error{migrate.ErrNoMigrations}},
		"only other files": {files: named("README.md"), want: []error{migrate.ErrNoMigrations}},
		"no folder": {
			files: folder(filepath.Join(t.TempDir(), "missing")),
			want:  []error{migrate.ErrNoMigrations},
		},
		"no Files":        {want: []error{migrate.ErrNoMigrations}},
		"embedded folder": {files: outboxMigrations},
		"embedded, not trimmed": {
			files: func() (fs.FS, error) { return outboxFiles, nil },
			want:  []error{migrate.ErrInvalidFile},
			texts: []string{"testdata/outbox/1_create_outbox.sql", "fs.Sub"},
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := migrate.Set{Name: "app", Dialect: migrate.Postgres, Files: test.files}.Check()

			if len(test.want) == 0 {
				require.NoError(t, err)

				return
			}

			for _, want := range test.want {
				require.ErrorIs(t, err, want)
			}

			for _, text := range append(test.texts, `"app"`) {
				assert.ErrorContains(t, err, text)
			}
		})
	}
}

func TestSetCheckAcceptsAnEmptySubfolder(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, dir, "1_a.sql", "")
	require.NoError(t, os.Mkdir(filepath.Join(dir, "routines"), 0o700))

	assert.NoError(t, migrate.Set{Name: "app", Dialect: migrate.Postgres, Files: folder(dir)}.Check())
}

func TestSetCheckAcceptsAConfigMapMount(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	configMap(t, dir, map[string]string{"1_a.sql": "", "2_b.sql": ""})

	assert.NoError(t, migrate.Set{Name: "app", Dialect: migrate.Postgres, Files: folder(dir)}.Check())
}

// A ConfigMap whose items put a file in a subfolder mounts that subfolder as a link, which a walk doesn't follow.
func TestSetCheckRefusesALinkedSubfolder(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	configMap(t, dir, map[string]string{"1_a.sql": "", "routines/3_trigger.sql": ""})

	err := migrate.Set{Name: "app", Dialect: migrate.Postgres, Files: folder(dir)}.Check()

	require.ErrorIs(t, err, migrate.ErrInvalidFile)
	require.ErrorContains(t, err, " routines/3_trigger.sql: ")
	assert.NotContains(t, err.Error(), "..data", "the hidden folder itself is left alone")
}

func TestSetCheckLeavesOtherLinksAlone(t *testing.T) {
	t.Parallel()

	outside := t.TempDir()
	writeFile(t, outside, "notes.txt", "")
	link(t, outside, filepath.Join(outside, "itself"))

	dir := t.TempDir()
	writeFile(t, dir, "1_a.sql", "")
	link(t, outside, filepath.Join(dir, "docs"))
	link(t, "missing", filepath.Join(dir, "nowhere"))

	hidden := t.TempDir()
	writeFile(t, hidden, "2_old.sql", "")
	link(t, hidden, filepath.Join(dir, ".old"))

	assert.NoError(t, migrate.Set{Name: "app", Dialect: migrate.Postgres, Files: folder(dir)}.Check())
}

func TestSetCheckEndsOnALinkCycle(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, dir, "1_a.sql", "")
	link(t, ".", filepath.Join(dir, "itself"))

	err := migrate.Set{Name: "app", Dialect: migrate.Postgres, Files: folder(dir)}.Check()

	require.ErrorIs(t, err, migrate.ErrInvalidFile)
	require.ErrorContains(t, err, " itself/1_a.sql: ")
	assert.NotContains(t, err.Error(), "itself/itself")
}

// A volume's root holds a lost+found only root can read.
func TestSetCheckAcceptsAVolumesRoot(t *testing.T) {
	t.Parallel()

	check := func(locked string) error {
		fsys := lockedFS{MapFS: fstest.MapFS{"1_a.sql": {}, locked + "/2_b.sql": {}}, locked: locked}

		return migrate.Set{
			Name:    "app",
			Dialect: migrate.Postgres,
			Files:   func() (fs.FS, error) { return fsys, nil },
		}.Check()
	}

	require.NoError(t, check("lost+found"))

	err := check("routines")
	require.ErrorIs(t, err, fs.ErrPermission, "any other folder may hold migrations")
	require.ErrorContains(t, err, "routines")

	require.ErrorIs(t, check("routines/lost+found"), fs.ErrPermission, "it's only a volume's at the top level")
}

func TestSetCheckReturnsTheErrorOfFiles(t *testing.T) {
	t.Parallel()

	errBroken := errors.New("broken")
	broken := func() (fs.FS, error) { return nil, errBroken }

	err := migrate.Set{Name: "outbox", Dialect: migrate.Postgres, Files: broken}.Check()

	require.ErrorIs(t, err, errBroken)
	require.ErrorContains(t, err, `"outbox"`)
	assert.NotErrorIs(t, err, migrate.ErrNoMigrations)
}

func TestSetCheckFields(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		change func(s *migrate.Set)
		want   error
		text   string
	}{
		"hyphens, digits and underscores": {change: func(s *migrate.Set) { s.Name = "my-app_2" }},
		"longest name":                    {change: func(s *migrate.Set) { s.Name = strings.Repeat("a", 46) }},
		"no name":                         {change: func(s *migrate.Set) { s.Name = "" }, want: migrate.ErrInvalidName},
		"upper-case name": {
			change: func(s *migrate.Set) { s.Name = "Outbox" },
			want:   migrate.ErrInvalidName,
			text:   "Outbox",
		},
		"name too long": {
			change: func(s *migrate.Set) { s.Name = strings.Repeat("a", 47) },
			want:   migrate.ErrInvalidName,
			text:   strings.Repeat("a", 47),
		},
		"goose's table": {change: func(s *migrate.Set) { s.Table = migrate.DefaultTable }},
		"longest table": {change: func(s *migrate.Set) { s.Table = strings.Repeat("t", 63) }},
		"mixed-case table": {
			change: func(s *migrate.Set) { s.Table = "Goose" },
			want:   migrate.ErrInvalidTable,
			text:   "Goose",
		},
		"table with a digit": {
			change: func(s *migrate.Set) { s.Table = "1table" },
			want:   migrate.ErrInvalidTable,
			text:   "1table",
		},
		"table in a schema": {
			change: func(s *migrate.Set) { s.Table = "a.b" },
			want:   migrate.ErrInvalidTable,
			text:   "a.b",
		},
		"table holding SQL": {
			change: func(s *migrate.Set) { s.Table = "a;b" },
			want:   migrate.ErrInvalidTable,
			text:   "a;b",
		},
		"table too long": {
			change: func(s *migrate.Set) { s.Table = strings.Repeat("t", 64) },
			want:   migrate.ErrInvalidTable,
		},
		"MySQL":               {change: func(s *migrate.Set) { s.Dialect = migrate.MySQL }},
		"SQLite":              {change: func(s *migrate.Set) { s.Dialect = migrate.SQLite }},
		"another goose knows": {change: func(s *migrate.Set) { s.Dialect = "tidb" }},
		"unknown dialect": {
			change: func(s *migrate.Set) { s.Dialect = "oracle" },
			want:   migrate.ErrUnknownDialect,
			text:   "oracle",
		},
		"no dialect": {change: func(s *migrate.Set) { s.Dialect = "" }, want: migrate.ErrUnknownDialect},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := set("app")
			test.change(&s)

			err := s.Check()

			if test.want == nil {
				require.NoError(t, err)

				return
			}

			require.ErrorIs(t, err, test.want)
			assert.ErrorContains(t, err, test.text)
		})
	}
}

func TestSetCheckReportsFieldsAndFilesTogether(t *testing.T) {
	t.Parallel()

	err := migrate.Set{Name: "Outbox", Dialect: "oracle", Table: "a.b", Files: named("add_orders.sql")}.Check()

	require.ErrorIs(t, err, migrate.ErrInvalidName)
	require.ErrorIs(t, err, migrate.ErrUnknownDialect)
	require.ErrorIs(t, err, migrate.ErrInvalidTable)
	assert.ErrorIs(t, err, migrate.ErrInvalidFile)
}

func TestSetCheckCallsFilesOnce(t *testing.T) {
	t.Parallel()

	calls := 0
	open := named("1_a.sql")
	s := migrate.Set{Name: "app", Dialect: migrate.Postgres, Files: func() (fs.FS, error) {
		calls++

		return open()
	}}

	require.NoError(t, s.Check())
	assert.Equal(t, 1, calls)
}

func TestSetsOnOneDatabase(t *testing.T) {
	t.Parallel()

	withTable := func(name, table string) migrate.Set {
		s := set(name)
		s.Table = table

		return s
	}

	mysqlSet := set("audit")
	mysqlSet.Dialect = migrate.MySQL

	unversioned := set("audit")
	unversioned.Files = named("add_orders.sql")

	tests := map[string]struct {
		sets  []migrate.Set
		want  error
		texts []string
	}{
		"different sets": {sets: []migrate.Set{set("outbox"), set("app")}},
		"goose's table":  {sets: []migrate.Set{set("outbox"), withTable("app", migrate.DefaultTable)}},
		"one name": {
			sets:  []migrate.Set{set("app"), withTable("app", "other")},
			want:  migrate.ErrDuplicateSet,
			texts: []string{`"app"`},
		},
		"one table": {
			sets:  []migrate.Set{withTable("a", "shared"), withTable("b", "shared")},
			want:  migrate.ErrDuplicateSet,
			texts: []string{`"a"`, `"b"`, "shared"},
		},
		"one table, named": {
			sets:  []migrate.Set{set("a"), withTable("b", "goose_db_version_a")},
			want:  migrate.ErrDuplicateSet,
			texts: []string{`"a"`, `"b"`},
		},
		"one derived table": {
			sets:  []migrate.Set{set("a-b"), set("a_b")},
			want:  migrate.ErrDuplicateSet,
			texts: []string{`"a-b"`, `"a_b"`},
		},
		"two dialects": {
			sets:  []migrate.Set{set("app"), mysqlSet},
			want:  migrate.ErrMixedDialects,
			texts: []string{`"app"`, "postgres", `"audit"`, "mysql"},
		},
		"a refused set": {
			sets:  []migrate.Set{set("app"), unversioned},
			want:  migrate.ErrInvalidFile,
			texts: []string{`"audit"`, "add_orders.sql"},
		},
		"no sets": {want: migrate.ErrNothingToMigrate},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := migrate.CheckSets(test.sets...)

			if test.want == nil {
				require.NoError(t, err)

				return
			}

			require.ErrorIs(t, err, test.want)

			for _, text := range test.texts {
				assert.ErrorContains(t, err, text)
			}
		})
	}
}
