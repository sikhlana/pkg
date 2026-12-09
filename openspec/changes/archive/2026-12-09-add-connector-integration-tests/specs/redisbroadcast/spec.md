# Spec Delta

## MODIFIED Requirements

### Requirement: Works on a single node, a Sentinel setup or a cluster

The connector SHALL publish and subscribe with Redis's plain publish and subscribe commands on every topology redisclient supports, so a message published on any cluster node reaches subscribers on every node.

#### Scenario: A cluster
- **WHEN** one replica publishes through one node of a cluster and another replica is subscribed through a different node
- **THEN** the subscribed replica receives every message

#### Scenario: Clients in cluster mode
- **WHEN** two replicas' clients both target a cluster in cluster mode and one broadcasts
- **THEN** the other receives the message

## ADDED Requirements

### Requirement: A broadcast returns when its context ends

A publish SHALL return an error once its context ends, by deadline or cancellation, even while Redis doesn't answer, so stopping the broadcaster never waits on an unresponsive Redis.

#### Scenario: Redis stops answering
- **WHEN** Redis stops answering commands and a broadcast's context reaches its deadline or is cancelled
- **THEN** the publish returns an error at once, without waiting for Redis
