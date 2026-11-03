// Package dispatch matches ride requests to vehicles and reacts to fleet
// failures. Engine is pure (no I/O, injectable clock) so it is fully unit
// testable; Service wires it to the event bus.
package dispatch

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/egetaslicay/fleetstream/internal/events"
	"github.com/egetaslicay/fleetstream/internal/geo"
)

type Config struct {
	AvgSpeedMps       float64       // urban average used for ETA
	BatteryPctPerKm   float64       // energy model
	ReserveBatteryPct float64       // never plan a vehicle below this
	LowBatteryPct     float64       // alert threshold
	MaxPickupETA      time.Duration // don't assign vehicles farther than this
	StaleAfter        time.Duration // heartbeat timeout
	RideSLA           time.Duration // give up on unassigned rides after this
	MaxAttempts       int           // re-dispatch attempts after vehicle faults
}

func DefaultConfig() Config {
	return Config{
		AvgSpeedMps:       11, // ~25 mph
		BatteryPctPerKm:   0.6,
		ReserveBatteryPct: 10,
		LowBatteryPct:     15,
		MaxPickupETA:      15 * time.Minute,
		StaleAfter:        5 * time.Second,
		RideSLA:           60 * time.Second,
		MaxAttempts:       3,
	}
}

type vehicle struct {
	events.Telemetry
	lastSeen   time.Time
	stale      bool
	lowBattery bool
}

type ride struct {
	req       events.RideRequest
	vehicleID string
	status    events.RideStatus
	attempts  int
	queuedAt  time.Time
}

// Output is everything the engine wants published after a step.
type Output struct {
	Assignments []events.RideAssignment
	RideEvents  []events.RideEvent
	Alerts      []events.Alert
}

func (o *Output) merge(other Output) {
	o.Assignments = append(o.Assignments, other.Assignments...)
	o.RideEvents = append(o.RideEvents, other.RideEvents...)
	o.Alerts = append(o.Alerts, other.Alerts...)
}

type Engine struct {
	cfg      Config
	vehicles map[string]*vehicle
	reserved map[string]string // vehicleID -> rideID
	rides    map[string]*ride
	pending  []string // FIFO of rideIDs awaiting a vehicle
}

func NewEngine(cfg Config) *Engine {
	return &Engine{
		cfg:      cfg,
		vehicles: map[string]*vehicle{},
		reserved: map[string]string{},
		rides:    map[string]*ride{},
	}
}

// OnTelemetry ingests a heartbeat and returns any alerts it triggers.
func (e *Engine) OnTelemetry(t events.Telemetry, now time.Time) Output {
	var out Output
	v, ok := e.vehicles[t.VehicleID]
	if !ok {
		v = &vehicle{}
		e.vehicles[t.VehicleID] = v
	}
	prev := v.State
	v.Telemetry, v.lastSeen = t, now
	if v.stale {
		v.stale = false
		out.Alerts = append(out.Alerts, alert(t.VehicleID, "", "heartbeat_restored", events.SevInfo, "telemetry resumed", now))
	}
	if t.State == events.StateOffline && prev != events.StateOffline {
		out.Alerts = append(out.Alerts, alert(t.VehicleID, t.RideID, "vehicle_offline", events.SevCritical, "vehicle reported a fault and pulled over", now))
	}
	switch {
	case t.BatteryPct < e.cfg.LowBatteryPct && !v.lowBattery:
		v.lowBattery = true
		out.Alerts = append(out.Alerts, alert(t.VehicleID, "", "low_battery", events.SevWarning, fmt.Sprintf("battery at %.0f%%", t.BatteryPct), now))
	case t.BatteryPct >= e.cfg.LowBatteryPct+5:
		v.lowBattery = false // hysteresis so we don't flap
	}
	return out
}

// OnRideRequest enqueues a ride. Idempotent on RideID (at-least-once delivery).
func (e *Engine) OnRideRequest(r events.RideRequest, now time.Time) Output {
	var out Output
	if _, dup := e.rides[r.RideID]; dup {
		return out
	}
	e.rides[r.RideID] = &ride{req: r, status: events.RideRequested, queuedAt: now}
	if !geo.Austin.Contains(r.Pickup) || !geo.Austin.Contains(r.Dropoff) {
		e.rides[r.RideID].status = events.RideUnserved
		out.RideEvents = append(out.RideEvents, events.RideEvent{RideID: r.RideID, Status: events.RideUnserved, Reason: "outside service area", Timestamp: now})
		return out
	}
	e.pending = append(e.pending, r.RideID)
	return out
}

// OnRideEvent reacts to lifecycle transitions reported by vehicles.
func (e *Engine) OnRideEvent(ev events.RideEvent, now time.Time) Output {
	var out Output
	r, ok := e.rides[ev.RideID]
	if !ok {
		return out
	}
	switch ev.Status {
	case events.RidePickedUp:
		r.status = events.RidePickedUp
	case events.RideCompleted:
		r.status = events.RideCompleted
		e.release(ev.VehicleID, ev.RideID)
		delete(e.rides, ev.RideID) // terminal; keep memory bounded
	case events.RideVehicleFault:
		e.release(ev.VehicleID, ev.RideID)
		if r.status == events.RidePickedUp {
			// Rider is on board: hand off to remote ops, not to the matcher.
			out.Alerts = append(out.Alerts, alert(ev.VehicleID, ev.RideID, "rider_stranded", events.SevCritical, "fault with rider on board, rescue vehicle needed", now))
		}
		r.attempts++
		if r.attempts >= e.cfg.MaxAttempts {
			r.status = events.RideUnserved
			out.RideEvents = append(out.RideEvents, events.RideEvent{RideID: r.req.RideID, Status: events.RideUnserved, Reason: "max re-dispatch attempts", Timestamp: now})
			return out
		}
		// Re-plan at the head of the queue: this rider has already waited.
		if r.status == events.RidePickedUp {
			r.req.Pickup = lastKnown(e.vehicles[ev.VehicleID], r.req.Pickup)
		}
		r.status, r.vehicleID, r.queuedAt = events.RideRequested, "", now
		e.pending = append([]string{r.req.RideID}, e.pending...)
		out.Alerts = append(out.Alerts, alert(ev.VehicleID, ev.RideID, "redispatch", events.SevWarning, fmt.Sprintf("re-dispatching ride (attempt %d)", r.attempts+1), now))
	}
	return out
}

