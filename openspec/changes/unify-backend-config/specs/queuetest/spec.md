# queuetest Specification Delta

## MODIFIED Requirements

### Requirement: The spy records sends

The spy SHALL record every send in order, with its queue name and value, and SHALL return a set error when one is set, still recording the send. It SHALL be usable wherever the queue module hands out a broker's sender, with or without fx.

#### Scenario: Recording
- **WHEN** a component under test sends to `orders` and then to `invoices` through the spy
- **THEN** the spy lists both sends in that order

#### Scenario: A set error
- **WHEN** the spy's error is set and a send is made
- **THEN** the send returns that error and is still recorded

#### Scenario: A spy per broker
- **WHEN** a component that asks for the senders of `main` and `partner` is given a spy for each, and sends to both
- **THEN** each spy lists only its own broker's sends

#### Scenario: Swapping the spy into an app
- **WHEN** an app's brokers are replaced by ones handing out the spy, and a command that runs no worker starts
- **THEN** sends reach the spy, and the app's own backend opens nothing

#### Scenario: The spy beside a running worker
- **WHEN** an app's brokers are replaced by ones handing out the spy, and the command runs `main`'s worker
- **THEN** the worker handles and settles `main`'s messages through the real backend, and what the app sends reaches the spy
