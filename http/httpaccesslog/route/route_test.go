package route_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpaccesslog"
	"go.saifmahmud.name/pkg/http/httpaccesslog/route"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpserver/requestinfo"
)

// secret stands for a value that must never be logged.
const secret = "8F3A1C"

// line is what a test reads of one access line.
type line struct {
	Route  string            `json:"route"`
	Params map[string]string `json:"params"`
	Query  string            `json:"query"`
	Status int               `json:"status"`
}

// lines is a log's writer that keeps every line.
type lines struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lines) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.buf.Write(b)
}

// all returns every line written so far, failing the test if one holds the secret.
func (l *lines) all(t *testing.T) []line {
	t.Helper()

	l.mu.Lock()
	defer l.mu.Unlock()

	assert.NotContains(t, l.buf.String(), secret)

	var all []line

	for text := range strings.Lines(l.buf.String()) {
		var parsed line

		require.NoError(t, json.Unmarshal([]byte(text), &parsed))

		all = append(all, parsed)
	}

	return all
}

// serve returns an Echo router behind an access log that shows the names in show, with a group of its own for each
// handler's register, as httprouter gives each one, and the log's lines.
func serve(t *testing.T, show []string, registers ...func(g *echo.Group)) (http.Handler, *lines) {
	t.Helper()

	e := echo.New()
	e.Use(report)

	for _, register := range registers {
		register(e.Group(""))
	}

	return logging(t, show, e)
}

// logging returns h behind an access log that shows the names in show, and the log's lines.
func logging(t *testing.T, show []string, h http.Handler) (http.Handler, *lines) {
	t.Helper()

	log := new(lines)

	m, err := httpaccesslog.NewProvider(httpaccesslog.ProviderParams{
		Logger: slog.New(slog.NewJSONHandler(log, nil)),
	})(httpaccesslog.Spec{Show: show})
	require.NoError(t, err)

	return httpserver.Chain(h, m), log
}

// report reports the matched route, as httprouter's first middleware does.
func report(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		if info, ok := requestinfo.FromContext(c.Request().Context()); ok {
			var values []requestinfo.Value

			for _, p := range c.PathValues() {
				values = append(values, requestinfo.Value(p))
			}

			info.SetRoute(requestinfo.Route{Template: c.RouteInfo().Path, Values: values})
		}

		return next(c)
	}
}

// ok answers 200.
func ok(c *echo.Context) error {
	return c.NoContent(http.StatusOK)
}

// get requests target from h.
func get(t *testing.T, h http.Handler, target string) {
	t.Helper()

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil))
}

func TestAGroupsNamesCoverItsHandlersRoutesAlone(t *testing.T) {
	t.Parallel()

	users := func(g *echo.Group) {
		g.Use(route.Show("id"))
		g.GET("/users/:id", ok)
		g.GET("/users/:id/posts", ok)
	}
	invites := func(g *echo.Group) { g.GET("/invites/:id", ok) }

	h, log := serve(t, nil, users, invites)

	get(t, h, "/users/42")
	get(t, h, "/users/42/posts")
	get(t, h, "/invites/"+secret)

	assert.Equal(t, []line{
		{Route: "/users/:id", Params: map[string]string{"id": "42"}, Status: http.StatusOK},
		{Route: "/users/:id/posts", Params: map[string]string{"id": "42"}, Status: http.StatusOK},
		{Route: "/invites/:id", Params: map[string]string{"id": "***"}, Status: http.StatusOK},
	}, log.all(t))
}

func TestARoutesNamesCoverItAlone(t *testing.T) {
	t.Parallel()

	h, log := serve(t, nil, func(g *echo.Group) {
		g.GET("/users/:id", ok)
		g.GET("/users/:id/posts", ok, route.Show("page"))
	})

	get(t, h, "/users/"+secret+"/posts?page=2")
	get(t, h, "/users/"+secret+"?page=2")

	assert.Equal(t, []line{
		{Route: "/users/:id/posts", Params: map[string]string{"id": "***"}, Query: "page=2", Status: http.StatusOK},
		{Route: "/users/:id", Params: map[string]string{"id": "***"}, Query: "page=***", Status: http.StatusOK},
	}, log.all(t))
}

func TestTheServersTheGroupsAndTheRoutesNamesAddUp(t *testing.T) {
	t.Parallel()

	h, log := serve(t, []string{"page"}, func(g *echo.Group) {
		g.Use(route.Show("id"))
		g.GET("/users/:id", ok, route.Show("sort"))
	})

	get(t, h, "/users/42?page=2&sort=name&token="+secret)

	assert.Equal(t, []line{{
		Route:  "/users/:id",
		Params: map[string]string{"id": "42"},
		Query:  "page=2&sort=name&token=***",
		Status: http.StatusOK,
	}}, log.all(t))
}

