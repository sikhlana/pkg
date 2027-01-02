# Design

## Context

See proposal.md for why. A method with its own type parameters needs `go 1.27` in go.mod, which every module here has. An
interface still can't declare one, which costs nothing here: every function that moves already takes a concrete type.

A parse of every module's non-test, hand-written code finds 335 package functions that take a value of a type their own package
declares, interfaces aside. 104 of them work on that value and move. The other 231 are constructors, fx helpers, options and the
rest of decision 1's list.

## Goals / Non-Goals

**Goals:**

- One rule says when a function is a method, and every module follows it, unexported functions included.
- A caller who has the value finds everything it does on it.

**Non-Goals:**

- Changing behaviour, error text, config or a wire format. Each body moves as it is, but for the receiver's name.
- Renaming anything beyond what the move makes redundant or ambiguous (decision 4).
- Keeping the removed functions as forwarding wrappers (decision 3).
- Test helpers. The rule leaves `_test.go` files out: some 200 helpers there take a struct of their own after `t`, which is how
  Go tests are written, and no consumer sees them. Tests change only to call what moved.
- A lint for the rule. Telling a constructor or an fx helper from any other function takes judgment, so a check would need a
  list of exceptions longer than the rule.
- Rewriting archived changes, which keep the history as it was.

## Decisions

### 1. The rule goes in the constitution, with what stays a function

Under Code standards, after Receivers:

```yaml
  - A function, exported or not, that works on a value of a concrete
    type its package declares is a method on that type, generic ones
    included (c.Remember(ctx, ...), not cache.Remember(ctx, c, ...)):
    since Go 1.27 a method takes its own type parameters. With several
    such values, the receiver is the one the function is about.
    docs/layout.md says why. These stay functions:
    - fx helpers: a function handed to fx as a constructor or invoke,
      a module's Provide, ProvideX, DeclareX, WithX and AsX functions
      and a helper they share, and fxwiring's Settings, AsSettings and
      FactoriesOf, which released modules call;
    - constructors, and the decoding half of a pair (UnmarshalFrame),
      since there's no value yet;
    - functional options, and entry points whose struct only carries
      the call's arguments (Run(ctx, Options)); a helper they hand it
      on to is a method on it;
    - NewContext and FromContext, shaped as the standard library's;
    - a function that has to match a signature, such as a hook or a
      case in a test suite's table;
    - one that Go or the receiver rule leaves no choice: it works on a
      single instantiation of a generic type, or needs a pointer to a
      type whose methods take values;
    - one that isn't about the value: it only calls it, as a callback,
      or only takes it along with what it works on;
    - anything in a _test.go file, where a helper takes t first and
      what it checks second. A testing/<module>test package's own
      files follow the rule.
```

The fx bullet covers functions, not every helper that returns an `fx.Option`: `Wiring.Declare` and `cachetest`'s `Fake.Option`
are methods and stay so. A function handed to fx has to stay one because fx reads its parameter types. As `(*Spec).httpSpec`,
llmclient's `httpSpec` would ask the graph for a `*Spec`, which nothing provides, and every named client would fail at startup;
`Spec`'s methods take pointers, so a value receiver isn't open either. httprestclient's `clientSpec` is the same. Of the
functions that would otherwise move, those two are the only ones handed to fx.

A helper that takes its caller's `Params` or `Options` has two shapes here today: `migrate`'s `pickedParams.groups` and the
release tool's `licence.Options.check` are methods, and publish's `lookUp` takes the options as an argument. The rule picks the
first.

The bullet on having no choice has one case of each kind. `crypt`'s `decode` takes an `Opened[[]byte]`, and a method can't be
declared on one instantiation. `httpproblem`'s `definedMembers` hands out pointers into a `Details`, whose methods take values
but for `UnmarshalJSON`.

The bullet on what isn't about the value is for `cli.Main` and `vulncheck.Scan`, which call the function they're given, and for
configvalidator's walk, which is over a `reflect.Value` and takes its path along, as httpopenapi's `enum`, `bound` and
`datetime` are over a schema and take its kind. Two that read like helpers are constructors: vulncheck's `runner` builds the
func its runners are, from a request, and llmclient's `structuredSchema` builds the schema for `T`, from the caller's when there
is one.

A function that turns one value into another shape is about that value and moves (`poolConfig`, `corsConfig`). One that
assembles a value from several parts is a constructor and stays (llmclienttest's `anthropicBody`, grpcserver's `builtins`).

Under "Choosing how to expose a type", item 4 would contradict the rule, so it becomes:

```yaml
  4. Plain function: stateless helpers that take no value of the
     package's own types, no fx involvement.
```

`docs/layout.md` gains a section with the reasons: what a value does is found on the value, untyped and typed operations read
alike, and functions were only ever the workaround for a limit Go no longer has.

### 2. fxwiring's generic helpers stay functions, for a different reason

