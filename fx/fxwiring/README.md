# fxwiring

How this repo's modules wire themselves into fx: one name rule for instance and declared names, the per-instance tags, named instances built from their spec, singletons with optional settings, registered factories that build what an instance runs on from its config section, and the check that operator config names only what code declared. Modules use it while wiring; their consumers never import it.

## Configuration

`fxwiring` has no Config of its own. It has no Module and no runner either: a module calls it from its own wiring, and operator config reaches that module as it always does.

## Exported Members

| Name | Description |
|------|-------------|
| Wiring | One module's wiring. Every tag it builds and every error it returns names the module. Build it with For and keep it in a package-level variable. |
| For | Returns the Wiring of the module with the given fx.Module name: lowercase letters and digits, in segments joined by a slash for a package below a module's root, such as telemetry/trace. Panics on any other name. |
| Wiring.Module | Returns an fx.Module under the module's name holding the given options, for a module whose Module isn't a singleton. |
| Wiring.CheckName | Returns an error matching ErrInvalidName, naming the module and the name, unless the name is non-empty and holds only lowercase letters, digits, hyphens and underscores. Every name fxwiring takes goes through it. |
| Wiring.NameTag | Returns the name tag of one instance's purpose, name:"module:purpose:name". |
| Wiring.InstanceGroupTag | Returns the group tag of a group keyed by an instance name, group:"module:purpose:name". |
| Wiring.Instance | Wires a named instance: the spec constructor's result is provided only to that instance's build, which takes the name, the spec, any tagged inputs and optionally an fx.In struct. The name joins the module's declared set. An invalid name fails startup with ErrInvalidName, a name wired twice in the module fails it whatever the kinds and whatever the result is provided as, and a build of another shape, nil or variadic included, or a spec that doesn't return exactly the spec the build takes, such as a pointer to it, fails it with ErrInvalidBuild, naming the types. Panics on an invalid kind. |
| InstanceOption | Sets how Wiring.Instance wires one instance. |
| SpecAnnotations | Annotates the spec constructor after fxwiring's own result tag and any earlier SpecAnnotations, for its inputs and hooks. One that tags or converts its result fails startup with fx's error. |
| ParamTags | Tags the build's inputs between the spec and its fx.In struct, one tag per input, as fx.ParamTags does. A later ParamTags tags the inputs after an earlier one's. |
| ResultTags | Tags the build's results, as fx.ResultTags does. A later ResultTags tags the results after an earlier one's. |
| As | Provides the build's results as the given interfaces, as fx.As does. Each As adds its own, so the results are provided as every interface given. |
| Kind | Declares the instance's name under the given kind instead of instance. |
| Wiring.Singleton | Returns a singleton module's Module, providing what the build returns. The build takes its untagged graph inputs, then a struct named Settings, then optionally an fx.In struct; it receives the supplied Settings or the zero Settings. A build of another shape, nil or variadic included, fails startup with ErrInvalidBuild, naming the module. |
| Settings | Supplies the Settings of a Wiring's module, typed as the module's own Settings so its WithSettings passes them straight on. Supplying them twice fails startup. Panics, naming the module, if the type isn't a struct named Settings. A function rather than a method, since released modules call it and one app builds them all against a single fxwiring. |
| AsSettings | Annotates a value of the module's Settings type, named as its type argument, or a constructor returning exactly that type first, to provide the module's Settings. A value goes in fx.Supply, as Settings does, and a constructor in fx.Provide: a constructor passed to fx.Supply supplies the func itself, leaving the build's Settings at zero with no error. A constructor whose dependencies aren't all provided fails startup once something uses the module. Panics, naming the module, on anything else, such as another package's Settings or a constructor returning a pointer, and if the type argument isn't a struct named Settings. A function for the reason Settings is. |
| Wiring.Declare | Declares a name of a kind in the module, so operator config may name it. Declaring it twice counts once. An invalid name fails startup; an invalid kind panics. |
| Wiring.CheckNames | Checks, as the app is built and before anything starts, that the names a constructor returns from operator config were declared for a kind. Each undeclared one fails startup with ErrUndeclared, naming its section.name key and the declared names, in sorted order. Names that aren't a constructor returning a string slice, such as one returning the config's map itself, fail startup with ErrInvalidBuild. Panics on an invalid kind. |
| Wiring.ProvideConfig | Gives the module the app's config from a constructor taking anything fx can supply, as the interface of the module's own that its Config implements, under the name module:config::provided, which the module takes as an optional input. Takes the function that returns the type of the Config's sections. The interface needs an unexported method, so that no type of an app's declares it. A constructor returning anything but the Config itself, such as a pointer to it or a struct that embeds it, or a Config whose sections aren't a struct, fails startup with ErrInvalidBuild, naming the module and the type. One whose inputs nothing provides fails startup with fx's error. The annotations are for the constructor's inputs; one that tags its result fails startup with fx's error. |
| Wiring.Choose | Resolves the choice a config key such as broadcast.backend holds among the declared names: the chosen one when declared, or the only one when none was chosen. Fails with ErrNothingDeclared, ErrChoiceRequired or ErrUndeclared, naming the module, the key and the declared names. Panics on an invalid kind. |
| Factories | Registers what a module's instances can run on, such as a cache's stores: each under a name, with a factory that builds one from an instance's name and its config section. Build it with FactoriesOf and keep it in a package-level variable. |
| FactoriesOf | Returns the Factories of a Wiring's module, typed by what a factory builds. Takes the noun the errors call it by, such as store, and the module's own sentinel for a name registered twice. The module collects what's registered from the group group:"module:noun::registered". Panics on an invalid noun. A function for the reason Settings is. |
| Factories.Unnamed | Returns the same Factories for a module an app has one instance of: its factories take a section and no name. |
| Factories.Provide | Registers a factory under a name. The constructor takes anything fx can supply, and returns a func taking an instance's name and its section, of any type, or the section alone when the Factories is unnamed, and returning what the module asks for; both may return an error too. The annotations are for the constructor's inputs; one that tags its result fails startup with fx's error. An invalid name fails startup with ErrInvalidName, and a constructor of another shape with ErrInvalidBuild, naming the module, the name and the type. |
| Factories.Index | Returns the registered factories by name, once the app's sections are checked against them. Fails with the module's own sentinel for a name registered twice, with ErrUndeclared for each section whose key names no registered factory, and with ErrInvalidBuild for each of another type than its factory takes, naming the field. Takes the app's sections only: one of the module's own goes to Factory.Build, since here it would fail an app that doesn't register its factory. |
| Factories.List | Describes the registered names, sorted, for an error of the module's own. |
| Factory | One registered factory, which a module takes from the group and Factories.Index checks. |
| Factory.Build | Builds an instance from its name and its own sections: the factory gets the section under its name, or a zero one. A factory of an unnamed Factories gets the section alone, whatever the name. Returns the factory's error as it is, for the module to word. |
| Section | One field of an app's struct of sections, as SectionsOf reads it. A module whose Config holds a section itself gives Factory.Build one of its own beside the app's, and never gives it to Factories.Index. |
| Section.Key | The section's config key in lowercase, which names the factory it belongs to. |
| Section.Field | The field's Go path, such as Shared.Redis, for errors. |
| Section.Value | The section itself, as a reflect.Value. |
| SectionsOf | Returns the sections an app's struct holds, one per field that has a key, walking into squashed structs and pointers to them. Takes the function that returns a field's key, which is configvalidator's KeySegment, and matches keys ignoring case. Panics on anything but a struct. |
| ErrInvalidName | An instance or declared name that's empty or holds a character other than a lowercase letter, a digit, a hyphen or an underscore. |
| ErrUndeclared | A name operator config gives, or a choice, that nothing declared, or a section whose key names no registered factory. |
| ErrChoiceRequired | No choice made among several declared names. |
| ErrNothingDeclared | A choice with nothing declared to choose from, whatever was chosen. |
| ErrInvalidBuild | A build that doesn't take what Wiring.Instance or Wiring.Singleton passes it, or doesn't return one value optionally followed by an error, nil and variadic builds included; a spec that doesn't return exactly the spec its build takes; names that don't come from a constructor returning a string slice; a config constructor that doesn't return exactly the module's Config, or whose sections aren't a struct; a constructor that doesn't return a factory of the shape its Factories takes; or a section of another type than its factory takes. Names the module, the instance, factory or field when there is one, and the types involved. |

