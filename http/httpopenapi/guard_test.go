package httpopenapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpopenapi"
	"go.saifmahmud.name/pkg/http/httprouter"
)

var _ httpopenapi.Guard = (*guard)(nil)

// userKey is the context key a test guard puts the request's user under.
type userKey struct{}

// guard is a test's own authentication guard: it reads the request's user from X-User, refusing a request without
// one unless it's optional, puts the user on the context, and marks its name on the response's X-Mark header.
type guard struct {
	name     string
	schemes  map[string]json.RawMessage
	optional bool
}

// bearer is an HTTP bearer scheme's definition with format.
func bearer(format string) json.RawMessage {
	if format == "" {
		return json.RawMessage(`{"type":"http","scheme":"bearer"}`)
	}

	return json.RawMessage(`{"type":"http","scheme":"bearer","bearerFormat":"` + format + `"}`)
}

// requiredGuard returns a guard named name refusing a request without a user, accepting schemes, each a bearer scheme
// in the format named after its name.
func requiredGuard(name string, schemes ...string) *guard {
	g := &guard{name: name, schemes: map[string]json.RawMessage{}}

	for _, s := range schemes {
		g.schemes[s] = bearer(s)
	}

	return g
}

// optionalGuard returns a guard like requiredGuard's that lets a request without a user through.
func optionalGuard(name string, schemes ...string) *guard {
	g := requiredGuard(name, schemes...)
	g.optional = true

	return g
}

func (g *guard) Middleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			c.Response().Header().Add("X-Mark", g.name)

			user := c.Request().Header.Get("X-User")

			switch {
			case user != "":
				c.SetRequest(c.Request().WithContext(context.WithValue(c.Request().Context(), userKey{}, user)))
			case !g.optional:
				return echo.ErrUnauthorized
			}

			return next(c)
		}
	}
}

func (g *guard) SecuritySchemes() map[string]json.RawMessage {
	return g.schemes
}

func (g *guard) Optional() bool {
	return g.optional
}

// requireAdmin is middleware refusing a request whose context carries no user, marking admin on the response.
func requireAdmin(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		c.Response().Header().Add("X-Mark", "admin")

		if _, ok := c.Request().Context().Value(userKey{}).(string); !ok {
			return echo.ErrForbidden
		}

		return next(c)
	}
}

// signedIn is the header of a request a test guard accepts.
var signedIn = http.Header{"X-User": {"42"}}

func TestGuardedGroupGuardsItsRoutesAndNestedGroups(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/sites", ok)
		g.Group("/admin").GET("/users", ok)
	}, httpopenapi.Guarded(requiredGuard("api", "jwt.auth"))))

	for _, path := range []string{"/sites", "/admin/users"} {
		assert.Equal(t, http.StatusUnauthorized, get(t, e, path, nil).Code, path)
		assert.Equal(t, http.StatusOK, get(t, e, path, signedIn).Code, path)
	}
}

func TestGuardedGroupLeavesTheEchoGroupUnchanged(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, func(d *httpopenapi.Document) httprouter.Handler {
		return httprouter.RegisterFunc(func(g *echo.Group) {
			d.On(g, httpopenapi.Guarded(requiredGuard("api", "jwt.auth"))).GET("/guarded", ok)
			g.GET("/open", ok)
		})
	})

	w := get(t, e, "/open", nil)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Empty(t, w.Header().Values("X-Mark"), "the guard doesn't run")
	assert.Equal(t, http.StatusUnauthorized, get(t, e, "/guarded", nil).Code)
}

func TestNestedGroupMiddlewareSeesThePrincipal(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.Group("/admin", requireAdmin).GET("/users", ok)
	}, httpopenapi.Guarded(requiredGuard("api", "jwt.auth"))))

	w := get(t, e, "/admin/users", signedIn)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, []string{"api", "admin"}, w.Header().Values("X-Mark"), "the guard runs first")
}

func TestEchoGroupMiddlewareAroundOn(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, func(d *httpopenapi.Document) httprouter.Handler {
		return httprouter.RegisterFunc(func(g *echo.Group) {
			g.Use(mark("before"))

			r := d.On(g, httpopenapi.Guarded(requiredGuard("api", "jwt.auth")))

			g.Use(mark("after"))
			r.GET("/sites", ok)
		})
	})

	assert.Equal(t, []string{"before", "api"}, get(t, e, "/sites", signedIn).Header().Values("X-Mark"),
		"middleware added before On runs before the guard; added after, it doesn't reach the route")
}

func TestUseRunsAfterTheGroupsGuard(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.Use(mark("use"))
		g.GET("/sites", ok)
	}, httpopenapi.Guarded(requiredGuard("api", "jwt.auth"))))

	assert.Equal(t, []string{"api", "use"}, get(t, e, "/sites", signedIn).Header().Values("X-Mark"))
}

func TestGuardedRouteRunsWhereItStands(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/sites", ok,
			httpopenapi.Middleware(mark("a")),
			httpopenapi.Guarded(requiredGuard("api", "jwt.auth")),
			httpopenapi.Middleware(mark("b")),
		)
	}, httpopenapi.Guarded(optionalGuard("group", "jwt.auth"))))

	assert.Equal(t, []string{"group", "a", "api", "b"}, get(t, e, "/sites", signedIn).Header().Values("X-Mark"),
		"the group's guard first, then the route's in order")

	w := get(t, e, "/sites", nil)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Equal(t, []string{"group", "a", "api"}, w.Header().Values("X-Mark"))
}

func TestUnmatchedPathsStay404(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/sites", ok)
	}, httpopenapi.Guarded(requiredGuard("api", "jwt.auth"))))

	w := get(t, e, "/nope", nil)

	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Empty(t, w.Header().Values("X-Mark"))
}

func TestNilGuardIsLeftOut(t *testing.T) {
	t.Parallel()

	var typedNil *guard

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/sites", ok, httpopenapi.Guarded(nil), httpopenapi.Guarded(typedNil))
	}, httpopenapi.Guarded(nil), httpopenapi.Guarded(typedNil)))

	require.Equal(t, http.StatusOK, get(t, e, "/sites", nil).Code, "no guard runs")

	op := operation(t, load(t, e, httpopenapi.DefaultPath), http.MethodGet, "/sites")

	assert.Nil(t, op.Security, "the operation has no security")
	assert.Nil(t, op.Responses.Status(http.StatusUnauthorized))
}
