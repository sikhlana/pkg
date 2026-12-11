package httpratelimit_test

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"

	"go.saifmahmud.name/pkg/http/httpratelimit"
)

func TestBucketBurstThenRate(t *testing.T) {
	t.Parallel()

	var ttl time.Duration

	for i := range 3 {
		d := httpratelimit.Decide(ttl, time.Second, 3)
		require.True(t, d.Allowed, "request %d of the burst", i+1)
		assert.Equal(t, 2-i, d.Remaining)

		ttl = d.Next
	}

	refused := httpratelimit.Decide(ttl, time.Second, 3)
	assert.False(t, refused.Allowed, "the fourth at once is refused")
	assert.Equal(t, time.Second, refused.RetryAfter)
	assert.Zero(t, refused.Remaining)

	later := httpratelimit.Decide(ttl-time.Second, time.Second, 3)
	assert.True(t, later.Allowed, "one a second later is allowed")
	assert.Zero(t, later.Remaining)
}

func TestFreshBucketHoldsTheBurst(t *testing.T) {
	t.Parallel()

	d := httpratelimit.Decide(0, 12*time.Second, 5)
	assert.True(t, d.Allowed)
	assert.Equal(t, 12*time.Second, d.Next, "the entry expires when the bucket is full again")
	assert.Equal(t, 4, d.Remaining)
}

// The decisions match x/time/rate's token bucket with the same rate and burst. Request times sit on a whole-millisecond
// grid while every is a whole number of milliseconds plus a third of one, so no request lands exactly on a refill
// boundary, where rate.Limiter's floating-point tokens could decide a tie the other way.
func TestDecisionsMatchXTimeRate(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	decided := map[bool]int{}

	for seed := range uint64(200) {
		rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
		every := time.Duration(1+rng.IntN(2000))*time.Millisecond + 333_333*time.Nanosecond
		burst := 1 + rng.IntN(10)
		limiter := rate.NewLimiter(rate.Every(every), burst)

		// tat is the bucket's theoretical arrival time, as a store keeps it: its lifetime from now on.
		var tat time.Time

		now := start

		for i := range 300 {
			now = now.Add(time.Duration(rng.IntN(int(2*every/time.Millisecond)+1)) * time.Millisecond)

			ttl := max(tat.Sub(now), 0)
			d := httpratelimit.Decide(ttl, every, burst)
			want := limiter.AllowN(now, 1)

			require.Equal(t, want, d.Allowed, "seed %d, request %d, every %s, burst %d", seed, i, every, burst)

			decided[d.Allowed]++

			if d.Allowed {
				tat = now.Add(d.Next)

				assert.Equal(t, int(limiter.TokensAt(now)), d.Remaining, "seed %d, request %d", seed, i)
			}
		}
	}

	assert.Positive(t, decided[true], "some requests are allowed")
	assert.Positive(t, decided[false], "some requests are refused")
}
