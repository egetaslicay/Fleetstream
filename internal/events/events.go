// Package events defines the Kafka topics and the wire schema for every event
// that flows through the fleet. All payloads are JSON; keys are chosen so that
// per-entity ordering is preserved within a partition.
package events

import (
	"time"

	"github.com/egetaslicay/fleetstream/internal/geo"
)

// Topics. Keyed by vehicle ID or ride ID so each entity's events stay ordered.
const (
	TopicTelemetry   = "fleet.telemetry"  // key: vehicle_id
	TopicRideRequest = "ride.requests"    // key: ride_id
	TopicAssignment  = "ride.assignments" // key: vehicle_id
	TopicRideEvent   = "ride.events"      // key: ride_id
	TopicAlert       = "fleet.alerts"     // key: vehicle_id
	TopicIncident    = "ops.incidents"    // key: vehicle_id
)

var AllTopics = []string{TopicTelemetry, TopicRideRequest, TopicAssignment, TopicRideEvent, TopicAlert, TopicIncident}

type VehicleState string

const (
	StateIdle          VehicleState = "idle"
	StateEnRoutePickup VehicleState = "en_route_pickup"
	StateOnTrip        VehicleState = "on_trip"
	StateCharging      VehicleState = "charging"
	StateOffline       VehicleState = "offline"
)

// Telemetry is the heartbeat every vehicle emits on each tick.
type Telemetry struct {
	VehicleID  string       `json:"vehicle_id"`
	Position   geo.Point    `json:"position"`
	BatteryPct float64      `json:"battery_pct"`
	State      VehicleState `json:"state"`
	RideID     string       `json:"ride_id,omitempty"`
	SpeedMps   float64      `json:"speed_mps"`
	Timestamp  time.Time    `json:"ts"`
}

// RideRequest is published by the rider app (or the simulator / API).
type RideRequest struct {
	RideID      string    `json:"ride_id"`
	RiderID     string    `json:"rider_id"`
	Pickup      geo.Point `json:"pickup"`
	Dropoff     geo.Point `json:"dropoff"`
	RequestedAt time.Time `json:"requested_at"`
}

// RideAssignment is the dispatcher's decision binding a ride to a vehicle.
type RideAssignment struct {
	RideID     string    `json:"ride_id"`
	VehicleID  string    `json:"vehicle_id"`
	Pickup     geo.Point `json:"pickup"`
	Dropoff    geo.Point `json:"dropoff"`
	PickupETA  float64   `json:"pickup_eta_s"`
	TripKm     float64   `json:"trip_km"`
	Attempt    int       `json:"attempt"`
	AssignedAt time.Time `json:"assigned_at"`
}

type RideStatus string

const (
	RideRequested    RideStatus = "requested"
	RideAssigned     RideStatus = "assigned"
	RidePickedUp     RideStatus = "picked_up"
	RideCompleted    RideStatus = "completed"
	RideVehicleFault RideStatus = "vehicle_fault" // vehicle failed mid-ride; dispatcher must re-plan
	RideUnserved     RideStatus = "unserved"      // nothing could serve it before the SLA expired
)

// RideEvent is a lifecycle transition for a ride.
type RideEvent struct {
	RideID    string     `json:"ride_id"`
	VehicleID string     `json:"vehicle_id,omitempty"`
	Status    RideStatus `json:"status"`
	Reason    string     `json:"reason,omitempty"`
	Timestamp time.Time  `json:"ts"`
}

type Severity string

const (
	SevInfo     Severity = "info"
	SevWarning  Severity = "warning"
	SevCritical Severity = "critical"
)

// Alert is an operational signal surfaced to remote operators.
type Alert struct {
	VehicleID string    `json:"vehicle_id,omitempty"`
	RideID    string    `json:"ride_id,omitempty"`
	Kind      string    `json:"kind"`
	Severity  Severity  `json:"severity"`
	Message   string    `json:"message"`
	Timestamp time.Time `json:"ts"`
}

// Incident is the ops copilot's write-up of an alert: what happened, why it
// matters, and what a remote operator should do next.
type Incident struct {
	ID               string    `json:"id"`
	AlertKind        string    `json:"alert_kind"`
	VehicleID        string    `json:"vehicle_id,omitempty"`
	RideID           string    `json:"ride_id,omitempty"`
	Severity         Severity  `json:"severity"`
	Headline         string    `json:"headline"`
	Summary          string    `json:"summary"`
	Actions          []string  `json:"actions"`
	SuggestedVehicle string    `json:"suggested_vehicle,omitempty"`
	Source           string    `json:"source"` // "claude" or "rules"
	LatencyMs        int64     `json:"latency_ms"`
	Timestamp        time.Time `json:"ts"`
}