func TestAGuardKeepsTheNamesListedAfterItMasked(t *testing.T) {
	t.Parallel()

	guard := func(echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error { return c.NoContent(http.StatusUnauthorized) }
	}

	h, log := serve(t, nil, func(g *echo.Group) {
		g.GET("/after/:id", ok, guard, route.Show("id"))
		g.GET("/ahead/:id", ok, route.Show("id"), guard)
	})

	get(t, h, "/after/"+secret)
	get(t, h, "/ahead/42")

	assert.Equal(t, []line{
		{Route: "/after/:id", Params: map[string]string{"id": "***"}, Status: http.StatusUnauthorized},
		{Route: "/ahead/:id", Params: map[string]string{"id": "42"}, Status: http.StatusUnauthorized},
	}, log.all(t))
}

// Echo runs a group's middleware for a request that matched no route, through not-found routes Group.Use adds, unless
// it's told not to, as httprouter tells it.
func TestNamesDontCountForARequestThatMatchedNoRoute(t *testing.T) {
	t.Parallel()

	grouped := echo.New()
	g := grouped.Group("")
	g.Use(route.Show("code"))
	g.GET("/ok", ok)

	whole := echo.New()
	whole.Use(route.Show("code"))
	whole.GET("/ok", ok)

	tests := []struct {
		name   string
		router http.Handler
		method string
		path   string
		status int
	}{
		{"a group's, an unknown path", grouped, http.MethodGet, "/reste", http.StatusNotFound},
		{"a group's, another method", grouped, http.MethodPost, "/ok", http.StatusNotFound},
		{"the router's, an unknown path", whole, http.MethodGet, "/reste", http.StatusNotFound},
		{"the router's, another method", whole, http.MethodPost, "/ok", http.StatusMethodNotAllowed},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h, log := logging(t, nil, tt.router)

			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(
				t.Context(), tt.method, tt.path+"?code="+secret, nil,
			))

			// The same router shows the name on the route it matched.
			get(t, h, "/ok?code=1")

			assert.Equal(t, []line{
				{Query: "code=***", Status: tt.status},
				{Query: "code=1", Status: http.StatusOK},
			}, log.all(t))
		})
	}
}

func TestANotFoundHandlerCanListItsOwnNames(t *testing.T) {
	t.Parallel()

	e := echo.New()
	e.RouteNotFound("/*", func(c *echo.Context) error {
		httpaccesslog.Show(c.Request().Context(), "page")

		return c.NoContent(http.StatusNotFound)
	})

	h, log := logging(t, nil, e)

	get(t, h, "/reste?page=2")

	assert.Equal(t, []line{{Query: "page=2", Status: http.StatusNotFound}}, log.all(t))
}

func TestShowServesWithoutAnAccessLog(t *testing.T) {
	t.Parallel()

	e := echo.New()
	e.GET("/users/:id", ok, route.Show("id"))

	w := httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/users/42", nil))

	assert.Equal(t, http.StatusOK, w.Code)
}

// The slice Show is built from has room to spare, so names appended to it in place would land in the array every
// request shares, and show on each other's lines.
func TestRequestsDontShareTheirNames(t *testing.T) {
	t.Parallel()

	const requests = 50

	names := make([]string, 0, 8)
	names = append(names, "page")

	h, log := serve(t, nil, func(g *echo.Group) {
		g.Use(route.Show(names...))
		g.GET("/users/:own", func(c *echo.Context) error {
			httpaccesslog.Show(c.Request().Context(), c.Param("own"))

			return c.NoContent(http.StatusOK)
		}, route.Show("own"))
	})

	var query strings.Builder

	query.WriteString("page=2")

	for n := range requests {
		fmt.Fprintf(&query, "&n%d=v", n)
	}

	var wg sync.WaitGroup

	for n := range requests {
		wg.Go(func() { get(t, h, fmt.Sprintf("/users/n%d?%s", n, query.String())) })
	}

	wg.Wait()

	// The caller's own slice is its to change.
	names[0] = "changed"

	get(t, h, "/users/none?page=2&changed=1")

	all := log.all(t)
	require.Len(t, all, requests+1)

	for _, l := range all[:requests] {
		var shown []string

		for entry := range strings.SplitSeq(l.Query, "&") {
			if !strings.HasSuffix(entry, "=***") {
				shown = append(shown, entry)
			}
		}

		assert.Equal(t, []string{"page=2", l.Params["own"] + "=v"}, shown)
	}

	assert.Equal(t, "page=2&changed=***", all[requests].Query)
}

// An app that serves only gRPC imports the root package, and shouldn't build Echo for it.
func TestTheRootPackageDoesntBuildEcho(t *testing.T) {
	t.Parallel()

	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "go.saifmahmud.name/pkg/http/httpaccesslog").
		Output()
	require.NoError(t, err)

	deps := strings.Fields(string(out))
	assert.Contains(t, deps, "github.com/felixge/httpsnoop", "the list is the package's")

	for _, dep := range deps {
		assert.NotContains(t, dep, "labstack/echo")
	}
}