`Settings`, `AsSettings` and `FactoriesOf` take a `Wiring`, whose other helpers are methods, and say that's because methods
can't take type parameters. They could be methods now. They stay functions because every released module built on fxwiring calls
them, and an app gets one fxwiring for all its modules: a release without the functions would stop the older modules in that app
compiling. Consumers never call them, so nobody gains from that.

Their godoc, fxwiring's README rows and `docs/wiring.md` give that reason instead.

### 3. The exported functions are replaced, not deprecated

The proposal's table is the whole mapping. Parameters keep their order, with the receiver taken out, and type inference works as
it did: `c.Remember` still infers `T` from its loader.

Names stay, with one exception. `EncodeCursor` becomes `Cursor.Encode`, since `cursor.EncodeCursor` says it twice.
`DecodeCursor` and `UnmarshalFrame` have no value yet and stay functions.

Keeping the functions as deprecated wrappers for a release was the alternative. It would spare `httpratelimit`'s users the joint
upgrade, at the price of 19 pass-through functions, two ways to write every call and a second breaking release to remove them.
Every caller gets a compile error that names the function, and each README's upgrade paragraph gives the call that replaces it.

### 4. What moves inside each module, and onto what

A type keeps the kind of receiver its methods already take. One with no methods yet takes the kind its function's parameter had,
except that a `Spec` takes a pointer, as in httprouter, httprestclient and llmclient, since it's large. A function keeps its
name unless it repeats the type's, or would sit confusingly beside a method that's there.

| Package | Functions, and the methods they become |
|---|---|
| cache | readThrough: Cache.readThrough; resolveStore: instanceDecl.resolveStore |
| llm/llmclient | httpClient: Params.untimedClient, taking the Spec; check: Response.check |
| http/httpauth/jwt | verifySignature: (*keySet).verifySignature |
| http/httppagination | encodePayload: cursorPayload.encode; encodeIf: CursorPage.encode, taking the *Cursor; normalise: Page.normalise |
| http/httprouter | install: (*Spec).install; corsConfig: CORSConfig.echoConfig; csrfConfig: CSRFConfig.echoConfig, each taking its settings |
| queue | decide, retry, backoff: on Policy; cloneMessage: Message.clone; checkEntries: Config.checkEntries |
| cmd/pkg/internal/docs | ReadReadme: Source.ReadReadme |
| cmd/pkg/internal/readme | Lint, lintLibrary, lintCommand, lintTitle, lintSections, lintConfiguration, lintUsage, lintTables: on *Document; isMembersTable: Table.isMembers; Write, Skeleton, librarySkeleton, commandSkeleton: on Place |
| tools/release/internal/check | run: Request.run |
| tools/release/internal/licence | packageFailures: pkg.failures |
| tools/release/internal/plan | Changed: Change.Modules; Select: Change.Select; Tools: Change.Tools |
| tools/release/internal/publish | lookUp, newRelease, skippedVersions, notes: on Options; run: RunnerParams.run |
| tools/release/internal/vulncheck | execute: Request.execute |
| amqp/amqpclient | checkConfig: Config.check; connectionSettings: (*Spec).connectionSettings |
| amqp/amqpqueue | validate: Config.validateSection |
| broadcast | frame: message.frame |
| cli | resolveBuildInfo: BuildInfo.resolve, on the linked one |
| fx/fxwiring | settingsType: Wiring.settingsType |
| config/configvalidator | prefix: path.prefix; comparePaths: path.compare |
| http/httpbroadcast | problems: Config.problems; validate: Config.validateSection |
| http/httpclient | transport: Settings.transport; withProxy: ProxyConfig.wrap |
| http/httphealth | config: Check.config |
| http/httpopenapi | applyRules: ruleSet.apply; applyRule: rule.apply |
| http/httpratelimit | setHeaders: Decision.setHeaders |
| http/httpvalidation | compareSegments: Segment.compare |
| migrate | upResult, failed: on checkedSet; confirm, createTable, logUpToDate: on history |
| mysql/mysqlclient | checkConfig: Config.check; driverConfig: (*Spec).driverConfig |
| postgres/postgresclient | checkConfig: Config.check; poolConfig: (*Spec).poolConfig |
| redis/redisbroadcast | validate: Config.validateSection |
| redis/rediscache | validate: Config.validateSection, taking the instance's name |
| redis/redisclient | checkConfig: Config.check; credentials: Config.credentials; universalOptions: Spec.universalOptions; uninstall: (*install).uninstall |
| redis/redislock | validate: Config.validateSection |
| schedule | apply: Job.apply; lateRunLock, entryLevel: on run; stopped: result.stopped |
| ssh/sshclient | readKey: Config.readKey |
| telemetry | uninstall: (*install).uninstall |
| testing/dialertest | guardedCall: (*guarded).call |
| testing/llmclienttest | openAIUsageOf: options.openAIUsage; writeAnthropicStart: options.writeAnthropicStart; writeData: openAIChunk.write; writeEvent: anthropicEvent.write |

