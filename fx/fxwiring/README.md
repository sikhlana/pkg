# fxwiring

How this repo's modules wire themselves into fx: one name rule for instance and declared names, the per-instance tags, named instances built from their spec, singletons with optional settings, and the check that operator config names only what code declared. Modules use it while wiring; their consumers never import it.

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
| Settings | Supplies the Settings of a Wiring's module, typed as the module's own Settings so its WithSettings passes them straight on. Supplying them twice fails startup. Panics, naming the module, if the type isn't a struct named Settings. A function rather than a method, since methods can't take type parameters. |
| AsSettings | Annotates a value of the module's Settings type, named as its type argument, or a constructor returning exactly that type first, to provide the module's Settings. A value goes in fx.Supply, as Settings does, and a constructor in fx.Provide: a constructor passed to fx.Supply supplies the func itself, leaving the build's Settings at zero with no error. A constructor whose dependencies aren't all provided fails startup once something uses the module. Panics, naming the module, on anything else, such as another package's Settings or a constructor returning a pointer, and if the type argument isn't a struct named Settings. |
| Wiring.Declare | Declares a name of a kind in the module, so operator config may name it. Declaring it twice counts once. An invalid name fails startup; an invalid kind panics. |
| Wiring.CheckNames | Checks, as the app is built and before anything starts, that the names a constructor returns from operator config were declared for a kind. Each undeclared one fails startup with ErrUndeclared, naming its section.name key and the declared names, in sorted order. Names that aren't a constructor returning a string slice, such as one returning the config's map itself, fail startup with ErrInvalidBuild. Panics on an invalid kind. |
| Wiring.Choose | Resolves a choice, such as a mode, among the declared names: the chosen one when declared, or the only one when none was chosen. Fails with ErrNothingDeclared, ErrChoiceRequired or ErrUndeclared, naming the module, the key and the declared names. Panics on an invalid kind. |
| ErrInvalidName | An instance or declared name that's empty or holds a character other than a lowercase letter, a digit, a hyphen or an underscore. |
| ErrUndeclared | A name operator config gives, or a choice, that nothing declared. |
| ErrChoiceRequired | No choice made among several declared names. |
| ErrNothingDeclared | A choice with nothing declared to choose from, whatever was chosen. |
| ErrInvalidBuild | A build that doesn't take what Wiring.Instance or Wiring.Singleton passes it, or doesn't return one value optionally followed by an error, nil and variadic builds included; a spec that doesn't return exactly the spec its build takes; or names that don't come from a constructor returning a string slice. Names the module, the instance when there is one, and the types involved. |

A module re-exports every sentinel its errors can carry under its own name, so its callers match through the module they use. ErrInvalidBuild is among them wherever a consumer writes the spec constructor.

## Usage

### Standalone

`For`, `CheckName` and `Choose` work without fx, for a module that checks a name or resolves a mode while it builds:

```go
var wiring = fxwiring.For("cache")

if err := wiring.CheckName(name); err != nil {
	return err // errors.Is(err, fxwiring.ErrInvalidName)
}

backend, err := wiring.Choose("backend", "mode", cfg.Mode, []string{"local", "redis"})
if err != nil {
	return err // ErrChoiceRequired when mode is unset, ErrUndeclared when it names neither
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
