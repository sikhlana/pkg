package migrate

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
)

// Dialect is the SQL dialect of a [Set]'s files, by goose's name for it. The constants are the ones this module is tested
// on. Any other goose knows, such as tidb or mssql, is passed on to goose untested, and needs a [Locker]. Aurora DSQL
// (dsql) isn't supported: it refuses a transaction mixing schema changes with other statements, which is how goose
// creates its version table here.
type Dialect string

const (
	// Postgres is the dialect of PostgreSQL.
	Postgres = Dialect(database.DialectPostgres)

	// MySQL is the dialect of MySQL.
	MySQL = Dialect(database.DialectMySQL)

	// SQLite is the dialect of SQLite.
	SQLite = Dialect(database.DialectSQLite3)
)

// DefaultTable is goose's own version table. A [Set] names it to continue the history of a database goose already
// migrates.
const DefaultTable = goose.DefaultTablename

const (
	// derivedPrefix starts the version table of a set that names none.
	derivedPrefix = DefaultTable + "_"

	// maxTableLen is the longest version table, Postgres's limit on an identifier.
	maxTableLen = 63

	// maxNameLen is the longest set name, so a derived table fits maxTableLen.
	maxNameLen = maxTableLen - len(derivedPrefix)
)

// lostAndFound is the folder at the root of an ext volume, which only root can read. A folder of migrations can be one.
const lostAndFound = "lost+found"

// Set is a named group of .sql migration files for one dialect, with a history of its own in each database it migrates.
type Set struct {
	// Name names the set in errors, logs, spans, metrics and its version table: lowercase letters, digits, "-" and "_",
	// at most 46 bytes. It's permanent once the set has run: under another name, the set would start a new history and
	// run its files again, unless Table names the old table.
	Name string

	// Dialect is the SQL the files are written in: [Postgres], [MySQL], [SQLite], or another goose knows, as [Dialect]
	// says.
	Dialect Dialect

	// Files returns the file system holding the .sql files at its top level, such as an embedded folder through
	// [fs.Sub], or [os.DirFS]. Each call of a method taking the set calls it once.
	Files func() (fs.FS, error)

	// Table is the set's version table: lowercase letters, digits and "_", not starting with a digit, at most 63 bytes.
	// Empty means goose_db_version_<name>, each "-" turned into "_". [DefaultTable] continues the history of a database
	// goose already migrates.
	Table string
}

// checkedSet is a [Set] that passed its checks, with what they found.
type checkedSet struct {
	name    string
	dialect Dialect
	table   string
	fsys    fs.FS

	// store is goose's access to the version table.
	store database.Store

	// head is the newest version among the files.
	head int64
}

// Check returns an error unless the set can run, checking everything that needs no database, so a test can call it: the
// name ([ErrInvalidName]), the dialect ([ErrUnknownDialect]), the table ([ErrInvalidTable]) and the files
// ([ErrInvalidFile], [ErrDuplicateVersion], [ErrNoMigrations]), or the error Files returned. Every problem is reported,
// joined, each naming the set and each file its path. Other files, such as a README, hidden folders and a volume's
// lost+found are left alone. It doesn't parse the SQL: a run parses every pending file before it applies the first.
func (s Set) Check() error {
	_, err := s.check()

	return err
}

// check runs [Set.Check]'s checks and returns what they found.
func (s Set) check() (checkedSet, error) {
	checked := checkedSet{name: s.Name, dialect: s.Dialect, table: s.table()}
	errs := []error{s.checkName(), s.checkTable()}

	store, err := database.NewStore(database.Dialect(s.Dialect), checked.table)
	if err != nil {
		errs = append(errs, fmt.Errorf("%w: set %q: %q", ErrUnknownDialect, s.Name, string(s.Dialect)))
	}

	fsys, head, err := s.checkFiles()
	errs = append(errs, err)

	checked.store, checked.fsys, checked.head = store, fsys, head

	return checked, errors.Join(errs...)
}

// table returns the set's version table.
func (s Set) table() string {
	return cmp.Or(s.Table, derivedPrefix+strings.ReplaceAll(s.Name, "-", "_"))
}

// checkName returns [ErrInvalidName] unless the set's name follows fxwiring's rule and leaves room for a derived table.
func (s Set) checkName() error {
	if len(s.Name) > maxNameLen {
		return fmt.Errorf("%w: set %q: longer than %d bytes", ErrInvalidName, s.Name, maxNameLen)
	}

	return wiring.CheckName(s.Name)
}

// checkTable returns [ErrInvalidTable] for a table goose couldn't write unquoted into its SQL on every database.
func (s Set) checkTable() error {
	invalid := func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' }

	if len(s.Table) > maxTableLen || strings.ContainsFunc(s.Table, invalid) ||
		s.Table != "" && s.Table[0] >= '0' && s.Table[0] <= '9' {
		return fmt.Errorf("%w: set %q: %q", ErrInvalidTable, s.Name, s.Table)
	}

	return nil
}

