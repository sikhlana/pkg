# configvalue

Config field types whose value the operator gives in the config itself or in a file, chosen in the value, and a reloader that keeps file-backed values current as their files change. Loading a config reads no files: the module that uses a value opens it.

## Configuration

`configvalue` has no Config of its own. Its types are fields in other modules' Configs, and an operator sets them like any other key, from the config file or the environment. What the text of each type means:

| Type | Text | Result |
|------|------|--------|
| Value | file:///run/secrets/db | backed by /run/secrets/db |
| Value | file:/run/secrets/db | backed by /run/secrets/db, RFC 8089's minimal form |
| Value | file://localhost/run/secrets/db | backed by /run/secrets/db |
| Value | file:///run/my%20secrets/db | backed by /run/my secrets/db |
| Value | file://etc/secret | fails the load: a host is almost always a typo for file:/// |
| Value | file:secrets/db | fails the load: RFC 8089 has no relative form |
| Value | file:///run/secrets/db?watch=1, or with a #fragment | fails the load |
| Value | hunter2, https://example.com/token | the literal text, decoded by the field's type |
| File | /run/secrets/token | backed by /run/secrets/token; File is for exceptional cases, see below |
| File | secrets/token | backed by secrets/token, resolved against the working directory when opened |
| File | file:///run/secrets/token | backed by a relative path of that name: a File's text is always a path |
| Either | empty text | unset |

A new setting should be a Value: the operator then chooses between a literal and a file. File exists for exceptional cases, such as a module that must keep an existing `*_file` key working, and no module in this repo uses it today.

The scheme is matched case-insensitively. A literal that genuinely starts with `file:` is read as a URI, so give such a value from a file instead; a URI that breaks the rules above fails the load naming the key.

A literal decodes when the config loads, so a malformed one fails the load naming the key and the type, never the literal. Through `config/configloader`, an unquoted number in the config file, such as `limit: 5`, sets an Int or Float as its text does from the environment. A file isn't read, or even checked, until the module opens the value.

## Exported Members

| Name | Description |
|------|-------------|
| Value | A config value given as a literal or a file URI. T is a string, a []byte, an int, a float64, or a type whose pointer implements encoding.TextUnmarshaler. The zero Value is unset. |
| String | An alias for Value[string], such as a password. |
| Bytes | An alias for Value[[]byte], bytes as they are, such as a key. |
| Int | An alias for Value[int], a base-10 integer. |
| Float | An alias for Value[float64]. |
| File | A config value read from a file, whose text is always a path. For exceptional cases, such as a module that must keep an existing \*_file key working; a new setting should be a Value with a file: URI. |
| Literal | Returns a Value holding a literal, for defaults and code that builds configs. |
| FromPath | Returns a File backed by a path, for defaults and code that builds configs. For exceptional cases, as File is. |
| Value.IsSet | Reports whether the value holds a literal or a path. File.IsSet does the same for a path. |
| Value.Path | Returns the backing file and true, or false for a literal or an unset value. File.Path returns the path as it was given. |
| Value.String | Returns the backing path, or [redacted] for a literal. File.String returns the path. |
| Value.GoString | Returns what String does, so %#v shows no literal either. A Value in a struct's unexported field, where fmt calls no methods, shows an address in place of the literal. |
| Value.LogValue | Logs the value as String does, so a record never contains a literal. File.LogValue logs the path. |
| Value.UnmarshalText | Sets the value from config text, by the rules in Configuration. File.UnmarshalText takes the text as a path. |
| Value.Open | Opens the value, decoding a file's contents by type: a string, int, float64 or text-decoded type with trailing CR and LF removed, a []byte as it is. A literal is returned as it is and never changes. File.Open does the same. |
| Open | Opens several sources as one value, parsing all their contents together with the given parse function, such as a certificate and its key. A literal source gives its original text, its bytes, the text of a number, or its text form. |
| Source | One input to Open: any Value or File. Sealed. |
| Options | Developer wiring for opening: Name labels records, Attrs are added to every record, Logger receives them (nil discards), Interval sets the least time between checks, Check rejects a refreshed value, Describe names a value in records. |
| DefaultInterval | 30 seconds, the interval when Options.Interval is zero. |
| Reloader | Holds an opened value and keeps it current. Safe for concurrent use. |
| Reloader.Get | Returns the current value, first re-reading the files when the interval has passed and no other caller is checking. It never waits. A []byte it returns is shared and read-only. |
| ErrInvalidFileURI | A file URI with a host, user info, a relative path, a query or a fragment. |
| ErrInvalidValue | A literal, or a file's contents, that doesn't decode as the value's type. Names the type, never the text. |
| ErrUnsupportedType | A value whose type is none of string, []byte, int, float64 and a type that decodes itself from text, or a literal source to Open that gives no bytes. Names the type. |
| ErrUnset | Opening a value that nothing set. |
| ErrFileTooLarge | A file larger than 1 MiB. |
| ErrNegativeInterval | Opening with a negative Options.Interval. |

Every error from opening names every file path opened and still matches its cause, such as `fs.ErrNotExist`. No error or record contains a literal or any part of a file's contents, as long as a parse function's errors don't.

A refresh that can't read a file, finds one too large, or finds contents that don't parse or fail Check keeps the last good value and tries again after the interval. Contents that failed are reported at Warn once and not parsed again until they change; a file that can't be read is reported at every check. Several sources refresh as one, so a certificate rewritten before its key never produces a mixed pair.

## Usage

### Standalone

Declare the field as a Value, and the operator chooses where it comes from:

```go
type Config struct {
	Password configvalue.String `mapstructure:"password"`
}
```

```bash
MY_SVC_PASSWORD=hunter2                    # a literal
MY_SVC_PASSWORD=file:///run/secrets/db     # a file, kept current as it rotates
```

### In a module

Open the value in the constructor, so a missing file fails startup, and call `Get` where the value is used:

```go
func New(p Params) (*Client, error) {
	password, err := p.Config.Password.Open(configvalue.Options[string]{
		Name:   "db password",
		Logger: p.Logger,
	})
	if err != nil {
		return nil, fmt.Errorf("opening db password: %w", err)
	}

	cfg, err := pgxpool.ParseConfig(p.Config.DSN)
	if err != nil {
		return nil, err
	}

	cfg.BeforeConnect = func(ctx context.Context, cc *pgx.ConnConfig) error {
		cc.Password = password.Get(ctx)

		return nil
	}

	// ...
}
```

`Get` re-reads the file at most once per interval, so calling it per use is cheap. A value read once and kept, such as a password baked into a DSN handed to `sql.Open`, never sees a rotation.

To open several values as one, such as a certificate and its key that rotate together, use `Open` with a parse function over all their contents:

```go
pair, err := configvalue.Open(func(c [][]byte) (*tls.Certificate, error) {
	cert, err := tls.X509KeyPair(c[0], c[1])

	return &cert, err
}, configvalue.Options[*tls.Certificate]{Name: "tls key pair", Logger: logger}, cfg.Cert, cfg.Key)
```

### With fx

`configvalue` has no Module: it starts nothing, and refreshing happens in the calls to `Get`. Its types load through `config/configloader` like any other field.
