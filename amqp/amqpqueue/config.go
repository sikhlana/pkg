package amqpqueue

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/config/configvalidator"
)

// maxDefaultTier is the longest of DefaultRetryTiers: 512s, past the core's default 5m retry_max_delay.
const maxDefaultTier = 512 * time.Second

// Config is the amqp connector's section of the app's queue config, under the key amqp. The connector validates it
// when one of its halves opens, reporting each problem under amqp., so the app's section marks it validate:"-".
type Config struct {
	// Client is the RabbitMQ connection both halves connect with, each its own.
	Client amqpclient.Config `mapstructure:"client"`

	// RetryTiers are the delays a retry can wait, each a positive whole number of seconds and each a retry queue,
	// <queue>.retry.<seconds>, the operator provisions. A retry waits on the shortest tier at or above its delay, and on
	// the longest when its delay is longer, so the longest should reach the queue's retry_max_delay. Empty means
	// DefaultRetryTiers.
	RetryTiers []time.Duration `mapstructure:"retry_tiers"`
}

// DefaultRetryTiers returns the tiers an empty Config.RetryTiers stands for: the powers of two from 1s to 512s, which
// cover the queue module's default 5m retry_max_delay.
func DefaultRetryTiers() []time.Duration {
	var tiers []time.Duration

	for d := time.Second; d <= maxDefaultTier; d *= 2 {
		tiers = append(tiers, d)
	}

	return tiers
}

// Validate returns every problem, joined, each under its key: the client's, and each invalid tier's with
// ErrInvalidRetryTier.
func (c Config) Validate() error {
	return errors.Join(configvalidator.ValidateField(&c, &c.Client), tierProblems(c.RetryTiers, ""))
}

// tiers returns the configured tiers sorted, or DefaultRetryTiers when there are none.
func (c Config) tiers() []time.Duration {
	if len(c.RetryTiers) == 0 {
		return DefaultRetryTiers()
	}

	return slices.Sorted(slices.Values(c.RetryTiers))
}

// tierProblems returns a problem, keyed under prefix, for each tier that isn't a positive whole number of seconds.
func tierProblems(tiers []time.Duration, prefix string) error {
	var errs []error

	for i, d := range tiers {
		if d <= 0 || d%time.Second != 0 {
			errs = append(errs, &configvalidator.Error{
				Key: fmt.Sprintf("%sretry_tiers[%d]", prefix, i),
				Err: fmt.Errorf("%w: %s", ErrInvalidRetryTier, d),
			})
		}
	}

	return errors.Join(errs...)
}

// section holds Config under its key in queue's config, so problems are reported as an operator writes them.
type section struct {
	AMQP Config `mapstructure:"amqp"`
}

// validate returns every problem with cfg, each under amqp. A failed validate tag in the client's settings stops the
// walk reaching Config.Validate, so the tiers' problems are added here too, once, and one report lists them all.
func validate(cfg Config) error {
	err := configvalidator.Validate(&section{AMQP: cfg})
	tiers := tierProblems(cfg.RetryTiers, "amqp.")

	if tiers == nil || (err != nil && containsAll(err, tiers)) {
		return err
	}

	return errors.Join(err, tiers)
}

// containsAll reports whether every problem in want is among err's.
func containsAll(err, want error) bool {
	have := map[string]bool{}

	for _, e := range leaves(err) {
		have[e.Error()] = true
	}

	for _, e := range leaves(want) {
		if !have[e.Error()] {
			return false
		}
	}

	return true
}

// leaves returns every *configvalidator.Error in err's tree.
func leaves(err error) []*configvalidator.Error {
	if e, ok := err.(*configvalidator.Error); ok { //nolint:errorlint // A leaf is matched exactly; the tree is walked below.
		return []*configvalidator.Error{e}
	}

	var out []*configvalidator.Error

	switch u := err.(type) { //nolint:errorlint // Unwrapping one level at a time is the walk.
	case interface{ Unwrap() []error }:
		for _, child := range u.Unwrap() {
			out = append(out, leaves(child)...)
		}
	case interface{ Unwrap() error }:
		out = append(out, leaves(u.Unwrap())...)
	}

	return out
}
