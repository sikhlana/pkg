package httpbroadcast

import (
	"net"

	"go.saifmahmud.name/pkg/broadcast"
)

// Addr returns the address a subscription's server bound.
func Addr(s broadcast.Subscription) net.Addr {
	return s.(*subscription).server.Addr() //nolint:forcetypeassert // Only this package's subscriptions are passed.
}

// Failed returns a subscription whose server has already stopped with err, as when its listener fails.
func Failed(err error) broadcast.Subscription {
	served := make(chan struct{})
	close(served)

	return &subscription{handler: &handler{}, cancel: func() {}, served: served, err: err}
}
