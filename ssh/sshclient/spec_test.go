package sshclient_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/ssh/sshclient"
)

func TestSettingsDefaultWhenZero(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 10*time.Second, sshclient.ConnectTimeout(sshclient.Settings{}))
	assert.Equal(t, 15*time.Second, sshclient.KeepAliveInterval(sshclient.Settings{}))
	assert.Equal(t, time.Second, sshclient.ConnectTimeout(sshclient.Settings{ConnectTimeout: time.Second}))
	assert.Equal(t, time.Second, sshclient.KeepAliveInterval(sshclient.Settings{KeepAliveInterval: time.Second}))
}
