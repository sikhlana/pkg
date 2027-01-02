package docs_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/docs"
)

func TestPlacementOfTheAccessLog(t *testing.T) {
	text, ok := docs.Placement("httpaccesslog")

	assert.True(t, ok)
	assert.Contains(t, text, "httpaccesslog.Module goes in InfrastructureModules() in internal/app/app.go")
	assert.Contains(t, text, "httpaccesslog.ProvideMiddleware(public.Name, constructor) in internal/public/module.go")
	assert.Contains(t, text, "a field of that server's Config")
	assert.Contains(t, text, `g.Use(route.Show("id")) at the top of its Register`)
}

func TestPlacementOfTheDialer(t *testing.T) {
	text, ok := docs.Placement("dialer")

	assert.True(t, ok)
	assert.Contains(t, text, "dialer.ProvideNative()")
	assert.Contains(t, text, "in the shared tiers of internal/app/app.go")
	assert.Contains(t, text, "every command's graph declares what the one config file names")
}

func TestPlacementOfACachesStores(t *testing.T) {
	want, ok := docs.Placement("cache")
	assert.True(t, ok)

	for _, store := range []string{"rediscache", "tieredcache"} {
		text, found := docs.Placement(store)

		assert.True(t, found, store)
		assert.Equal(t, want, text, store)
	}
}

func TestPlacementOfADialersBackends(t *testing.T) {
	want, ok := docs.Placement("dialer")
	assert.True(t, ok)

	for _, backend := range []string{"sshdialer", "socks5dialer"} {
		text, found := docs.Placement(backend)

		assert.True(t, found, backend)
		assert.Equal(t, want, text, backend)
	}
}

func TestPlacementOfWhatPicksABackend(t *testing.T) {
	for _, pkg := range []string{"lock", "queue", "broadcast"} {
		text, ok := docs.Placement(pkg)

		assert.True(t, ok, pkg)

		for _, want := range []string{
			"lock.ProvideMemory()", "queue.ProvideBroker", "queue.ProvideMemory()", "broadcast.ProvideLocal()",
			"lock's store", "the backend of broadcast, a queue broker or a dialer", "a cache instance's store",
		} {
			assert.Contains(t, text, want, pkg)
		}

		assert.NotContains(t, text, "mode", pkg)
	}
}

func TestPlacementOfTheFilesystem(t *testing.T) {
	text, ok := docs.Placement("filesystem")

	assert.True(t, ok)
	assert.Contains(t, text, "filesystem.ProvideDisk")
	assert.Contains(t, text, "filesystem.ProvideLocal()")
	assert.Contains(t, text, "in the shared tiers of internal/app/app.go")
	assert.Contains(t, text, "a disk's driver")

	driver, ok := docs.Placement("sshfilesystem")
	assert.True(t, ok)
	assert.Equal(t, text, driver)
}