A module re-exports every sentinel its errors can carry under its own name, so its callers match through the module they use. ErrInvalidBuild is among them wherever a consumer writes the constructor of a spec, a config or a factory.

## Usage

### Standalone

`For`, `CheckName` and `Choose` work without fx, for a module that checks a name or resolves a choice while it builds:

```go
var wiring = fxwiring.For("cache")

if err := wiring.CheckName(name); err != nil {
	return err // errors.Is(err, fxwiring.ErrInvalidName)
}

store, err := wiring.Choose("store", "cache."+name+".store", cfg.Store, []string{"memory", "redis"})
if err != nil {
	return err // ErrChoiceRequired when store is unset, ErrUndeclared when it names neither
}
```

### With fx

A module with named instances wires each through `Instance`, keeping its own helpers and re-exporting the sentinels:

```go
package redisclient

var wiring = fxwiring.For("redisclient")

var (
	ErrInvalidName  = fxwiring.ErrInvalidName
	ErrInvalidBuild = fxwiring.ErrInvalidBuild // a constructor that doesn't return a Config
)

// NameTag returns the tag ProvideClient provides the client name under.
func NameTag(name string) string {
	return wiring.NameTag("client", name)
}

// ProvideClient provides the client name, built from the Config constructor returns.
func ProvideClient(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return wiring.Instance(name, constructor, newClient,
		fxwiring.SpecAnnotations(anns...),
		fxwiring.ResultTags(NameTag(name)))
}

type clientParams struct {
	fx.In

	Provider  Provider
	Lifecycle fx.Lifecycle
}

func newClient(name string, cfg Config, p clientParams) (redis.UniversalClient, error) {
	// ...
}
```

