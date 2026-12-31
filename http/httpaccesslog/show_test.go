package httpaccesslog_test

import (
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/http/httpaccesslog"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpserver/requestinfo"
)

// showing lists names for the request, as a handler or its middleware does, then calls next.
func showing(next http.HandlerFunc, names ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		httpaccesslog.Show(r.Context(), names...)
		next(w, r)
	}
}

// ids returns the path values of a route with id as its one value.
func ids(id string) []requestinfo.Value {
	return []requestinfo.Value{{Name: "id", Value: id}}
}

func TestAHandlersNamesAreShownForItsRequest(t *testing.T) {
	t.Parallel()

	ok := answer(http.StatusOK)

	tests := []struct {
		name string
		// server is what the server's settings list.
		server  []string
		handler http.HandlerFunc
		path    string
		// want are the attributes the line holds, "" for none.
		want map[string]string
	}{
		{
			"beside the server's names",
			[]string{"page"},
			reportRoute("/users/:id", ids("42"), showing(ok, "id")),
			"/users/42?page=2&token=" + secret,
			map[string]string{"params.id": "42", "query": "page=2&token=***"},
		},
		{
			"a handler that lists nothing",
			[]string{"page"},
			reportRoute("/invites/:id", ids(secret), ok),
			"/invites/" + secret + "?page=2",
			map[string]string{"params.id": "***", "query": "page=2"},
		},
		{
			"several calls",
			nil,
			reportRoute("/users/:id", ids("42"), showing(showing(ok, "page", "sort"), "id")),
			"/users/42?page=2&sort=name&token=" + secret,
			map[string]string{"params.id": "42", "query": "page=2&sort=name&token=***"},
		},
		{
			"a handler that reports no route",
			nil,
			showing(ok, "page"),
			"/users?page=2&token=" + secret,
			map[string]string{"route": "", "query": "page=2&token=***"},
		},
		{
			"an empty name",
			nil,
			reportRoute("/users/:id", ids("42"), showing(ok, "", "id")),
			"/users/42?=" + secret,
			map[string]string{"params.id": "42", "query": "=***"},
		},
		{
			"a router inside another",
			nil,
			reportRoute("/tenants/:id/*", ids("acme"), showing(reportRoute("/invites/:id", ids(secret), ok), "id")),
			"/tenants/acme/invites/" + secret + "?page=2",
			map[string]string{"route": "/invites/:id", "params.id": "***", "query": "page=***"},
		},
		{
			"a router inside another that lists its own",
			nil,
			reportRoute("/tenants/:id/*", ids("acme"), showing(
				reportRoute("/invites/:id", ids(secret), showing(ok, "page")),
				"id",
			)),
			"/tenants/acme/invites/" + secret + "?page=2",
			map[string]string{"route": "/invites/:id", "params.id": "***", "query": "page=2"},
		},
		{
			"a router inside another with the same template",
			nil,
			reportRoute("/:id/*", ids("acme"), showing(reportRoute("/:id/*", ids(secret), ok), "id")),
			"/acme/" + secret + "/x",
			map[string]string{"route": "/:id/*", "params.id": "***"},
		},
		{
			"a router inside another with the same path values",
			nil,
			reportRoute("/users/:id/*", ids("42"), showing(reportRoute("/invites/:id", ids("42"), ok), "id", "code")),
			"/users/42/invites/42?code=" + secret,
			map[string]string{"route": "/invites/:id", "params.id": "***", "query": "code=***"},
		},
		{
			"names listed before a route with no template",
			nil,
			showing(reportRoute("", nil, ok), "code"),
			"/?code=" + secret,
			map[string]string{"query": "code=***"},
		},
		{
			"one route reported twice",
			nil,
			reportRoute("/users/:id", ids("42"), showing(reportRoute("/users/:id", ids("42"), ok), "id")),
			"/users/42",
			map[string]string{"route": "/users/:id", "params.id": "42"},
		},
		{
			"names listed before routing",
			nil,
			showing(reportRoute("/users/:id", ids(secret), ok), "id"),
			"/users/" + secret,
			map[string]string{"route": "/users/:id", "params.id": "***"},
		},
		{
			"names listed before routing, and more after it",
			nil,
			showing(reportRoute("/users/:id", ids(secret), showing(ok, "page")), "id"),
			"/users/" + secret + "?page=2",
			map[string]string{"params.id": "***", "query": "page=2"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := site{handler: tt.handler}
			s.spec.Settings.Show = tt.server

			got := only(t, s.run(t, get(t, tt.path)))

			for key, value := range tt.want {
				assert.Equal(t, value, got.Attrs[key], key)
			}

			assert.NotContains(t, got.JSON, secret)
		})
	}
}

