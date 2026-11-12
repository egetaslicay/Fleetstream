# FleetStream: event-driven robotaxi dispatch in Go and Kafka

FleetStream is a real-time fleet-operations backend for an autonomous ride-hailing service. It matches riders to vehicles, watches the health of every car, and re-plans on its own when a vehicle fails partway through a ride. All of this runs over Kafka.

![ops console](docs/console.png)

## Architecture

```
 ┌──────────────┐  fleet.telemetry (key=vehicle)  ┌──────────────┐  ride.assignments (key=vehicle)
 │  vehicles /  │ ───────────────────────────────▶│  dispatcher  │ ───────────────────────┐
 │  simulator   │  ride.requests   (key=ride)     │  (matching + │  ride.events / fleet.alerts
 │              │ ───────────────────────────────▶│  health mon.)│ ──────────┐            │
 │              │  ride.events     (key=ride)     └──────────────┘           │            │
 │              │ ───────────────────────────────▶        ▲                  ▼            │
 │              │◀──────────────────────────────────────────────────────────────────────┘
 └──────────────┘                                          │         ┌──────────────┐
                                                            └─────────│ ops gateway  │──▶ REST + SSE ──▶ console
                                                POST /api/rides ─────▶│ (read model) │
                                                                      └──────────────┘
```

| Topic | Key | Producer → Consumer |
|---|---|---|
| `fleet.telemetry` | vehicle_id | vehicles → dispatcher, gateway |
| `ride.requests` | ride_id | rider app / API → dispatcher, gateway |
| `ride.assignments` | vehicle_id | dispatcher → vehicles, gateway |
| `ride.events` | ride_id | vehicles and dispatcher → dispatcher, gateway |
| `fleet.alerts` | vehicle_id | dispatcher → gateway |

Each topic is keyed by entity, so every vehicle's or ride's events land on the same partition and stay in order. Each service has its own consumer group. A service commits an offset only after its handler has run, which gives at-least-once delivery, so every handler is **idempotent** (duplicate requests are dropped by `ride_id`).

## What the dispatcher does
- **Matching:** each rider gets the feasible vehicle with the lowest pickup ETA. A vehicle is feasible if it is idle, has a recent heartbeat, is not reserved for another ride, and has enough battery to finish the whole trip and still stay above a 10% reserve. It does this in about 130 µs per ride across 1,000 vehicles (`make bench`).
- **No double-booking:** a vehicle is reserved locally as soon as it is assigned, before its telemetry catches up.
- **Geofence (ODD):** requests outside the service area are rejected at once.
- **Fault recovery:** if a vehicle faults before pickup, the ride goes back to the front of the queue and the next-best car takes it (up to `MaxAttempts`). If the rider is already on board, the dispatcher sends a critical `rider_stranded` alert to remote operations instead.
- **Health monitoring:** it raises alerts for lost or restored heartbeats and for low battery, with hysteresis so the low-battery alert doesn't flap on and off. A ride that no vehicle picks up within the SLA is marked `unserved`.

`dispatch.Engine` contains no I/O and takes its clock as a parameter, so it is fully unit-tested (`internal/dispatch/engine_test.go`). `dispatch.Service` is the thin layer that connects it to the bus.

## Run it

```bash
make run          # all services in one process on an in-memory bus → http://localhost:8080
make up           # Kafka (KRaft) + dispatcher + simulator + gateway → :8080, Kafka UI → :8081
make test         # race-enabled tests
```

In the console you can click the map once to set a pickup and again to set the drop-off. **Demand surge ×10** sends a burst of ride requests.

## Layout
```
cmd/fleetstream      single binary; -role=simulator|dispatcher|gateway|all, -bus=memory|kafka
internal/bus         Bus interface + Kafka (segmentio/kafka-go) and in-memory implementations
internal/dispatch    matching engine, failure handling, tests + benchmark
internal/sim         vehicle physics, battery and charging, Poisson demand around hotspots, fault injection
internal/gateway     materialized read model, REST + SSE, embedded ops console
internal/events      topic names and event schemas
```

## Next steps
- Use batch matching (Hungarian / min-cost flow) over a short window in place of greedy FIFO.
- Add a geospatial index (H3 or geohash) so the matcher scans nearby vehicles, not the whole fleet.
- Switch to Protobuf with a schema registry, and add a dead-letter topic for poison messages.
- Partition the dispatcher by region, with one active owner per geofence shard.
- Add an LLM ops copilot that summarizes an incident from `fleet.alerts` and drafts the operator's response.
- Add Prometheus metrics and OpenTelemetry tracing across Kafka hops.