The app wires an instance by name, and injects it under the module's tag:

```go
app := fx.New(
	redisclient.Module,
	redisclient.ProvideClient("cache", func(cfg AppConfig) redisclient.Config { return cfg.Redis }),
	fx.Invoke(fx.Annotate(func(rdb redis.UniversalClient) { /* ... */ },
		fx.ParamTags(redisclient.NameTag("cache")))),
)
```

A singleton module builds its Module with `Singleton` and keeps `WithSettings` and `AsSettings` as its own:

```go
package password

var wiring = fxwiring.For("password")

var Module = wiring.Singleton(New)

// Settings is the developer's settings; zero fields mean the defaults.
type Settings struct {
	// ...
}

func New(cfg Config, s Settings) *Hasher {
	// ...
}

func WithSettings(s Settings) fx.Option { return fxwiring.Settings(wiring, s) }

func AsSettings(v any) any { return fxwiring.AsSettings[Settings](wiring, v) }
```

An app lists the Module and supplies the Settings only when it has some; without them, `New` gets the zero Settings:

```go
app := fx.New(
	password.Module,
	fx.Supply(password.Config{}),
	password.WithSettings(password.Settings{ /* ... */ }),
)
```

A module whose operator config names things code declares, such as queues, declares each name and checks the config against them, so a name nothing declared fails startup before anything starts:

```go
func ProvideQueue(name string) fx.Option {
	return wiring.Declare("queue", name)
}

var Module = wiring.Module(
	wiring.CheckNames("queue", "queues", func(cfg Config) []string {
		return slices.Collect(maps.Keys(cfg.Queues))
	}),
)
```

An operator entry under `queues.renders` with only `orders` and `emails` declared fails with `ErrUndeclared`: `queues.renders names no declared queue; declared: emails, orders`.

A module whose instances run on something the app picks, such as a cache's stores, keeps a `Factories` beside its `Wiring`. Its own helper registers each one, and the module collects them from `group:"<module>:<noun>::registered"`:

