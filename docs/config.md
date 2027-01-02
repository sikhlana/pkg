# Configuration

[config/configvalidator/README.md](../config/configvalidator/README.md) and [config/configloader/README.md](../config/configloader/README.md) say how to validate and load a Config. This page says why the two modules are shaped that way. The full discussion, including the alternatives rejected, is in the add-config change's design.md under [openspec/changes](../openspec/changes).

## Two modules, not one

Every module with a Config validates it, but only apps load one. A single module doing both makes every module that only validates inherit viper's dependency tree (viper, fsnotify, afero, the file-format parsers) for nothing. So validation lives in `config/configvalidator`, whose only dependency is go-playground/validator, and loading in `config/configloader`, which apps import.

The key rules sit in `config/configvalidator` and the loader imports them: how a struct field maps to a key segment (`KeySegment`: its mapstructure name, its Go name when untagged, nothing when squashed, excluded when tagged `-` or unexported), which types decode themselves from text (`DecodesText`), what a map entry is named (`EntryName`: its text form, never a display `String`) and which options a field's mapstructure tag carries (`HasTagOption`). Error keys, env names, defaults and the unknown-key check all come from those functions, so the key in a validation error is always the key an operator would write in the file, and its env name follows from it. Duplicating them in the loader was rejected: the copies drift the first time one gains a case.

## A choice among backends: skip every section but the picked one

