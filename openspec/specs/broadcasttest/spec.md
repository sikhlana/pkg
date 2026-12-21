# broadcasttest Specification

## Purpose

Lets a consumer's tests check what their code broadcasts, and run several apps in one test as replicas of one service without Redis or HTTP.

## Requirements

### Requirement: The spy records broadcasts

The spy SHALL stand in for an app's broadcaster wherever the app injects the broadcaster's interface, replacing the real one in an fx app, and record every broadcast's topic and value, in order, and SHALL fail broadcasts with an error the test sets until the test clears it.

#### Scenario: Recording
- **WHEN** code under test broadcasts two values on `cache.evict` through the spy
- **THEN** the spy reports both, in order, with their topic

#### Scenario: Replacing the real broadcaster
- **WHEN** an app lists the broadcast module and the test swaps the spy in for the broadcaster's interface
- **THEN** code injecting the interface broadcasts through the spy

#### Scenario: A failing broadcast
- **WHEN** the test sets an error on the spy and the code broadcasts
- **THEN** the broadcast returns that error and is still recorded

### Requirement: The in-memory backend links apps as replicas

Apps registering the in-memory backend on one shared hub SHALL behave as replicas of one service: a broadcast from one SHALL reach every app on the hub whose receiver runs, the sender's own included as an echo the core drops, through the core's frame, under the core's delivery rules.

#### Scenario: Two apps
- **WHEN** apps A and B share a hub, both run their receivers with a subscriber on `cache.evict`, and A broadcasts on `cache.evict`
- **THEN** B's subscriber is called once

#### Scenario: Separate hubs
- **WHEN** apps A and B use different hubs
- **THEN** neither receives the other's broadcasts