```go
package cache

var wiring = fxwiring.For("cache")

// stores registers what an instance keeps its values on.
var stores = fxwiring.FactoriesOf[Store](wiring, "store", ErrDuplicateStore)

// ProvideStore registers the store name. constructor returns its factory, a func(name string, section C) (Store, error).
func ProvideStore(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return stores.Provide(name, constructor, anns...)
}

// Config is the operator config: each instance's entry, by name. S is the app's struct, with a section per store it
// lists.
type Config[S any] map[string]InstanceConfig[S]

// InstanceConfig is an instance's entry.
type InstanceConfig[S any] struct {
	Store  string `mapstructure:"store"`
	Stores S      `mapstructure:",squash"`
}

type storeParams struct {
	fx.In

	Registered []fxwiring.Factory[Store] `group:"cache:store::registered"`
}

// newStore builds the instance name's store: the one its config names, or the only one registered.
func newStore[S any](name string, cfg InstanceConfig[S], p storeParams) (Store, error) {
	sections := fxwiring.SectionsOf(cfg.Stores, configvalidator.KeySegment)

	registered, err := stores.Index(p.Registered, sections)
	if err != nil {
		return nil, err // ErrDuplicateStore, ErrUndeclared or ErrInvalidBuild
	}

	store, err := wiring.Choose("store", "cache."+name+".store", cfg.Store, slices.Collect(maps.Keys(registered)))
	if err != nil {
		return nil, err
	}

	return registered[store].Build(name, sections)
}
```

The app registers a store under a name, and gives its section the same one. Each instance on that store is built from the section in its own entry:

```go
type Stores struct {
	Redis RedisConfig `mapstructure:"redis" validate:"-"`
}

app := fx.New(
	cache.ProvideStore("redis", func(logger *slog.Logger) func(string, RedisConfig) (cache.Store, error) {
		return func(name string, cfg RedisConfig) (cache.Store, error) { return newRedisStore(name, cfg, logger) }
	}),
	// ...
)
```

A module with many instances calls `Index` once, with the sections of a zero `Stores`, so a section no store takes fails startup even when no instance has an entry.

The module takes the app's whole section in one call. A `Config[S]` is a different type in every app, so the module collects it through an interface of its own, and its `ProvideConfig` passes that interface's unexported method on to `Wiring.ProvideConfig`, which refuses a constructor returning anything else:

```go
// configSource is a Config of any store sections.
type configSource interface {
	// sectionsType returns the type of the app's store sections.
	sectionsType() reflect.Type

	// ...what the module reads from the config
}

func (Config[S]) sectionsType() reflect.Type {
	return reflect.TypeFor[S]()
}

// ProvideConfig gives Module the app's Config, which constructor returns.
func ProvideConfig(constructor any, anns ...fx.Annotation) fx.Option {
	return wiring.ProvideConfig(constructor, configSource.sectionsType, anns...)
}

type configParams struct {
	fx.In

	Config configSource `name:"cache:config::provided" optional:"true"` // nil when the app gives none
}
```

The app hands over the section as it loaded it:

```go
cache.ProvideConfig(func(cfg AppConfig) cache.Config[Stores] { return cfg.Cache })
```

A module an app has one instance of has no name to give its factories. Its `Factories` is `Unnamed`, so each one takes its section alone, and its `Config` is one entry rather than a map of them:

```go
package lock

var wiring = fxwiring.For("lock")

// stores registers what the app's locks are kept in.
var stores = fxwiring.FactoriesOf[Store](wiring, "store", ErrDuplicateStore).Unnamed()

// ProvideStore registers the store name. constructor returns its factory, a func(section C) (Store, error).
func ProvideStore(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return stores.Provide(name, constructor, anns...)
}

// Config is the operator config. S is the app's struct, with a section per store it lists.
type Config[S any] struct {
	Store  string `mapstructure:"store"`
	Stores S      `mapstructure:",squash"`
}
```

Everything else is the same: `Build` still takes a name, which an unnamed factory never gets.
