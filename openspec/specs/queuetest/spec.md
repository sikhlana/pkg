# queuetest Specification

## Purpose

Gives consumers' tests a spy that records sends and an in-memory hub that links several apps as services on one broker, with dead letters a test can inspect.

## Requirements

### Requirement: The spy records sends

The spy SHALL record every send in order, with its queue name and value, and SHALL return a set error when one is set, still recording the send. It SHALL be usable wherever the queue module's sender is injected.

#### Scenario: Recording
- **WHEN** a component under test sends to `orders` and then to `invoices` through the spy
- **THEN** the spy lists both sends in that order

#### Scenario: A set error
- **WHEN** the spy's error is set and a send is made
- **THEN** the send returns that error and is still recorded

### Requirement: A hub links several apps

Apps registering the same hub's backend SHALL send to and receive from each other through the real queue core and its policy, and separate hubs SHALL NOT share messages.

#### Scenario: Two apps on one hub
- **WHEN** app A, which declares `orders` for sending, sends to `orders`, and app B on the same hub has a running worker with a handler on `orders`
- **THEN** B's handler is called with the message

#### Scenario: Separate hubs
- **WHEN** two tests each use their own hub
- **THEN** neither sees the other's messages

### Requirement: The hub exposes dead letters

The hub SHALL keep each dead-lettered message, readable per queue, so a test can assert on what a handler gave up on.

#### Scenario: A handler gives up
- **WHEN** a handler on the hub dead-letters a message on `orders`
- **THEN** the hub's dead letters for `orders` hold that message
