package copilot

import (
	"context"
	"errors"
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

func seeded() *State {
	s := NewState()
	s.OnTelemetry(events.Telemetry{VehicleID: "broken", Position: downtown, State: events.StateOffline, BatteryPct: 60})
	s.OnTelemetry(events.Telemetry{VehicleID: "near", Position: ut, State: events.StateIdle, BatteryPct: 80})
	s.OnTelemetry(events.Telemetry{VehicleID: "far", Position: zilker, State: events.StateIdle, BatteryPct: 90})
	s.OnTelemetry(events.Telemetry{VehicleID: "busy", Position: downtown, State: events.StateOnTrip, BatteryPct: 70})
	s.OnAssignment(events.RideAssignment{RideID: "r1", VehicleID: "broken", Pickup: downtown, Dropoff: zilker})
	return s
}

func TestBuildRanksOnlyIdleVehiclesByDistance(t *testing.T) {
	ic := seeded().Build(events.Alert{Kind: "rider_stranded", VehicleID: "broken", RideID: "r1", Timestamp: t0})
	if ic.Vehicle == nil || ic.Ride == nil {
		t.Fatal("expected vehicle and ride in context")
	}
	if len(ic.NearbyIdle) != 2 || ic.NearbyIdle[0].VehicleID != "near" {
		t.Fatalf("want [near far], got %+v", ic.NearbyIdle)
	}
	if ic.FleetByState["idle"] != 2 || ic.FleetByState["offline"] != 1 {
		t.Fatalf("bad fleet counts %+v", ic.FleetByState)
	}
}

func TestRulesSuggestsNearestIdle(t *testing.T) {
	ic := seeded().Build(events.Alert{Kind: "rider_stranded", VehicleID: "broken", RideID: "r1", Severity: events.SevCritical, Timestamp: t0})
	d, _ := Rules{}.Summarize(context.Background(), ic)
	if d.SuggestedVehicle != "near" || d.Severity != "critical" || len(d.Actions) == 0 {
		t.Fatalf("unexpected draft %+v", d)
	}
}

func TestFinalizeRejectsInventedVehicle(t *testing.T) {
	ic := seeded().Build(events.Alert{Kind: "vehicle_offline", VehicleID: "broken", Severity: events.SevCritical, Timestamp: t0})
	inc := finalize(ic, Draft{Headline: "x", Severity: "apocalyptic", SuggestedVehicle: "RX-999", Actions: []string{"a", "b", "c", "d", "e"}}, "claude", 0)
	if inc.SuggestedVehicle != "" {
		t.Fatalf("invented vehicle must be dropped, got %q", inc.SuggestedVehicle)
	}
	if inc.Severity != events.SevCritical {
		t.Fatalf("invalid severity should fall back to the alert's, got %q", inc.Severity)
	}
	if len(inc.Actions) != 4 {
		t.Fatalf("actions should be capped at 4, got %d", len(inc.Actions))
	}
}

func TestDeduperWindow(t *testing.T) {
	d := &deduper{window: time.Minute, seen: map[string]time.Time{}}
	a := events.Alert{Kind: "vehicle_offline", VehicleID: "v1"}
	if !d.allow(a, t0) || d.allow(a, t0.Add(30*time.Second)) || !d.allow(a, t0.Add(2*time.Minute)) {
		t.Fatal("dedupe window not respected")
	}
}

type failing struct{}

func (failing) Name() string { return "claude" }
func (failing) Summarize(context.Context, IncidentContext) (Draft, error) {
	return Draft{}, errors.New("boom")
}

func TestFallsBackToRulesOnError(t *testing.T) {
	s := &Service{Summarizer: failing{}, Now: func() time.Time { return t0 }}
	ic := seeded().Build(events.Alert{Kind: "vehicle_offline", VehicleID: "broken", Severity: events.SevCritical, Timestamp: t0})
	inc := s.summarize(context.Background(), ic)
	if inc.Source != "rules" || inc.Headline == "" {
		t.Fatalf("expected rules fallback, got %+v", inc)
	}
}

func TestRulesNoReplacementWithoutRider(t *testing.T) {
	s := NewState()
	s.OnTelemetry(events.Telemetry{VehicleID: "broken", Position: downtown, State: events.StateOffline})
	s.OnTelemetry(events.Telemetry{VehicleID: "near", Position: ut, State: events.StateIdle, BatteryPct: 80})
	d, _ := Rules{}.Summarize(context.Background(), s.Build(events.Alert{Kind: "vehicle_offline", VehicleID: "broken", Timestamp: t0}))
	if d.SuggestedVehicle != "" {
		t.Fatalf("no rider affected, should not suggest a vehicle, got %q", d.SuggestedVehicle)
	}
}
