# fleetstream

A dispatch backend for a robotaxi fleet, written in Go with Kafka. It assigns ride requests to cars, keeps track of which cars are healthy, and reassigns a ride if the car handling it breaks down.

I built it to get hands-on with event-driven services in Go. There's a simulator that drives a fake fleet around Austin so you can watch the whole thing run.

![console](docs/console.png)

## How it works

Three services talk to each other only through Kafka topics:

- **simulator**: pretends to be 40 cars and their riders. It sends car positions/battery every tick, creates ride requests, and drives cars to wherever the dispatcher tells them.
- **dispatcher**: reads requests and telemetry, picks a car for each ride, and publishes the assignment. It also raises alerts when something looks wrong.
- **gateway**: reads every topic, keeps a current view of the fleet in memory, and serves it to a web dashboard over Server-Sent Events.

Topics:

| topic | key | written by | read by |
|---|---|---|---|
| `fleet.telemetry` | vehicle id | simulator | dispatcher, gateway |
| `ride.requests` | ride id | simulator, gateway API | dispatcher, gateway |
| `ride.assignments` | vehicle id | dispatcher | simulator, gateway |
| `ride.events` | ride id | simulator, dispatcher | dispatcher, gateway |
| `fleet.alerts` | vehicle id | dispatcher | gateway |

Messages are keyed by vehicle or ride so events for the same thing land on the same partition and stay in order. Offsets are committed after a message is handled, so a message can occasionally show up twice. The handlers are written to be fine with that (e.g. a repeated ride request with the same id is ignored).

## Dispatch rules

For each waiting ride, the dispatcher picks the car with the shortest estimated pickup time out of the cars that:

- are idle and not already reserved for another ride
- have sent a heartbeat in the last 5 seconds
- have enough battery to get to the rider and finish the trip with at least 10% left

Some other cases it handles:

- Requests outside the service area get rejected right away.
- If a car breaks down on the way to a pickup, the ride goes back to the front of the queue and gets a new car (up to 3 tries).
- If it breaks down with the rider already in the car, it sends a critical alert instead, since someone has to go get them.
- A ride nobody can take within 60 seconds is marked unserved.
- Cars that stop reporting or run low on battery trigger alerts.

The matching logic (`internal/dispatch/engine.go`) doesn't do any I/O and takes the current time as an argument, which made it easy to test. Matching one ride against 1,000 cars takes roughly 130µs.

## Running it

No Kafka needed for a quick look. This runs everything in one process with an in-memory queue:

```bash
make run
```

Then open http://localhost:8080. Click the map once for a pickup and again for a drop-off to request a ride, or hit "Demand surge" to send a bunch at once.

With real Kafka (needs Docker):

```bash
make up
```

This starts Kafka, each service in its own container, the dashboard on :8080 and Kafka UI on :8081.

Tests:

```bash
make test
```

## Code layout

```
cmd/fleetstream     main binary, pick a service with -role
internal/bus        small interface over Kafka, plus an in-memory version
internal/dispatch   matching and failure handling, with tests
internal/sim        fleet + rider simulator
internal/gateway    API, SSE stream, dashboard
internal/events     topic names and message types
```

## Things I'd like to add

- Match rides in small batches instead of one at a time, to get better overall pickup times
- A spatial index so the dispatcher doesn't check every car for every ride
- Protobuf messages and a dead-letter topic
- Splitting the dispatcher by region so it can scale out
- Metrics and tracing
