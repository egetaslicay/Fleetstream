package dispatch

import (
	"testing"
	"time"

	"github.com/egetaslicay/fleetstream/internal/events"
	"github.com/egetaslicay/fleetstream/internal/geo"
)

var (
	t0       = time.Date(2027, 6, 1, 12, 0, 0, 0, time.UTC)
	downtown = geo.Point{Lat: 30.2672, Lng: -97.7431}
	ut       = geo.Point{Lat: 30.2849, Lng: -97.7341}
	zilker   = geo.Point{Lat: 30.2669, Lng: -97.7729}
)

func tel(id string, p geo.Point, batt float64, st events.VehicleState) events.Telemetry {
	return events.Telemetry{VehicleID: id, Position: p, BatteryPct: batt, State: st}
}

func req(id string, from, to geo.Point) events.RideRequest {
	return events.RideRequest{RideID: id, Pickup: from, Dropoff: to}
}

func TestAssignsNearestIdleVehicle(t *testing.T) {
	e := NewEngine(DefaultConfig())
	e.OnTelemetry(tel("far", zilker, 90, events.StateIdle), t0)
	e.OnTelemetry(tel("near", ut, 90, events.StateIdle), t0)
	e.OnRideRequest(req("r1", ut, downtown), t0)

	out := e.Tick(t0)
	if len(out.Assignments) != 1 || out.Assignments[0].VehicleID != "near" {
		t.Fatalf("want near vehicle, got %+v", out.Assignments)
	}
}

func TestSkipsBusyChargingAndLowBattery(t *testing.T) {
	e := NewEngine(DefaultConfig())
	e.OnTelemetry(tel("busy", ut, 90, events.StateOnTrip), t0)
	e.OnTelemetry(tel("charging", ut, 90, events.StateCharging), t0)
	e.OnTelemetry(tel("empty", ut, 11, events.StateIdle), t0) // can't finish trip above reserve
	e.OnTelemetry(tel("ok", zilker, 80, events.StateIdle), t0)
	e.OnRideRequest(req("r1", ut, downtown), t0)

	out := e.Tick(t0)
	if len(out.Assignments) != 1 || out.Assignments[0].VehicleID != "ok" {
		t.Fatalf("want ok, got %+v", out.Assignments)
	}
}

func TestNoDoubleBooking(t *testing.T) {
	e := NewEngine(DefaultConfig())
	e.OnTelemetry(tel("v1", ut, 90, events.StateIdle), t0)
	e.OnRideRequest(req("r1", ut, downtown), t0)
	e.OnRideRequest(req("r2", ut, downtown), t0)

	out := e.Tick(t0)
	if len(out.Assignments) != 1 {
		t.Fatalf("one vehicle must serve one ride, got %d", len(out.Assignments))
	}
	if got := e.PendingIDs(); len(got) != 1 || got[0] != "r2" {
		t.Fatalf("r2 should stay pending, got %v", got)
	}
	// Completing r1 frees v1 for r2.
	e.OnRideEvent(events.RideEvent{RideID: "r1", VehicleID: "v1", Status: events.RideCompleted}, t0)
	out = e.Tick(t0.Add(time.Second))
	if len(out.Assignments) != 1 || out.Assignments[0].RideID != "r2" {
		t.Fatalf("want r2 assigned after release, got %+v", out.Assignments)
	}
}

func TestDuplicateRequestIsIdempotent(t *testing.T) {
	e := NewEngine(DefaultConfig())
	e.OnTelemetry(tel("v1", ut, 90, events.StateIdle), t0)
	e.OnTelemetry(tel("v2", ut, 90, events.StateIdle), t0)
	e.OnRideRequest(req("r1", ut, downtown), t0)
	e.OnRideRequest(req("r1", ut, downtown), t0) // redelivered by Kafka
	if out := e.Tick(t0); len(out.Assignments) != 1 {
		t.Fatalf("duplicate request must not produce two assignments, got %d", len(out.Assignments))
	}
}

