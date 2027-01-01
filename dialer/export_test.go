package dialer

import (
	"context"
	"net"
	"sync"
)

// StallNative makes n resolve host names through a resolver that never answers, and returns a channel that's closed
// once a dial waits for it.
func StallNative(n *Native) <-chan struct{} {
	resolving := make(chan struct{})

	var once sync.Once

	n.dialer.Resolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			once.Do(func() { close(resolving) })

			<-ctx.Done()

			return nil, ctx.Err()
		},
	}

	return resolving
}