// The next request on the server starts with no names of its own.
func TestAHandlersNamesEndWithItsRequest(t *testing.T) {
	t.Parallel()

	served := 0

	s := site{handler: func(w http.ResponseWriter, r *http.Request) {
		served++

		if served == 1 {
			httpaccesslog.Show(r.Context(), "page")
		}

		w.WriteHeader(http.StatusOK)
	}}

	records := s.run(t, func(client *http.Client, url string) {
		get(t, "/?page=2")(client, url)
		get(t, "/?page=2")(client, url)
	})

	if assert.Len(t, records, 2) {
		assert.Equal(t, "page=2", records[0].Attrs["query"])
		assert.Equal(t, "page=***", records[1].Attrs["query"])
	}
}

// The slice every request lists has room to spare, so names appended to it in place would land in one array and show on
// each other's lines.
func TestRequestsDontShareTheirNames(t *testing.T) {
	t.Parallel()

	const requests = 10

	names := make([]string, 0, 8)
	names = append(names, "page")

	var listed sync.WaitGroup

	listed.Add(requests)

	s := site{handler: func(w http.ResponseWriter, r *http.Request) {
		httpaccesslog.Show(r.Context(), names...)
		httpaccesslog.Show(r.Context(), strings.TrimPrefix(r.URL.Path, "/"))

		// No line is written until every request has listed its own.
		listed.Done()
		listed.Wait()

		w.WriteHeader(http.StatusOK)
	}}

	var query strings.Builder

	query.WriteString("page=2")

	for n := range requests {
		fmt.Fprintf(&query, "&n%d=v", n)
	}

	records := s.run(t, func(client *http.Client, url string) {
		var sent sync.WaitGroup

		for n := range requests {
			sent.Go(func() { get(t, fmt.Sprintf("/n%d?%s", n, query.String()))(client, url) })
		}

		sent.Wait()
	})

	var got []string

	for _, r := range records {
		for entry := range strings.SplitSeq(r.Attrs["query"], "&") {
			if !strings.HasSuffix(entry, "=***") && entry != "page=2" {
				got = append(got, entry)
			}
		}
	}

	slices.Sort(got)

	assert.Equal(t, []string{"n0=v", "n1=v", "n2=v", "n3=v", "n4=v", "n5=v", "n6=v", "n7=v", "n8=v", "n9=v"}, got)
}

func TestShowDoesNothingWithoutAnAccessLog(t *testing.T) {
	t.Parallel()

	handler := showing(answer(http.StatusNoContent), "id")

	// On a server without the middleware, whose handler this serves as.
	bare := httpserver.MiddlewareFunc(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		next.ServeHTTP(w, r)
	})

	assert.NotPanics(t, func() { standalone(t, bare, handler) })

	// And behind one whose level the logger doesn't handle.
	hidden := site{handler: handler}
	hidden.spec.Config.Level = slog.LevelDebug

	assert.Empty(t, hidden.run(t, get(t, "/")))
}

// Under -race, it fails if a handler that outlived its timeout can't list names while and after its line is written.
func TestAHandlerStillRunningCanListNames(t *testing.T) {
	t.Parallel()

	rec := newRecorder(slog.LevelInfo)
	returned := make(chan struct{})

	timeout := httpserver.MiddlewareFunc(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		http.TimeoutHandler(next, 10*time.Millisecond, "").ServeHTTP(w, r)
	})

	s := site{
		handler: reportRoute("/users/:id", ids("42"), func(_ http.ResponseWriter, r *http.Request) {
			defer close(returned)

			<-r.Context().Done()

			for ended := time.Now(); len(rec.all()) == 0 && time.Since(ended) < 5*time.Second; {
				httpaccesslog.Show(r.Context(), "page")
			}

			httpaccesslog.Show(r.Context(), "id")
		}),
		middleware: []httpserver.Middleware{timeout},
	}

	s.serve(t, rec, get(t, "/users/42"))
	<-returned

	got := only(t, rec.all())
	assert.Equal(t, "503", got.Attrs["status"])
	assert.Equal(t, "***", got.Attrs["params.id"])
}