func TestStaleVehicleIsNotDispatchedAndAlerts(t *testing.T) {
	cfg := DefaultConfig()
	e := NewEngine(cfg)
	e.OnTelemetry(tel("ghost", ut, 90, events.StateIdle), t0)
	later := t0.Add(cfg.StaleAfter + time.Second)
	e.OnRideRequest(req("r1", ut, downtown), later)

	out := e.Tick(later)
	if len(out.Assignments) != 0 {
		t.Fatalf("stale vehicle must not be dispatched")
	}
	if len(out.Alerts) != 1 || out.Alerts[0].Kind != "heartbeat_lost" {
		t.Fatalf("want heartbeat_lost alert, got %+v", out.Alerts)
	}
	// Recovery emits a single info alert.
	rec := e.OnTelemetry(tel("ghost", ut, 90, events.StateIdle), later)
	if len(rec.Alerts) != 1 || rec.Alerts[0].Kind != "heartbeat_restored" {
		t.Fatalf("want heartbeat_restored, got %+v", rec.Alerts)
	}
}

func TestFaultBeforePickupRedispatches(t *testing.T) {
	e := NewEngine(DefaultConfig())
	e.OnTelemetry(tel("v1", ut, 90, events.StateIdle), t0)
	e.OnTelemetry(tel("v2", zilker, 90, events.StateIdle), t0)
	e.OnRideRequest(req("r1", ut, downtown), t0)
	first := e.Tick(t0).Assignments[0]
	if first.VehicleID != "v1" {
		t.Fatalf("want v1 first, got %s", first.VehicleID)
	}
	e.OnTelemetry(tel("v1", ut, 90, events.StateOffline), t0)
	out := e.OnRideEvent(events.RideEvent{RideID: "r1", VehicleID: "v1", Status: events.RideVehicleFault}, t0)
	if len(out.Alerts) != 1 || out.Alerts[0].Kind != "redispatch" {
		t.Fatalf("want redispatch alert, got %+v", out.Alerts)
	}
	second := e.Tick(t0).Assignments
	if len(second) != 1 || second[0].VehicleID != "v2" || second[0].Attempt != 2 {
		t.Fatalf("want v2 on attempt 2, got %+v", second)
	}
}

func TestFaultWithRiderOnBoardEscalates(t *testing.T) {
	e := NewEngine(DefaultConfig())
	e.OnTelemetry(tel("v1", ut, 90, events.StateIdle), t0)
	e.OnRideRequest(req("r1", ut, downtown), t0)
	e.Tick(t0)
	e.OnRideEvent(events.RideEvent{RideID: "r1", VehicleID: "v1", Status: events.RidePickedUp}, t0)
	out := e.OnRideEvent(events.RideEvent{RideID: "r1", VehicleID: "v1", Status: events.RideVehicleFault}, t0)
	kinds := map[string]bool{}
	for _, a := range out.Alerts {
		kinds[a.Kind] = true
	}
	if !kinds["rider_stranded"] {
		t.Fatalf("want rider_stranded escalation, got %+v", out.Alerts)
	}
}

func TestUnservedAfterSLA(t *testing.T) {
	cfg := DefaultConfig()
	e := NewEngine(cfg)
	e.OnRideRequest(req("r1", ut, downtown), t0)
	if out := e.Tick(t0); len(out.RideEvents) != 0 {
		t.Fatalf("should wait within SLA")
	}
	out := e.Tick(t0.Add(cfg.RideSLA + time.Second))
	if len(out.RideEvents) != 1 || out.RideEvents[0].Status != events.RideUnserved {
		t.Fatalf("want unserved, got %+v", out.RideEvents)
	}
}

func TestOutsideGeofenceRejected(t *testing.T) {
	e := NewEngine(DefaultConfig())
	houston := geo.Point{Lat: 29.76, Lng: -95.37}
	out := e.OnRideRequest(req("r1", houston, downtown), t0)
	if len(out.RideEvents) != 1 || out.RideEvents[0].Reason != "outside service area" {
		t.Fatalf("want geofence rejection, got %+v", out.RideEvents)
	}
}

func BenchmarkMatch1kVehicles(b *testing.B) {
	e := NewEngine(DefaultConfig())
	for i := 0; i < 1000; i++ {
		e.OnTelemetry(tel(string(rune('a'+i%26))+string(rune(i)), downtown, 90, events.StateIdle), t0)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e.rides = map[string]*ride{}
		e.reserved = map[string]string{}
		e.OnRideRequest(req("r", ut, zilker), t0)
		e.Tick(t0)
	}
}
