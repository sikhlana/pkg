# amqpqueue Specification Delta

## REMOVED Requirements

### Requirement: The backend validates its section when it opens

**Reason**: A broker's backend is built only once something uses the broker, so its section is checked then.

**Migration**: None. An invalid section in use still fails startup, under its full key. What checking promises is under "The backend checks its section when it's built".

## ADDED Requirements

### Requirement: The backend checks its section when it's built

The module SHALL register a queue backend named `amqp`, built for each broker in use that resolves to it from that broker's `amqp` section. Building it SHALL check the section and connect to nothing, and SHALL fail startup with every problem at once, each under its full key.

#### Scenario: An invalid section in use
- **WHEN** the broker `main` resolves to `amqp`, something sends to it, and its section has no `client.addrs`
- **THEN** startup fails reporting `queue.main.amqp.client.addrs`

#### Scenario: Another backend picked
- **WHEN** the app also lists queue's memory backend, `main` has `backend: memory`, and its `amqp` section is empty
- **THEN** startup succeeds and no connection is made

#### Scenario: Two brokers over RabbitMQ
- **WHEN** the brokers `main` and `partner` each name a RabbitMQ of their own, and the app sends to both
- **THEN** each message reaches its own broker

### Requirement: Connections are named after their broker

Each half's connection SHALL carry a name that says which of the app's brokers it's for and which half it is, so RabbitMQ's list of connections and the client's logs tell them apart.

#### Scenario: Two brokers on one RabbitMQ
- **WHEN** the brokers `main` and `bulk` name the same RabbitMQ and the app sends to both
- **THEN** RabbitMQ lists the connections `queue.main.send` and `queue.bulk.send`
