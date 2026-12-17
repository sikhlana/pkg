# Spec Delta

## ADDED Requirements

### Requirement: Each half connects at amqpclient's default developer settings

Each half SHALL build its RabbitMQ connection from the `amqp.client` section, which holds only amqpclient's operator config, at amqpclient's default developer settings, so its connect timeout, heartbeat and reconnect interval are amqpclient's defaults.

#### Scenario: A half opens
- **WHEN** the backend's send half opens
- **THEN** its connection uses amqpclient's default connect timeout, heartbeat and reconnect interval

## MODIFIED Requirements

### Requirement: Retry delays come from the configured tiers

The backend SHALL take its retry tiers, a list of delays, from the module's developer settings, not operator config, defaulting to the powers of two from 1s to 512s. A retry delay, whether the policy's backoff or one a handler asks for, beyond the longest tier SHALL use the longest tier, logged once per queue.

#### Scenario: The default tiers
- **WHEN** the developer's settings give no retry tiers and a message is retried after the queue policy's default 5m maximum retry delay
- **THEN** it waits on the 512s tier

#### Scenario: A backoff beyond the tiers
- **WHEN** the tiers are 1s and 2s and the policy's backoff for a retry is 4s
- **THEN** the message waits on the 2s tier, and the queue logs the capped delay once

### Requirement: The backend validates its section when it opens

The backend SHALL validate its config section only when one of its halves opens, reporting every problem at once, each under `amqp.`.

#### Scenario: An invalid selected section
- **WHEN** `mode` is `amqp` and the section has no `client.addrs`
- **THEN** startup fails reporting `amqp.client.addrs`

#### Scenario: Not selected
- **WHEN** the app also lists queue's local backend, `mode` is `local` and the `amqp` section is empty
- **THEN** startup succeeds and no connection is made
