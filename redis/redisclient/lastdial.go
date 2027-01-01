package redisclient

import (
	"context"
	"net"
	"sync/atomic"

	"github.com/redis/go-redis/v9"
)

// lastDial is a go-redis hook that keeps the error of a client's last dial. go-redis dials apart from the command that
// waits for the connection, so a command whose context ends meanwhile fails with the context's error alone, which names
// neither the server nor what the dials before it failed with.
type lastDial struct {
	err atomic.Pointer[error]
}

// watch keeps the errors of rdb's dials from now on, and those of a cluster's nodes as they're found.
func (d *lastDial) watch(rdb redis.UniversalClient) {
	if cluster, isCluster := rdb.(*redis.ClusterClient); isCluster {
		cluster.OnNewNode(func(node *redis.Client) { node.AddHook(d) })

		return
	}

	rdb.AddHook(d)
}

// failure returns the error of the last dial, or nil when it connected or there was none.
func (d *lastDial) failure() error {
	if err := d.err.Load(); err != nil {
		return *err
	}

	return nil
}

// DialHook keeps the error of each dial that next makes.
func (d *lastDial) DialHook(next redis.DialHook) redis.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := next(ctx, network, addr)
		if err != nil {
			d.err.Store(&err)
		} else {
			d.err.Store(nil)
		}

		return conn, err
	}
}

// ProcessHook leaves commands as they are.
func (*lastDial) ProcessHook(next redis.ProcessHook) redis.ProcessHook { return next }

// ProcessPipelineHook leaves pipelines as they are.
func (*lastDial) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
