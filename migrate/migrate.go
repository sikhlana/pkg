// Package migrate applies SQL migrations with goose to any database reached through a *sql.DB. A [Set] is a named
// group of .sql files for one SQL dialect, read from any fs.FS, so an app's own files, a library's embedded ones and a
// folder on disk work alike, and each records its applied versions in a table of its own. A run holds a lock in the
// database it migrates, so replicas and overlapping deploys apply each file once.
//
// [Module] provides one [Migrator]. [Migrator.Up] applies one set to one database, and [Migrator.UpEach] applies sets
// to a list of databases found at run time, such as one per tenant. The runner [ProvideRunner] registers applies every
// database [ProvideDatabase] names; nothing migrates in a command that doesn't list it or call the Migrator.
package migrate
