package cachetiered

import (
	"fmt"
	"log/slog"

	"go.opentelemetry.io/otel/metric"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring checks the instance names [New] is given, by cache's rule.
var wiring = fxwiring.For("cachetiered")

// storeName is the name [Module] registers the tiered store under, which [ProvideInstance] pins its instances to.
const storeName = "tiered"

// factoryParams is the input of the constructor [Module] registers the tiered store through.
type factoryParams struct {
	fx.In

	Instances     []declared `group:"cachetiered:instance::provided"`
	Sender        broadcast.Sender
	MeterProvider metric.MeterProvider `optional:"true"`
	Logger        *slog.Logger         `optional:"true"`

	// Relay is shared by every store and the one drop subscriber.
	Relay *relay
}

// relayParams is the input of the drop subscriber [Module] registers.
type relayParams struct {
	fx.In

	Relay *relay
}

// Module registers the tiered store with cache as a store serving only the instances [ProvideInstance] pins to it,
// building one [Store], by [New], per such instance, from the instance's settings and its tiered section, and one drop
// subscriber with broadcast, which hands a drop to every open tiered instance over the instance it names, or to every
// one when it names none. The tiered store isn't among a plain instance's choices, so listing Module leaves how other
// instances' store resolves alone. It takes a [broadcast.Sender] from the graph, so the app lists broadcast's Module
// beside it, and broadcast's ProvideRunner in every command that caches, so drops reach it. An instance no cache uses
// opens nothing and drops nothing.
var Module = fx.Module("cachetiered",
	fx.Provide(fx.Private, func() *relay { return &relay{} }),
	cache.ProvidePinnedStore(storeName, newFactory),
	fx.Provide(fx.Annotate(
		func(p relayParams) broadcast.Subscriber { return p.Relay.subscriber() },
		fx.ResultTags(broadcast.SubscriberGroup),
	)),
)

// newFactory returns the factory cache builds each tiered instance's [Store] with, from the settings [ProvideInstance]
// declared it with and its tiered section, each handing and taking drops through p.Relay. It fails with
// cache.ErrUndeclared for an instance pinned to the tiered store without ProvideInstance, which declared no settings.
func newFactory(p factoryParams) func(name string, cfg Config) (*Store, error) {
	settings := make(map[string]InstanceSettings, len(p.Instances))

	for _, d := range p.Instances {
		settings[d.name] = d.settings
	}

	return func(name string, cfg Config) (*Store, error) {
		s, ok := settings[name]

		if !ok {
			return nil, fmt.Errorf("%w: cachetiered: instance %q is pinned to the tiered store with no settings; "+
				"declare it with cachetiered.ProvideInstance", cache.ErrUndeclared, name)
		}

		store, err := New(Params{
			Name:          name,
			Config:        cfg,
			Settings:      s,
			Sender:        p.Sender,
			MeterProvider: p.MeterProvider,
			Logger:        p.Logger,
		})
		if err != nil {
			return nil, err
		}

		store.relay = p.Relay

		return store, nil
	}
}
