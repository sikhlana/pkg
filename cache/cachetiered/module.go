package cachetiered

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/cache"
)

// storeParams is the input of the constructor [Module] registers the [Store] through: [New]'s, and the relay the
// drop subscriber shares with it.
type storeParams struct {
	fx.In

	Params

	Relay *relay
}

// relayParams is the input of the drop subscriber [Module] registers.
type relayParams struct {
	fx.In

	Relay *relay
}

// Module registers the tiered store, built by [New], as tiered for cache's mode to select, and its drop
// subscriber, the one [Store.Subscriber] returns, with broadcast. It takes [Config] and a [broadcast.Sender] from
// the graph, so the app lists broadcast's Module beside it, and broadcast's ProvideRunner in every command that caches,
// so drops reach it. Registered but not selected, it opens nothing and drops nothing.
var Module = fx.Module("cachetiered",
	fx.Provide(fx.Private, func() *relay { return &relay{} }),
	cache.ProvideStore(mode, newStore),
	fx.Provide(fx.Annotate(
		func(p relayParams) broadcast.Subscriber { return p.Relay.subscriber() },
		fx.ResultTags(broadcast.SubscriberGroup),
	)),
)

// newStore returns a [Store] over p's [Params] whose drops arrive through p's relay.
func newStore(p storeParams) (*Store, error) {
	s, err := New(p.Params)
	if err != nil {
		return nil, err
	}

	s.relay = p.Relay

	return s, nil
}
