// Package copilot turns raw fleet alerts into incident write-ups for remote
// operators. It keeps a small view of the fleet, builds a context for each
// alert, and hands it to a Summarizer (Claude, or a rule-based fallback).
package copilot

import (
	"sort"
	"time"

	"github.com/egetaslicay/fleetstream/internal/events"
	"github.com/egetaslicay/fleetstream/internal/geo"
)

// Alert kinds worth an incident write-up. Info-level noise is skipped.
var triggers = map[string]bool{
	"vehicle_offline": true,
	"rider_stranded":  true,
	"heartbeat_lost":  true,
	"ride_unserved":   true,
}

type NearbyVehicle struct {
	VehicleID  string  `json:"vehicle_id"`
	DistanceKm float64 `json:"distance_km"`
	ETASeconds float64 `json:"eta_s"`
	BatteryPct float64 `json:"battery_pct"`
}

type RideInfo struct {
	RideID  string            `json:"ride_id"`
	Status  events.RideStatus `json:"status"`
	Pickup  geo.Point         `json:"pickup"`
	Dropoff geo.Point         `json:"dropoff"`
}

// IncidentContext is everything the summarizer is allowed to know about an
// alert. Suggestions must come from NearbyIdle, nothing else.
type IncidentContext struct {
	Alert        events.Alert      `json:"alert"`
	Vehicle      *events.Telemetry `json:"vehicle,omitempty"`
	Ride         *RideInfo         `json:"ride,omitempty"`
	NearbyIdle   []NearbyVehicle   `json:"nearby_idle_vehicles"`
	FleetByState map[string]int    `json:"fleet_by_state"`
	RecentAlerts []events.Alert    `json:"recent_alerts_same_vehicle"`
}

const avgSpeedMps = 11.0

// State is the copilot's read model of the fleet.
type State struct {
	vehicles map[string]events.Telemetry
	rides    map[string]*RideInfo
	alerts   []events.Alert
}

func NewState() *State {
	return &State{vehicles: map[string]events.Telemetry{}, rides: map[string]*RideInfo{}}
}

func (s *State) OnTelemetry(t events.Telemetry) { s.vehicles[t.VehicleID] = t }

func (s *State) OnAssignment(a events.RideAssignment) {
	s.rides[a.RideID] = &RideInfo{RideID: a.RideID, Status: events.RideAssigned, Pickup: a.Pickup, Dropoff: a.Dropoff}
}

func (s *State) OnRideEvent(e events.RideEvent) {
	r, ok := s.rides[e.RideID]
	if !ok {
		return
	}
	if e.Status == events.RideCompleted {
		delete(s.rides, e.RideID)
		return
	}
	r.Status = e.Status
}

func (s *State) OnAlert(a events.Alert) {
	s.alerts = append(s.alerts, a)
	if len(s.alerts) > 200 {
		s.alerts = s.alerts[len(s.alerts)-200:]
	}
}

// Build assembles the context for one alert.
func (s *State) Build(a events.Alert) IncidentContext {
	ic := IncidentContext{Alert: a, FleetByState: map[string]int{}}
	for _, v := range s.vehicles {
		ic.FleetByState[string(v.State)]++
	}
	var anchor *geo.Point
	if v, ok := s.vehicles[a.VehicleID]; ok {
		v := v
		ic.Vehicle = &v
		anchor = &v.Position
	}
	if r, ok := s.rides[a.RideID]; ok {
		r := *r
		ic.Ride = &r
		if anchor == nil {
			anchor = &r.Pickup
		}
	}
	if anchor != nil {
		for _, v := range s.vehicles {
			if v.State != events.StateIdle || v.VehicleID == a.VehicleID {
				continue
			}
			km := geo.RoadKm(v.Position, *anchor)
			ic.NearbyIdle = append(ic.NearbyIdle, NearbyVehicle{
				VehicleID: v.VehicleID, DistanceKm: round(km), ETASeconds: float64(int(km * 1000 / avgSpeedMps)), BatteryPct: round(v.BatteryPct),
			})
		}
		sort.Slice(ic.NearbyIdle, func(i, j int) bool { return ic.NearbyIdle[i].DistanceKm < ic.NearbyIdle[j].DistanceKm })
		if len(ic.NearbyIdle) > 3 {
			ic.NearbyIdle = ic.NearbyIdle[:3]
		}
	}
	if a.VehicleID != "" {
		for i := len(s.alerts) - 1; i >= 0 && len(ic.RecentAlerts) < 5; i-- {
			if s.alerts[i].VehicleID == a.VehicleID && s.alerts[i] != a {
				ic.RecentAlerts = append(ic.RecentAlerts, s.alerts[i])
			}
		}
	}
	return ic
}

func round(f float64) float64 { return float64(int(f*10+0.5)) / 10 }

// deduper suppresses repeat write-ups for the same vehicle and alert kind.
type deduper struct {
	window time.Duration
	seen   map[string]time.Time
}

func (d *deduper) allow(a events.Alert, now time.Time) bool {
	key := a.Kind + "|" + a.VehicleID + "|" + a.RideID
	if t, ok := d.seen[key]; ok && now.Sub(t) < d.window {
		return false
	}
	d.seen[key] = now
	return true
}