// checkFiles returns the set's file system and its newest version, or every problem with its files.
func (s Set) checkFiles() (fs.FS, int64, error) {
	if s.Files == nil {
		return nil, 0, fmt.Errorf("%w: set %q: no Files", ErrNoMigrations, s.Name)
	}

	fsys, err := s.Files()
	if err != nil {
		return nil, 0, fmt.Errorf("opening the files of set %q: %w", s.Name, err)
	}

	versions := make(map[int64][]string)

	var (
		errs  []error
		visit fs.WalkDirFunc
	)

	visit = func(name string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && name != "." && (strings.HasPrefix(d.Name(), ".") || name == lostAndFound):
			return fs.SkipDir
		case d.IsDir():
			return nil
		case linksToFolder(fsys, name, d):
			return fs.WalkDir(fsys, name, visit)
		}

		version, problem := checkFile(name)

		switch {
		case problem != "":
			errs = append(errs, fmt.Errorf("%w: set %q: %s: %s", ErrInvalidFile, s.Name, name, problem))
		case version != 0:
			versions[version] = append(versions[version], name)
		}

		return nil
	}

	err = fs.WalkDir(fsys, ".", visit)

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, 0, fmt.Errorf("%w: set %q: %w", ErrNoMigrations, s.Name, err)
	case err != nil:
		return nil, 0, fmt.Errorf("reading the files of set %q: %w", s.Name, err)
	case len(versions) == 0 && len(errs) == 0:
		return nil, 0, fmt.Errorf("%w: set %q", ErrNoMigrations, s.Name)
	}

	var head int64

	for _, version := range slices.Sorted(maps.Keys(versions)) {
		head = version

		if names := versions[version]; len(names) > 1 {
			errs = append(errs, fmt.Errorf("%w: set %q: %d: %s",
				ErrDuplicateVersion, s.Name, version, strings.Join(names, ", ")))
		}
	}

	return fsys, head, errors.Join(errs...)
}

// linksToFolder reports whether the entry d at name is a link to a folder whose files the check reads, as it does a real
// folder's: a ConfigMap with a file in a subfolder is mounted with one, which a walk doesn't follow. A hidden link,
// or one further inside, isn't one of these, so a cycle of links ends.
func linksToFolder(fsys fs.FS, name string, d fs.DirEntry) bool {
	if d.Type()&fs.ModeSymlink == 0 || path.Dir(name) != "." || strings.HasPrefix(name, ".") {
		return false
	}

	info, err := fs.Stat(fsys, name)

	return err == nil && info.IsDir()
}

// checkFile returns the version of the migration file at name, 0 for a file that isn't one, or what's wrong with it.
// goose's own rules decide which names carry a version, so the check and a run can't disagree.
func checkFile(name string) (int64, string) {
	ext := path.Ext(name)

	if !strings.EqualFold(ext, ".sql") {
		_, err := goose.NumericComponent(name)

		if err == nil && path.Dir(name) == "." && !strings.HasSuffix(name, "_test.go") {
			return 0, "migrations written in Go aren't supported"
		}

		return 0, ""
	}

	if path.Dir(name) != "." {
		return 0, "in a subfolder, which goose doesn't read; take the folder off with fs.Sub"
	}

	version, err := goose.NumericComponent(name)
	if err != nil {
		return 0, err.Error()
	}

	return version, ""
}

// checkSets checks each of the sets given to one database, and that they fit it together: at least one, distinct names
// and version tables, and one dialect. Every problem is reported, joined.
func checkSets(sets []Set) ([]checkedSet, error) {
	if len(sets) == 0 {
		return nil, fmt.Errorf("%w: no sets", ErrNothingToMigrate)
	}

	var errs []error

	checked := make([]checkedSet, 0, len(sets))

	for _, s := range sets {
		c, err := s.check()
		errs = append(errs, err)

		for _, earlier := range checked {
			switch {
			case c.name == earlier.name:
				errs = append(errs, fmt.Errorf("%w: %q is given twice", ErrDuplicateSet, c.name))
			case c.table == earlier.table:
				errs = append(errs, fmt.Errorf("%w: %q and %q share the version table %s",
					ErrDuplicateSet, earlier.name, c.name, c.table))
			}
		}

		if len(checked) > 0 && c.dialect != checked[0].dialect {
			errs = append(errs, fmt.Errorf("%w: set %q is %s and set %q is %s",
				ErrMixedDialects, checked[0].name, checked[0].dialect, c.name, c.dialect))
		}

		checked = append(checked, c)
	}

	return checked, errors.Join(errs...)
}
