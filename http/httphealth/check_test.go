package httphealth_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httphealth"
)

func TestCheckRunsOutOfTime(t *testing.T) {
	t.Parallel()

	started := make(chan time.Time, 1)

	h := handler(t, httphealth.Check{
		Name:    "slow",
		Timeout: 100 * time.Millisecond,
		CheckFunc: func(context.Context) error {
			started <- time.Now()

			time.Sleep(time.Second)

			return nil
		},
	})

	status, body := ready(t, h, "/readyz")
	answered := time.Now()

	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Contains(t, body.Failures["slow"], "Timeout")
	assert.Less(t, answered.Sub(<-started), 500*time.Millisecond, "the response didn't wait for the check")
}

func TestCheckHonouringItsContextStopsAtItsTimeout(t *testing.T) {
	t.Parallel()

	stopped := make(chan error, 1)

	h := handler(t, httphealth.Check{
		Name:    "slow",
		Timeout: 100 * time.Millisecond,
		CheckFunc: func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				stopped <- ctx.Err()
			case <-time.After(5 * time.Second):
				stopped <- nil
			}

			return ctx.Err()
		},
	})

	status, _ := ready(t, h, "/readyz")
	assert.Equal(t, http.StatusServiceUnavailable, status)
	require.ErrorIs(t, waitFor(t, stopped), context.DeadlineExceeded, "the check's context ended at its timeout")
}

func TestCheckDefaultTimeout(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 5*time.Second, httphealth.DefaultCheckTimeout)
	assert.Equal(t, httphealth.DefaultCheckTimeout, httphealth.ConfigTimeout(httphealth.Check{Name: "db"}))
	assert.Equal(t, time.Second, httphealth.ConfigTimeout(httphealth.Check{Name: "db", Timeout: time.Second}))
}

// client stands in for an app's database client.
type client struct {
	pings toggle
}

func (c *client) Ping(ctx context.Context) error {
	return c.pings.check(ctx)
}

func TestCheckFromADependency(t *testing.T) {
	t.Parallel()

	db := &client{}

	var h *httphealth.Handler

	app := fxtest.New(t,
		httphealth.Module,
		fx.Supply(db),
		httphealth.ProvideCheck("db", func(c *client) httphealth.CheckFunc { return c.Ping }),
		fx.Populate(&h),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	status, _ := ready(t, h, "/readyz")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, 1, db.pings.runs())

	db.pings.set(errors.New("connection refused"))

	status, body := ready(t, h, "/readyz")
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Equal(t, map[string]string{"db": "connection refused"}, body.Failures, "run under the name db")
}

func TestCheckTimeoutThroughProvideCheck(t *testing.T) {
	t.Parallel()

	var h *httphealth.Handler

	app := fxtest.New(t,
		httphealth.Module,
		httphealth.ProvideCheck("slow", func() httphealth.CheckFunc {
			return func(ctx context.Context) error {
				<-ctx.Done()

				return ctx.Err()
			}
		}, httphealth.WithCheckTimeout(100*time.Millisecond)),
		fx.Populate(&h),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	began := time.Now()
	status, body := ready(t, h, "/readyz")

	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Contains(t, body.Failures, "slow")
	assert.Less(t, time.Since(began), time.Second)
}

func TestCheckNilIsLeftOut(t *testing.T) {
	t.Parallel()

	var h *httphealth.Handler

	app := fxtest.New(t,
		httphealth.Module,
		httphealth.ProvideCheck("off", func() httphealth.CheckFunc { return nil }),
		httphealth.ProvideCheck("db", func() httphealth.CheckFunc { return passing }),
		fx.Populate(&h),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	status, body := ready(t, h, "/readyz")
	assert.Equal(t, http.StatusOK, status)
	assert.Empty(t, body.Failures)
}

func TestCheckConstructorErrorFailsStartup(t *testing.T) {
	t.Parallel()

	errBuild := errors.New("no database")

	app := fx.New(
		fx.NopLogger,
		httphealth.Module,
		httphealth.ProvideCheck("db", func() (httphealth.CheckFunc, error) { return nil, errBuild }),
		fx.Invoke(func(*httphealth.Handler) {}),
	)

	require.ErrorIs(t, app.Err(), errBuild)
}

func TestCheckRepeatedNameFailsStartup(t *testing.T) {
	t.Parallel()

	app := fx.New(
		fx.NopLogger,
		httphealth.Module,
		httphealth.ProvideCheck("db", func() httphealth.CheckFunc { return passing }),
		httphealth.ProvideCheck("db", func() httphealth.CheckFunc { return passing }),
		fx.Invoke(func(*httphealth.Handler) {}),
	)

	require.Error(t, app.Err())
	assert.Contains(t, app.Err().Error(), "httphealth:check:db")
}

func TestCheckInvalidNameFailsStartup(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "db:primary", "a b", `a"b`, "café", "DB", "db.primary"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			app := fx.New(
				fx.NopLogger,
				httphealth.Module,
				httphealth.ProvideCheck(name, func() httphealth.CheckFunc { return passing }),
			)

			require.ErrorIs(t, app.Err(), httphealth.ErrInvalidName)
			assert.Contains(t, app.Err().Error(), fmt.Sprintf("%q", name))
		})
	}
}

func TestCheckNameTag(t *testing.T) {
	t.Parallel()

	assert.Equal(t, `name:"httphealth:check:db"`, httphealth.CheckNameTag("db"))
	assert.Equal(t, `group:"httphealth:check"`, httphealth.CheckGroup)
}
