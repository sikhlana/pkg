package socks5dialer_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/socks5/socks5dialer"
)

// problems returns what validating cfg found, by key.
func problems(t *testing.T, cfg socks5dialer.Config) map[string]error {
	t.Helper()

	err := configvalidator.Validate(&cfg)
	if err == nil {
		return nil
	}

	found, isErrors := errors.AsType[configvalidator.Errors](err)
	require.True(t, isErrors)

	byKey := map[string]error{}

	for _, e := range found {
		problem, isError := errors.AsType[*configvalidator.Error](e)
		require.True(t, isError)

		byKey[problem.Key] = problem
	}

	return byKey
}

func TestConfigTakesAnAddressWithOrWithoutCredentials(t *testing.T) {
	t.Parallel()

	for _, cfg := range []socks5dialer.Config{
		{Addr: "127.0.0.1:1080"},
		{Addr: "[::1]:1"},
		{Addr: "vpn.internal:65535", User: strings.Repeat("u", 255)},
		{Addr: "vpn.internal:1080", User: "app", Password: configvalue.Literal("s3cret")},
	} {
		assert.Empty(t, problems(t, cfg), cfg.Addr)
	}
}

func TestConfigRefusesAnInvalidAddress(t *testing.T) {
	t.Parallel()

	for _, addr := range []string{"vpn.internal", ":1080", "vpn.internal:", "vpn.internal:0", "vpn.internal:65536", "::1:1080"} {
		found := problems(t, socks5dialer.Config{Addr: addr})

		require.ErrorIs(t, found["addr"], socks5dialer.ErrInvalidAddress, addr)
		assert.Len(t, found, 1)
	}
}

func TestConfigReportsEveryProblemAtOnce(t *testing.T) {
	t.Parallel()

	found := problems(t, socks5dialer.Config{Password: configvalue.Literal("s3cret")})

	require.ErrorContains(t, found["addr"], "required")
	require.ErrorIs(t, found["password"], socks5dialer.ErrPasswordWithoutUser)
	assert.Len(t, found, 2)

	found = problems(t, socks5dialer.Config{Addr: "vpn.internal", User: strings.Repeat("u", 256)})

	require.ErrorIs(t, found["addr"], socks5dialer.ErrInvalidAddress)
	require.ErrorIs(t, found["user"], socks5dialer.ErrUserTooLong)
	assert.Len(t, found, 2)
}
