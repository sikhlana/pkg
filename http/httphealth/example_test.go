package httphealth_test

import (
	"context"
	"fmt"
	"net/http"

	"go.saifmahmud.name/pkg/http/httphealth"
	"go.saifmahmud.name/pkg/http/httpserver"
)

// The probes, served without fx under /health on a server the app builds itself.
func Example() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	checker, err := httphealth.New(httphealth.Params{
		Checks: []httphealth.Check{
			{Name: "db", CheckFunc: func(context.Context) error { return nil }},
		},
		ComponentName: "notary",
	})
	if err != nil {
		panic(err)
	}

	probes := httphealth.NewHandler(httphealth.HandlerParams{Checker: checker})

	mux := http.NewServeMux()
	mux.Handle("/health/", http.StripPrefix("/health", probes))

	s, err := httpserver.NewProvider(httpserver.ProviderParams{})(
		httpserver.Spec{Config: httpserver.Config{Host: "127.0.0.1"}, Handler: mux},
	)
	if err != nil {
		panic(err)
	}

	err = s.Listen(ctx)
	if err != nil {
		panic(err)
	}

	done := make(chan error, 1)

	go func() { done <- s.Serve(ctx) }()

	for _, path := range []string{"/health/healthz", "/health/readyz"} {
		status, _, fetchErr := fetch(ctx, s.Addr(), path)
		if fetchErr != nil {
			panic(fetchErr)
		}

		fmt.Println(path, status)
	}

	cancel()

	err = <-done
	if err != nil {
		panic(err)
	}

	// Output:
	// /health/healthz 200
	// /health/readyz 200
}
