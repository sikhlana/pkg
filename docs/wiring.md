# Wiring

[fx/fxwiring/README.md](../fx/fxwiring/README.md) says how a module wires itself with fxwiring. This page says why the wiring is shaped that way. [docs/config.md](./config.md) says which values are operator config and which are developer wiring.

## One wiring module, used only by modules

Every module that builds named instances used to hand-write the same wiring: its own invalid-name sentinel, its own name check, its own tag formatting, and a block that provides an instance's config privately, builds the instance and tags its result. The rules for operator config added more to copy: names declared in code, operator names checked against them, a choice resolved among declared backends, developer settings as one struct. fxwiring holds that once. Consumers never import it: each module keeps the helpers its consumers call (`NameTag`, `WithSettings`) and re-exports the sentinels its errors carry, so an app still matches errors and builds tags through the module it uses. Those re-exports are one-liners, but they fix the module and purpose and carry the module's own godoc.

## One value per module

A module keeps `var wiring = fxwiring.For("<module>")` and calls its methods, so the module name is written once and every tag and error carries it. Passing the name to every call was the alternative, with a chance of a typo at each call site. A module name or kind that breaks the rules panics in `For`, since both are constants and a bad one is a programming error, as with `regexp.MustCompile`. `Settings`, `AsSettings` and `FactoriesOf` are the exception to "everything is a method". They work on a `Wiring` too, so by the repository's rule ([docs/layout.md](./layout.md#functions-on-a-type-are-its-methods)) they would be its methods. They stay functions because every released module built on fxwiring calls them, and an app gets one fxwiring for all its modules: a release without the functions would stop the older modules in that app compiling. Consumers never call them, so nobody would gain from the move.

## One name rule, matched exactly

Instance names and declared names are lowercase letters, digits, `-` and `_`, compared exactly. configloader lowercases map keys and reads a dot as nesting, so a name with a capital or a dot could be declared in code but never configured from a map, which is the gap the declared-set check exists to close. Matching exactly also leaves no question of which spelling a choice resolves to.

## One set of sentinels

`ErrInvalidName`, `ErrUndeclared`, `ErrChoiceRequired`, `ErrNothingDeclared` and `ErrInvalidBuild` are single values that every adopting module re-exports. One value means `errors.Is` also matches another module's error of the same kind; it's the same failure, and every error names its module, so that's accepted. `ErrInvalidBuild` is re-exported too, because a consumer writes the spec constructor and can return the wrong type.

## An adapter instead of `fx.ParamTags`

An instance's build needs inputs whose tags only exist at wiring time (its name, its spec, a group keyed by its name) beside a Params struct for everything else, and fx refuses `fx.ParamTags` on a function that also takes an `fx.In` struct. So fxwiring builds the function fx sees: a struct type from `reflect.StructOf` embedding `fx.In`, with a field per tagged input and the build's Params nested, and a `reflect.MakeFunc` function that calls the build with the name closed over. It's the mechanism fx's own annotations use, and it runs once at wiring, never per call. The cost is in error messages: when fx itself reports a missing or duplicate dependency, it names the adapter (`reflect.makeFuncStub`), though the result's type and tag and fx's stack still point at the instance. fxwiring checks the build's shape and the spec's type itself, so the mistakes it can see fail with `ErrInvalidBuild` naming the module, the instance and the types.

## A narrow exception to the Params rule

Constructors wired through fxwiring take those wiring-time inputs positionally, before an optional Params. Writing them as Params fields would mean hand-written tag literals in every module, plus a test per module pinning that they match the tags fxwiring builds. The older exception stays for constructors fxwiring doesn't wire whose tags depend on an instance name, such as runners.

## A Spec holds the Config and embeds the Settings