None of these names is taken by a method or a field today. Four cases need care:

- **`validateSection`**: five modules have an unexported `validate(cfg)` that checks the config under its section's key, and
  four of those configs have an exported `Validate`. `c.Validate()` beside `c.validate()` would be two checks a letter's case
  apart. All five take the same name, amqpqueue's too, which has no `Validate`.
- **`Config.check`** in the four data clients: `checkConfig` takes a `*Config` only because `configvalidator.Validate` wants a
  pointer. Config's methods take values, so `check` does too and validates its copy.
- **`untimedClient`**: `Params` has a field `HTTPClient`, so `p.httpClient` beside `p.HTTPClient` would read alike too. The
  method is named for what it returns, a copy of the client with no timeout.
- **Functions passed as values** become method expressions: `Segment.compare` in httpvalidation's `slices.CompareFunc`,
  `Table.isMembers` in the README lint's `slices.ContainsFunc`, and `BuildInfo.resolve` in cli's test export. No other function
  that moves is used as a value.

### 5. Two pull requests

Tests of `tieredcache`, `rediscache` and `cachetest`, and `httpratelimit`'s limiter, call functions that `cache` loses. They
build against a published `cache`, so they wait for its release. Everything else has no order between modules and goes first, in
one pull request: each module's move is small and the same kind, and the rule lands with the code that follows it.

Between the two, `make sweep` fails in those four modules and no others, since the workspace builds them against the new
`cache`. CI builds each module with `GOWORK` off and stays green.

### 6. The moves are checked, not trusted

`cache` was converted in a throwaway copy first. golangci-lint, modernize, govulncheck and the race tests passed, mockgen's
output didn't change, and gorelease accepted 0.8.0 against 0.7.2, peaking at 343 MB, so none of the pinned tools trips over a
generic method on a plain struct.

For the real change, beside each module's own gates:

- each module runs as many tests as before, none renamed but those naming a function that moved;
- a moved function's body differs from the old one only in the receiver's name and in calls that moved with it;
- the parse described under Context is run again, and what it still lists fits one of decision 1's exceptions.

## Risks / Trade-offs

- [An app upgrades `cache` but not `httpratelimit`] → It fails to compile, naming `cache.Update`. The second pull request
  follows the first's release directly, and its description says to upgrade both.
- [A large first pull request hides a change of behaviour] → Decision 6's checks, and one commit per group of tasks, so a
  reviewer reads like with like.
- [Other branches touch the same modules, and every one bumps `VERSION`] → Versions in tasks.md are from `main` today. Whoever
  merges second takes the next one.
- [23 modules get a patch release with nothing in it for their users] → Accepted: the rule then holds everywhere, and nobody has
  to ask whether a function is an exception or only not done yet.

## Migration Plan

1. Merge the first pull request. CI releases its modules.
2. Once `cache` 0.8.0 is tagged, raise it in the four modules of the second and merge that.

Nothing is deployed from here. A consumer changes its calls by the proposal's table when it upgrades.

## Review fixes

Round 1 of the implementation review of groups 1 to 5, 2027-01-02. Both are wording, and neither changed behaviour.

1. **`queue/README.md` lost the blank line under "Upgrading to 0.4.0:"** when the 0.5.0 paragraph went in above it. It's back, so
   that block reads as it did.
2. **Comments in `httprouter/pagination` still called Pages' methods helpers** (Decision 4). `Option`'s and `paginator`'s comments
   now say a `Pages` method, as the README does, and `Pages.check` names its parameter `method`. The panic text is the same.

## What happened

Built as planned, in two pull requests, with no change to a decision. All 104 functions moved: 102 in the first, and
`httpratelimit`'s `setHeaders` and `rediscache`'s `validate` in the second, once `cache` 0.8.0 was released.

- **The moves:** besides the `&c` in the data clients' `check` and the method expressions, two functions differ from before:
  `redisclient` and `telemetry` pass `entry.uninstall` to `once.Do`, where they wrapped the call in a closure.
- **fxwiring:** requiring `cache` 0.8.0 raised `fxwiring` to 0.2.0 in the four modules of the second pull request, since `cache`
  requires it.
- **Review of the second pull request:** no fixes.

Left open, none of them caused by this change:

- `rediscache`, `tieredcache` and `httpratelimit` require `cachetest` 0.4.0, whose conformance suite is older than the released
  one. All three pass with the current suite, so only the requirement is behind.
- `amqpclient`'s `TestRabbitMQBrokerRestart` runs `rabbitmqctl` through `docker exec` with no deadline, and hung for 10 minutes
  once.
- `httprouter/pagination`'s `export_test.go` still calls the method that `check` names a helper.
