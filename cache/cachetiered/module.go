package cachetiered

import (
	"log/slog"
	"maps"
	"slices"

	"go.opentelemetry.io/otel/metric"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/cache"
)

// storesParams is the input of the constructor [Module] registers the stores through.
type storesParams struct {
	fx.In

	Configs       Configs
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

// Module registers one tiered store, built by [New], per entry of [Configs], under the entry's name, for cache's
// caches to use by name, and one drop subscriber with broadcast, which hands a drop to every open tiered instance over
// the instance it names, or to every one when it names none. It takes [Configs] and a [broadcast.Sender] from the
// graph, so the app lists broadcast's Module beside it, and broadcast's ProvideRunner in every command that caches, so
// drops reach it. An instance no cache uses opens nothing and drops nothing.
var Module = fx.Module("cachetiered",
	fx.Provide(fx.Private, func() *relay { return &relay{} }),
	cache.ProvideStores(newStores),
	fx.Provide(fx.Annotate(
		func(p relayParams) broadcast.Subscriber { return p.Relay.subscriber() },
		fx.ResultTags(broadcast.SubscriberGroup),
	)),
)

// newStores returns a [Store] per entry of p.Configs, in name order, each handing and taking drops through p.Relay.
func newStores(p storesParams) ([]cache.NamedStore, error) {
	stores := make([]cache.NamedStore, 0, len(p.Configs))

	for _, name := range slices.Sorted(maps.Keys(p.Configs)) {
		s, err := New(Params{
			Name:          name,
			Config:        p.Configs[name],
			Sender:        p.Sender,
			MeterProvider: p.MeterProvider,
			Logger:        p.Logger,
		})
		if err != nil {
			return nil, err
		}

		s.relay = p.Relay
		stores = append(stores, cache.NamedStore{Name: name, Store: s})
	}

	return stores, nil
}