func lastKnown(v *vehicle, fallback geo.Point) geo.Point {
	if v == nil {
		return fallback
	}
	return v.Position
}

func (e *Engine) release(vehicleID, rideID string) {
	if e.reserved[vehicleID] == rideID {
		delete(e.reserved, vehicleID)
	}
}

// Tick runs periodic work: heartbeat monitoring, SLA expiry and matching.
func (e *Engine) Tick(now time.Time) Output {
	var out Output
	out.merge(e.checkHeartbeats(now))
	out.merge(e.match(now))
	return out
}

func (e *Engine) checkHeartbeats(now time.Time) Output {
	var out Output
	for id, v := range e.vehicles {
		if !v.stale && now.Sub(v.lastSeen) > e.cfg.StaleAfter {
			v.stale = true
			out.Alerts = append(out.Alerts, alert(id, e.reserved[id], "heartbeat_lost", events.SevCritical,
				fmt.Sprintf("no telemetry for %s", now.Sub(v.lastSeen).Round(time.Second)), now))
		}
	}
	return out
}

// candidate scoring is exposed for tests.
type candidate struct {
	vehicleID string
	eta       time.Duration
}

func (e *Engine) available(v *vehicle, now time.Time) bool {
	return v.State == events.StateIdle && !v.stale && e.reserved[v.VehicleID] == "" &&
		now.Sub(v.lastSeen) <= e.cfg.StaleAfter
}

func (e *Engine) eta(km float64) time.Duration {
	return time.Duration(km * 1000 / e.cfg.AvgSpeedMps * float64(time.Second))
}

// match greedily assigns FIFO pending rides to the feasible vehicle with the
// lowest pickup ETA. Feasible = idle, fresh heartbeat, unreserved, and enough
// battery to finish the trip with reserve to spare.
func (e *Engine) match(now time.Time) Output {
	var out Output
	remaining := e.pending[:0]
	for _, id := range e.pending {
		r, ok := e.rides[id]
		if !ok || r.status != events.RideRequested {
			continue
		}
		tripKm := geo.RoadKm(r.req.Pickup, r.req.Dropoff)
		var best *candidate
		for _, v := range e.vehicles {
			if !e.available(v, now) {
				continue
			}
			toPickup := geo.RoadKm(v.Position, r.req.Pickup)
			if v.BatteryPct-(toPickup+tripKm)*e.cfg.BatteryPctPerKm < e.cfg.ReserveBatteryPct {
				continue
			}
			eta := e.eta(toPickup)
			if eta > e.cfg.MaxPickupETA {
				continue
			}
			if best == nil || eta < best.eta || (eta == best.eta && v.VehicleID < best.vehicleID) {
				best = &candidate{v.VehicleID, eta}
			}
		}
		if best == nil {
			if now.Sub(r.queuedAt) > e.cfg.RideSLA {
				r.status = events.RideUnserved
				out.RideEvents = append(out.RideEvents, events.RideEvent{RideID: id, Status: events.RideUnserved, Reason: "no feasible vehicle within SLA", Timestamp: now})
				out.Alerts = append(out.Alerts, alert("", id, "ride_unserved", events.SevWarning, "no feasible vehicle within SLA", now))
				continue
			}
			remaining = append(remaining, id)
			continue
		}
		e.reserved[best.vehicleID] = id
		r.vehicleID, r.status = best.vehicleID, events.RideAssigned
		out.Assignments = append(out.Assignments, events.RideAssignment{
			RideID: id, VehicleID: best.vehicleID, Pickup: r.req.Pickup, Dropoff: r.req.Dropoff,
			PickupETA: math.Round(best.eta.Seconds()), TripKm: math.Round(tripKm*100) / 100,
			Attempt: r.attempts + 1, AssignedAt: now,
		})
		out.RideEvents = append(out.RideEvents, events.RideEvent{RideID: id, VehicleID: best.vehicleID, Status: events.RideAssigned, Timestamp: now})
	}
	e.pending = remaining
	return out
}

// Snapshot returns counts for observability.
func (e *Engine) Snapshot() (vehicles, pending, active int) {
	return len(e.vehicles), len(e.pending), len(e.reserved)
}

// PendingIDs is used by tests.
func (e *Engine) PendingIDs() []string {
	out := append([]string(nil), e.pending...)
	sort.Strings(out)
	return out
}

func alert(vehicleID, rideID, kind string, sev events.Severity, msg string, now time.Time) events.Alert {
	return events.Alert{VehicleID: vehicleID, RideID: rideID, Kind: kind, Severity: sev, Message: msg, Timestamp: now}
}