A Config that picks one of several backends (Redis or the process's memory, say) holds a section per backend, and may hold some it doesn't pick, so that environments differ by the choice alone. If the tag pass reached every section, a `required` rule in one that isn't picked would fail. Banning `required` outright would avoid that, at a cost to every module author.

Instead, each section is tagged `validate:"-"`, so the tag pass never enters it, and the module checks the picked one when it builds the backend, once something uses it. The backend's factory checks its section on its own, where its keys start at the section, and the module puts what it finds under the key the section sits at with `configvalidator.UnderKey(err, "queue", "main", "amqp")`, so the operator reads `queue.main.amqp.client.addrs`, a key they can write, not `client.addrs`.

cache's stores are the exception. cache builds a store for every declared instance as the app is built, used or not, so that a check across a store's instances, such as rediscache's for two with one key prefix, fails in every command. So a store checks its section when it opens, and only an instance something uses is opened. The store also puts the full key on each problem itself, such as `cache.sessions.redis.key_prefix`, since cache doesn't add it.

A `Validate` method that checks one of its own fields uses `configvalidator.ValidateField(&c, &c.AMQP)`. That runs the full check (tags, then `Validate` methods) on the field, with each violation under the field's key. `ValidateField` finds the field by address rather than taking its key as a string, so the key can't drift from the mapstructure tag, and it works with value receivers because both pointers point into the same copy.

## Where the search looks

An explicit config file is the only file read. Without one, the first file found wins, most specific place first: `config.<ext>` in the app's extra search directories, then `.<name>.<ext>` in the working directory, then `config.<ext>` in `$HOME/.config/<name>/`, `$HOME/.<name>/` and `/etc/<name>/`.

- **The working directory's file is named after the app,** so a project's unrelated `config.yaml` is never read. That's what lets it come ahead of the user's files, as a project-local `.golangci.yml` does.
- **The user's directories come before `/etc`.** With the first file winning, a system-wide file would otherwise shadow a user's own.
- **Only formats viper can decode are tried,** so a stray `config.ini` never stops the search.
- **`$HOME/.config` is used as written,** on macOS too, rather than `os.UserConfigDir()`, whose macOS answer is `~/Library/Application Support`.
- **A file that fails to parse is reported by format and position only.** Parsers quote what they choke on (dotenv quotes the whole line), and a typo beside a secret would put the secret in the error.

Viper's own search looks for one file name across directories, so the loader searches itself. It decodes the file it found itself too, with viper's decoders, and hands viper the settings: viper has no key for an empty map and takes a null one for a leaf, so a map entry the file leaves empty, for the environment to fill, would vanish without a word.

## Layering

The loader builds the config from three layers, each overriding the one before for the keys it sets: typed defaults, the config file and the environment.

Defaults are a value of the config type rather than a `func(*viper.Viper)`, so viper stays out of the API and a default can't name a key that doesn't exist. They go in through `SetDefault`, one leaf at a time, rather than by decoding the file and the environment over a copy of the defaults, because viper then resolves each key on its own:

- **A slice is replaced as a whole.** mapstructure decoding over a pre-filled slice keeps its elements and decodes each new one over the old one at its index, so a file's `hosts: [{name: x}]` over default hosts would inherit the first default's port.
- **A map merges entry by entry.** Default `labels.team` survives a file that sets only `labels.zone`.
- **A nil section stays nil.** Leaves under a nil pointer in the defaults get no default, so a section is only allocated when the file or the environment sets something in it.
- **Defaults are copied.** Viper keeps what `SetDefault` is given, so the loader deep-copies each default first. Otherwise the loaded config would share maps and slices with `Options.Defaults`, and changing one would change every later load.

## Env names, bound one by one

Viper only decodes keys it already knows about, and `AutomaticEnv` doesn't change that: it answers lookups for keys in the file or the defaults, so a leaf mentioned in neither is never read from the environment. Worse, with `AutomaticEnv` on, a variable named after a section (`MY_SVC_HTTP`) shadows every key beneath it.

So the loader walks the config type, computes every leaf's env name and binds each one explicitly with `BindEnv(key, name)`, with no `AutomaticEnv`, env prefix or key replacer. Viper reads exactly the names the walk computed and nothing else. Map entries come from the file and the defaults, and each entry's leaves come from the map's value type, so an entry's field the file omits is still settable. An entry that neither defines can't be created from the environment; there's no name to bind until something says the entry exists.

A single underscore separates segments, as operators expect, which makes names ambiguous: `http.read_timeout` and `http_read.timeout` both become `MY_SVC_HTTP_READ_TIMEOUT`. Rather than an unconventional double-underscore separator, every name goes into one map before anything is read, and a second key claiming a name fails the load naming both. The same check catches map entries from operator content such as `acme-corp` beside `acme_corp`, which surface at deploy time with both keys in the error.

## Values from files, and rotation

Container platforms mount secrets as files, and putting a secret in an environment variable leaks it to child processes and crash dumps. The loader used to answer that with a `_FILE` twin for every key: `<ENV>_FILE` named a file, read once during the load. That had two flaws. A file read once can't keep a rotating credential current, so every module that needed rotation grew a `*_file` field and its own reload code. And the twin made `x` beside `x_file` a collision, so `tls.key` couldn't sit beside `tls.key_file`. The twin is gone; the loader reads no file but the config file.

A value that may come from a file is a [config/configvalue](../config/configvalue) type instead. The operator chooses in the value itself: literal text, or a `file:` URI such as `file:///run/secrets/db`. The choice belongs to whoever deploys, not to whoever wrote the field, and a type rather than a struct tag means only fields built for it can take a file: a plain `string` can't silently end up holding a URI. RFC 8089's syntax, parsed by `net/url`, needs no escaping scheme of our own, and any other scheme stays a literal, which leaves room for `env:` or the like later.

There's no flag to turn watching on or off. Whether a rotation reaches anything depends on the consumer reading the value per use, such as in a per-connection hook, not on the operator: a flag on a value read once would do nothing, and leaving it off a value read per use would turn rotation off. Re-reading at most once per interval is cheap, so every opened file-backed value refreshes, and literals never change.

Files are opened lazily, by the module that uses the value, when it builds the thing that needs it. The loader decodes the field without reading its file, so a command that never runs a server never touches that server's TLS files, and a disabled section whose paths don't exist still loads. A missing file fails in the module that knows the value is needed. A module that keeps an existing `*_file` key working declares it as a configvalue `File`, whose text is always a path; a field holding a path used as a path, such as a socket or a directory, stays a plain string named `*_path`. `File` is kept for that exceptional case even though no module here uses it: tlsconfig, its first user, dropped its `_file` keys rather than carry two ways to set each certificate, and a new setting is a `Value`.

A `Value` holds a string, bytes, an int, a float64 or anything that decodes itself from text, so a number can come from a file too. Since a `Value` is a struct, an unquoted number in a config file (`limit: 5`) would reach it as a number and fail to decode; the loader turns a number or boolean headed for a struct that decodes itself from text into its text first. It leaves targets of a numeric kind, such as `slog.Level`, alone, because they already take the number as it is and their text forms may not accept one.

## Handing sections to modules with fx.Out

`configloader.Provide` provides the app's whole Config type. When that type embeds `fx.Out`, fx provides each field instead, so `httpserver.Config` and `audit.Config` reach their modules directly, with no adapter function per section. The embedded `Out` field has no exported fields, so it adds no keys or env names. Two sections of the same type need `name` tags, as any fx result would.

`configloader` is the one module without a `Module` variable: its provider is generic over the app's config type, and a variable can't be.

## Operator config and developer wiring

A value is operator config when the operator is the one who knows it: it differs between development, staging and production (addresses, credentials, allowed origins, a cheaper model in development, relaxed rate limits on staging), or it follows from infrastructure the operator runs (the pod memory behind a cache budget, the grace period behind a shutdown timeout). A value code or a client relies on for correctness is developer wiring even when it's a string: the key a handler reads the CSRF token under, the header a frontend sends it in, whether a call is safe to retry. The old test, "could an operator change it by editing config and restarting?", let exactly those through, because almost anything passes it. Tuning that's the same everywhere is wiring with a module default; dependency timeouts stay generous everywhere, because a request's deadline is what fails fast on a hot path, and every client here honours it.

Code declares what exists, and operator config configures and chooses only among it. Implicit local backends were the sharpest case: an operator could keep lock's leases in the process on a deployment of several replicas, and mutual exclusion would vanish without an error. With every backend, instance, job, queue and limiter declared at wiring time, a name the operator gives that nothing declared fails startup, and an unset choice can resolve to the only declared backend, since forgetting it no longer means silently using memory.

The one exception is [dialer](../dialer)'s section, whose names are the operator's: each entry under `dialers` defines a way out of the process, and a client's own `dialer` key names one. The rule is there so that a name code looks up always exists, and no code looks a dialer up; only another config key does. Declaring them would make a new bastion wait for a release, for a name whose only reader is the operator. What the rule protects still holds, because a client that names an entry that isn't there fails startup, and never falls back to a direct connection. What's lost is that a mistyped entry nobody uses goes unnoticed, which costs nothing, and its `backend` is still checked.

Developer settings arrive as one struct rather than a helper per knob: a router alone would have grown about sixteen pairs of helpers. Named instances carry them in the Spec their constructor already returns, beside the operator's Config, so settings can't name the wrong instance; singletons take a Settings struct through WithSettings.

## Byte sizes

An operator writes a byte size the way they'd say it: `64MiB`, `64MB`, or a number of bytes. Every operator-facing size is a [config/configsize](../config/configsize) `Bytes`, so the same text works for every module's key, and the key names what it measures (`max_size`, `memory`) rather than ending in `_bytes`, since the unit now travels in the value.

It's a field type, not a loader hook that parses units into every integer. A hook would need no module to change, but `concurrency: 16MiB` or `port: 1k` would load without complaint, and mapstructure hooks see types and values, never struct tags, so a tag couldn't mark which integers are sizes. The type has its own module rather than living in configvalue, whose job is literal-or-file values and whose consumers, the loader among them, would all pull in the parser, or in configloader, which would hand viper's dependency tree to every module with a size field.

`Bytes` is an `int64` underneath, with a pointer-receiver `UnmarshalText`. That keeps three things working without the loader or the validator changing: a number in a config file decodes straight into it, since the loader turns numbers into text only for struct targets; the loader's text hook hands it a string from the file or the environment; and validate tags such as `gte=0` and `lte=1073741824` compare the byte count, whatever form the operator wrote. A struct type would have lost the tags.

Parsing is go-humanize's `ParseBigBytes`: SI and IEC suffixes, the short forms Kubernetes users write (`64Mi`, `64M`), an optional `B`, any case, and fractions, multiplied exactly in `big.Rat`. Its sibling `ParseBytes` takes a fraction through float64 and loads `1.005KB` as 1004. docker/go-units ignores the `i`, so `16MB` and `16MiB` come out the same, and Kubernetes' `resource.Quantity` has no `B` suffix and brings apimachinery's dependency tree with it.

MB means 10^6 bytes and MiB 2^20, for every prefix, as in Kubernetes, so an operator gets exactly what they wrote and anyone who means binary writes the `i`. The older habit where MB means 2^20 would make `MB` and `MiB` the same size.

Two inputs go-humanize accepts are refused on top of it: a comma, because go-humanize drops commas as thousands separators and a decimal comma would load `1,5GiB` as 15 GiB, and anything past the int64 maximum. Empty text fails too, where weak decoding used to load `""` as zero, and a sign, a leading space or an unknown unit fails as go-humanize fails it. A fraction rounds down to whole bytes. A negative number in a file is a number rather than text, so it decodes, and the field's `gte=0` tag rejects it.

## What the loader logs

The loader reports through a `*slog.Logger` it's given: `Options.Logger`, or under fx the app's logger, which `log.Module` provides. It doesn't import `log`, since `*slog.Logger` is the standard library's type, and there's no cycle: `log` builds its logger from developer wiring alone, so the logger exists before any config is loaded.

It reports, at Info, which file it read or that the search found none, with the places searched, which answers the question the search raises on every start. At Debug it names each key set from the environment, and at Warn each unknown key it ignored, which turns `AllowUnknownKeys` from silently swallowing typos into flagging them. Records name keys, variables and paths, never values, the same rule errors follow, because config holds secrets. Failures aren't logged: they're the returned error, and logging them as well would report them twice.
