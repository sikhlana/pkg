package amqpclient_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
)

func TestModuleProvidesTheProvider(t *testing.T) {
	t.Parallel()

	var p amqpclient.Provider

	app := fxtest.New(t, amqpclient.Module, fx.Populate(&p))

	app.RequireStart().RequireStop()
	assert.NotNil(t, p)
}
