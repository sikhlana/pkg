package cachetiered

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/cache"
)

// connectorParams is the input of the constructor [Module] registers the [Connector] through: [New]'s, and the relay
// the drop subscriber shares with it.
type connectorParams struct {
	fx.In

	Params

	Relay *relay
}

// relayParams is the input of the drop subscriber [Module] registers.
type relayParams struct {
	fx.In

	Relay *relay
}

// Module registers the tiered connector, built by [New], as tiered for cache's mode to select, and its drop
// subscriber, the one [Connector.Subscriber] returns, with broadcast. It takes [Config] and a [broadcast.Sender] from
// the graph, so the app lists broadcast's Module beside it, and broadcast's ProvideRunner in every command that caches,
// so drops reach it. Registered but not selected, it opens nothing and drops nothing.
var Module = fx.Module("cachetiered",
	fx.Provide(fx.Private, func() *relay { return &relay{} }),
	cache.ProvideConnector(mode, newConnector),
	fx.Provide(fx.Annotate(
		func(p relayParams) broadcast.Subscriber { return p.Relay.subscriber() },
		fx.ResultTags(broadcast.SubscriberGroup),
	)),
)

// newConnector returns a [Connector] over p's [Params] whose store's drops arrive through p's relay.
func newConnector(p connectorParams) (*Connector, error) {
	c, err := New(p.Params)
	if err != nil {
		return nil, err
	}

	c.relay = p.Relay

	return c, nil
}
