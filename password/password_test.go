package password_test

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/argon2"

	"go.saifmahmud.name/pkg/password"
)

func TestHashTwiceDiffers(t *testing.T) {
	t.Parallel()

	h := newHasher(t, password.Config{Memory: 128 << 10}, password.Settings{Iterations: 2, Parallelism: 2})

	first := hash(t, h, "correct horse")
	second := hash(t, h, "correct horse")

	assert.NotEqual(t, first, second)

	for _, s := range []string{first, second} {
		assert.Regexp(t, `^\$argon2id\$v=19\$m=128,t=2,p=2\$[A-Za-z0-9+/]{22}\$[A-Za-z0-9+/]{43}$`, s,
			"a 16-byte salt and a 32-byte key under the configured parameters")
	}
}

func TestVerifyRightPassword(t *testing.T) {
	t.Parallel()

	h := newHasher(t, small, fast)

	res, err := h.Verify(t.Context(), "correct horse", hash(t, h, "correct horse"))
	require.NoError(t, err)
	assert.Equal(t, password.Result{Match: true}, res)
}

func TestVerifyWrongPassword(t *testing.T) {
	t.Parallel()

	h := newHasher(t, small, fast)

	res, err := h.Verify(t.Context(), "battery staple", hash(t, h, "correct horse"))
	require.NoError(t, err)
	assert.Equal(t, password.Result{}, res)
}

func TestVerifyHashUnderOlderParameters(t *testing.T) {
	t.Parallel()

	old := hash(
		t,
		newHasher(t, password.Config{Memory: 32 << 20}, password.Settings{Iterations: 2, Parallelism: 1}),
		"correct horse",
	)

	res, err := newHasher(t, password.Config{Memory: 64 << 20}, password.Settings{Iterations: 3, Parallelism: 4}).
		Verify(t.Context(), "correct horse", old)
	require.NoError(t, err)
	assert.True(t, res.Match)
	assert.True(t, res.NeedsRehash)
}

func TestVerifyNotAnArgon2idHash(t *testing.T) {
	t.Parallel()

	for name, s := range map[string]string{
		"bcrypt":    "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy",
		"arbitrary": "not a hash",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := newHasher(t, small, fast).Verify(t.Context(), "correct horse", s)
			require.ErrorIs(t, err, password.ErrInvalidHash)
		})
	}
}

func TestVerifyChecksTheStoredHashBeforeDeriving(t *testing.T) {
	t.Parallel()

	salt := b64(bytes.Repeat([]byte("s"), 16))
	key := b64(bytes.Repeat([]byte("k"), 32))

	for name, s := range map[string]string{
		"zero iterations": "$argon2id$v=19$m=64,t=0,p=1$" + salt + "$" + key,
		"a 4-byte key":    "$argon2id$v=19$m=64,t=1,p=1$" + salt + "$" + b64([]byte("kkkk")),
		"an empty key":    "$argon2id$v=19$m=64,t=1,p=1$" + salt + "$",
		"4 GiB of memory": "$argon2id$v=19$m=4194304,t=1,p=1$" + salt + "$" + key,
		"a 65-byte salt":  "$argon2id$v=19$m=64,t=1,p=1$" + b64(bytes.Repeat([]byte("s"), 65)) + "$" + key,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var derived int

			h := newHasher(t, small, fast)
			countDerivations(h, &derived)

			_, err := h.Verify(t.Context(), "correct horse", s)
			require.ErrorIs(t, err, password.ErrInvalidHash)
			assert.Zero(t, derived)
		})
	}
}

func TestVerifyNeedsRehash(t *testing.T) {
	t.Parallel()

	salt := bytes.Repeat([]byte("s"), 16)

	for name, tc := range map[string]struct {
		hash string
		want password.Result
	}{
		"current parameters":    {phcString("correct horse", 64, 1, 1, salt, 32), password.Result{Match: true}},
		"raised iterations":     {phcString("correct horse", 64, 2, 1, salt, 32), password.Result{Match: true, NeedsRehash: true}},
		"other memory":          {phcString("correct horse", 32, 1, 1, salt, 32), password.Result{Match: true, NeedsRehash: true}},
		"other lanes":           {phcString("correct horse", 64, 1, 2, salt, 32), password.Result{Match: true, NeedsRehash: true}},
		"a 16-byte key":         {phcString("correct horse", 64, 1, 1, salt, 16), password.Result{Match: true, NeedsRehash: true}},
		"a 64-byte key":         {phcString("correct horse", 64, 1, 1, salt, 64), password.Result{Match: true, NeedsRehash: true}},
		"an 8-byte salt":        {phcString("correct horse", 64, 1, 1, salt[:8], 32), password.Result{Match: true, NeedsRehash: true}},
		"a non-match, outdated": {phcString("battery staple", 64, 2, 1, salt, 32), password.Result{}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			res, err := newHasher(t, small, fast).Verify(t.Context(), "correct horse", tc.hash)
			require.NoError(t, err)
			assert.Equal(t, tc.want, res)
		})
	}
}