A named instance's constructor returns a Spec: the operator's Config in a field of its own, so it stays the struct configloader fills and validates, and the module's Settings embedded beside it. A composite embeds its inner module's Settings as its Config already embeds the inner Config, so `httprouter.Settings` carries httpserver's and `httprestclient.Settings` carries httpclient's. Developer fields placed directly in the Spec read one level shorter, but a composite couldn't then embed its inner module's without a second Config it would have to ignore or overwrite. Settings carry no `mapstructure` tags, since nothing decodes them, so an error about one names its Go field path (`Settings.Pool.ConnMaxLifetime`), never a key that no longer exists.

## A composite re-exposes the checked Spec

`Instance` gives the spec to its own build only, but a composite has to hand it to the inner module's helper as well. So the composite wires the consumer's constructor through `Instance` once, with a build that returns the checked Spec under a per-instance action tag (`name:"httprestclient:spec::built:<name>"`). The inner `ProvideX` takes it through its anns, and the composite's own build is a plain constructor taking that tag and the inner instance's, under the Params rule's older exception. The consumer still gets `ErrInvalidBuild`, the name check and the declared set, and fxwiring needs nothing new. A module that provides the very instance it wraps, as httpopenapi provides httprouter's server, passes the constructor straight through instead, and the wrapped module's `Instance` checks it ([adopt-config-rules](../openspec/changes/archive/2026-12-21-adopt-config-rules/design.md)).

## Settings bound to the module's own type

dig keys a value by its type and tag, and a singleton's Settings input is optional, so Settings of the wrong type (a pointer, another package's struct named Settings) would never reach the build, and it would quietly run on its defaults. `fxwiring.Settings[S]` and `fxwiring.AsSettings[S]` are bound to the module's exact type: a wrong value doesn't compile, and a wrong constructor panics at wiring.

An optional input hides one more mistake: dig also gives it the zero value when its constructor can't be called because one of its own dependencies isn't provided. A value group's members don't have that exception, so `AsSettings` provides a constructor's Settings into a group as well as under the tag, and the singleton's build asks for both and uses the tagged one. A missing dependency then fails startup in every command that uses the module, and a command that doesn't use it never runs the constructor. The tag stays because dig refuses a second provider of it whether or not the module is used, which a group can't. The price is the adapter's again: fx's messages name the constructor `reflect.makeFuncStub`.

One gap stays, because fx can't tell an unused value under a tag from one never given: a constructor wrapped in `fx.Supply` instead of `fx.Provide` supplies the function itself, so the pairing is a stated rule.

## Factories for what an instance runs on

lock's and cache's stores, filesystem's drivers, and broadcast's, queue's and dialer's backends are registered alike. A constructor, called once with anything fx can supply, returns a factory, and the factory builds one store or backend for each instance from the instance's name and its own section of the operator's config, or, in a module an app has one instance of, from its section alone. Matching the two takes reflection: the constructor's shape has to be checked, the factory registered in a group under its name, the app's struct of sections read, each section matched to a factory of its type, and the factory called. That's about 160 lines of the least obvious code in the repository, and nothing in it is about caches, queues or dialers, so `FactoriesOf` holds it once rather than each module a copy of it.

What's left to each module is what differs. It collects what's registered with a struct tag of its own, and gives `SectionsOf` the function that names a field's key, so that fxwiring doesn't come to depend on the validator whose rule that is. `Build` returns a factory's error as it is, because configvalidator can put a problem under the operator's key only when nothing has wrapped it: the module adds its own words around that. fxwiring checks the app's config and provides it, and each module keeps a thin `ProvideConfig` of its own over that for its consumers to call, since they never import fxwiring.

## Declare, then check

Names are declared at wiring time into a group per kind, and the check over the names operator config gives runs as an `fx.Invoke` while the graph is built. So a misspelt or leftover entry fails every command that lists the module, before anything starts, naming the key the operator wrote and the names that were declared, in sorted order, since dig shuffles groups. A choice among backends resolves the same way: nothing declared is a wiring problem and fails first, the only declared backend is used when the choice is unset, and several declared backends make it required.
