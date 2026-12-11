# Spec Delta

## RENAMED Requirements

- FROM: `### Requirement: The in-memory connector links apps as replicas`
- TO: `### Requirement: The in-memory backend links apps as replicas`

## MODIFIED Requirements

### Requirement: The in-memory backend links apps as replicas

Apps registering the in-memory backend on one shared hub SHALL behave as replicas of one service: a broadcast from one SHALL reach every app on the hub whose receiver runs, the sender's own included as an echo the core drops, through the core's frame, under the core's delivery rules.

#### Scenario: Two apps
- **WHEN** apps A and B share a hub, both run their receivers, and A broadcasts on a topic B subscribes to
- **THEN** B's subscriber is called once

#### Scenario: Separate hubs
- **WHEN** apps A and B use different hubs
- **THEN** neither receives the other's broadcasts
