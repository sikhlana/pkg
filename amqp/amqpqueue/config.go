package amqpqueue

import (
	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/config/configvalidator"
)

// Config is the amqp backend's section of the app's queue config, under the key amqp. The backend validates it
// when one of its halves opens, reporting each problem under amqp., so the app's section marks it validate:"-". The
// retry tiers are the developer's [Settings].
type Config struct {
	// Client is the RabbitMQ connection both halves connect with, each its own, at amqpclient's default developer
	// settings.
	Client amqpclient.Config `mapstructure:"client"`
}

// section holds Config under its key in queue's config, so problems are reported as an operator writes them.
type section struct {
	AMQP Config `mapstructure:"amqp"`
}

// validateSection returns every problem with c, each under amqp.
func (c Config) validateSection() error {
	return configvalidator.Validate(&section{AMQP: c})
}
