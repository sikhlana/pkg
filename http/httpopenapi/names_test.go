package httpopenapi_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/http/httpopenapi"
	yaml "go.saifmahmud.name/pkg/http/httpopenapi/testdata/gopkg/yaml.v3"
	sitesv1 "go.saifmahmud.name/pkg/http/httpopenapi/testdata/plain/sites"
	sitesv2 "go.saifmahmud.name/pkg/http/httpopenapi/testdata/sites/v2"
	usersv2 "go.saifmahmud.name/pkg/http/httpopenapi/testdata/users/v2"
)

func TestSchemaComponentsNamedByPackageName(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/sites", ok, httpopenapi.Responds[sitesv2.ListResponse](http.StatusOK))
		g.GET("/users", ok, httpopenapi.Responds[usersv2.ListResponse](http.StatusOK))
		g.GET("/site-items", ok, httpopenapi.Responds[page[sitesv2.Item]](http.StatusOK))
		g.GET("/user-items", ok, httpopenapi.Responds[page[usersv2.Item]](http.StatusOK))
		g.GET("/v1/sites", ok, httpopenapi.Responds[sitesv1.ListResponse](http.StatusOK))
		g.GET("/v1/site-items", ok, httpopenapi.Responds[page[sitesv1.Item]](http.StatusOK))
		g.GET("/nodes", ok, httpopenapi.Responds[yaml.Node](http.StatusOK))
		g.GET("/node-pages", ok, httpopenapi.Responds[page[yaml.Node]](http.StatusOK))
	}))

	load(t, e, httpopenapi.DefaultPath)

	schemas := at(t, raw(t, e), "components", "schemas")

	for _, name := range []string{
		"sites.v2.ListResponse",
		"users.v2.ListResponse",
		"httpopenapi_test.page_sites.v2.Item",
		"httpopenapi_test.page_users.v2.Item",
		"sites.ListResponse",
		"httpopenapi_test.page_sites.Item",
		"yaml.v3.Node",
		"httpopenapi_test.page_yaml.v3.Node",
	} {
		assert.Contains(t, schemas, name)
	}
}