func TestRaisedIterationsNeedRehash(t *testing.T) {
	t.Parallel()

	old := hash(
		t,
		newHasher(t, password.Config{Memory: 64 << 10}, password.Settings{Iterations: 2, Parallelism: 1}),
		"correct horse",
	)

	res, err := newHasher(t, password.Config{Memory: 64 << 10}, password.Settings{Iterations: 3, Parallelism: 1}).
		Verify(t.Context(), "correct horse", old)
	require.NoError(t, err)
	assert.Equal(t, password.Result{Match: true, NeedsRehash: true}, res)
}

func TestConcurrentHashesAreCapped(t *testing.T) {
	t.Parallel()

	h := newHasher(
		t,
		password.Config{Memory: 64 << 10, MaxConcurrent: 2},
		password.Settings{Iterations: 1, Parallelism: 1},
	)
	stored := hash(t, h, "correct horse")

	var (
		running, peak atomic.Int32
		two           = make(chan struct{})
		once          sync.Once
	)

	// Each derivation holds until two run at once, so a cap that lets only one through times out, once, and fails.
	password.SetDerive(h, func(pw, salt []byte, iterations, memoryKiB uint32, lanes uint8, keyLen uint32) []byte {
		n := running.Add(1)
		defer running.Add(-1)

		for {
			p := peak.Load()

			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}

		if n == 2 {
			once.Do(func() { close(two) })
		}

		select {
		case <-two:
		case <-time.After(5 * time.Second):
			once.Do(func() { close(two) })
		}

		return argon2.IDKey(pw, salt, iterations, memoryKiB, lanes, keyLen)
	})

	var (
		wg      sync.WaitGroup
		matched atomic.Int32
	)

	for range 10 {
		wg.Go(func() {
			if res, err := h.Verify(t.Context(), "correct horse", stored); err == nil && res.Match {
				matched.Add(1)
			}
		})
	}

	wg.Wait()

	assert.Equal(t, int32(2), peak.Load())
	assert.Equal(t, int32(10), matched.Load())
}

func TestCancelledWaiterGivesUp(t *testing.T) {
	t.Parallel()

	// The bubble lets synctest.Wait confirm the waiter is blocked in acquire before its context is cancelled, so the
	// test exercises giving up while waiting rather than the check made before waiting.
	synctest.Test(t, func(t *testing.T) {
		h := newHasher(
			t,
			password.Config{Memory: 64 << 10, MaxConcurrent: 1},
			password.Settings{Iterations: 1, Parallelism: 1},
		)

		var (
			unblock = make(chan struct{})
			calls   atomic.Int32
		)

		password.SetDerive(h, func(pw, salt []byte, iterations, memoryKiB uint32, lanes uint8, keyLen uint32) []byte {
			if calls.Add(1) == 1 {
				<-unblock
			}

			return argon2.IDKey(pw, salt, iterations, memoryKiB, lanes, keyLen)
		})

		done := make(chan error, 1)

		go func() {
			_, err := h.Hash(t.Context(), "correct horse")

			done <- err
		}()

		synctest.Wait()

		ctx, cancel := context.WithCancel(t.Context())
		waiting := make(chan error, 1)

		go func() {
			_, err := h.Hash(ctx, "battery staple")

			waiting <- err
		}()

		synctest.Wait()

		select {
		case err := <-waiting:
			require.Failf(t, "the waiter returned before its context was cancelled", "error: %v", err)
		default:
		}

		cancel()

		require.ErrorIs(t, <-waiting, context.Canceled)

		close(unblock)

		require.NoError(t, <-done)
		assert.Equal(t, int32(1), calls.Load(), "the cancelled call hashed nothing")
	})
}

func TestOverlongPasswordsAreRefused(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("a", 2048)
	h := newHasher(t, small, fast)

	var derived int

	stored := hash(t, h, "correct horse")
	countDerivations(h, &derived)

	_, err := h.Hash(t.Context(), long)
	require.ErrorIs(t, err, password.ErrTooLong)

	_, err = h.Verify(t.Context(), long, stored)
	require.ErrorIs(t, err, password.ErrTooLong)

	assert.Zero(t, derived)
}

func TestPasswordAtTheLimitIsHashed(t *testing.T) {
	t.Parallel()

	h := newHasher(t, small, fast)
	pw := strings.Repeat("a", 1024)

	res, err := h.Verify(t.Context(), pw, hash(t, h, pw))
	require.NoError(t, err)
	assert.True(t, res.Match)
}

func TestCancelledContextWithAFreeSlotHashesNothing(t *testing.T) {
	t.Parallel()

	h := newHasher(t, small, fast)
	stored := hash(t, h, "correct horse")

	var derived atomic.Int32

	password.SetDerive(h, func(pw, salt []byte, iterations, memoryKiB uint32, lanes uint8, keyLen uint32) []byte {
		derived.Add(1)

		return argon2.IDKey(pw, salt, iterations, memoryKiB, lanes, keyLen)
	})

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	for range 100 {
		_, err := h.Hash(ctx, "correct horse")
		require.ErrorIs(t, err, context.Canceled)

		_, err = h.Verify(ctx, "correct horse", stored)
		require.ErrorIs(t, err, context.Canceled)
	}

	assert.Zero(t, derived.Load())
}
