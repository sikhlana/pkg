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
