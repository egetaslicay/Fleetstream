// Package sim simulates a robotaxi fleet and rider demand. It is the stand-in
// for real vehicles: it emits telemetry and ride lifecycle events, and obeys
// assignments from the dispatcher — closing the loop over the event bus.
package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"math/rand"
	"sync"
	"time"

	"github.com/egetaslicay/fleetstream/internal/bus"
	"github.com/egetaslicay/fleetstream/internal/events"
	"github.com/egetaslicay/fleetstream/internal/geo"
)

type Config struct {
	Vehicles        int
	RidesPerMinute  float64
	TimeScale       float64 // simulated seconds per wall-clock second
	Tick            time.Duration
	SpeedMps        float64
	BatteryPctPerKm float64
	ChargePctPerSec float64
	FaultsPerHour   float64 // per vehicle, in simulated time
	Seed            int64
}

func DefaultConfig() Config {
	return Config{
		Vehicles: 40, RidesPerMinute: 45, TimeScale: 10, Tick: 500 * time.Millisecond,
		SpeedMps: 11, BatteryPctPerKm: 0.6, ChargePctPerSec: 0.5, FaultsPerHour: 0.6, Seed: 42,
	}
}

type vehicle struct {
	id           string
	pos          geo.Point
	battery      float64
	state        events.VehicleState
	assignment   *events.RideAssignment
	offlineUntil float64 // simulated seconds
}

type Simulator struct {
	cfg      Config
	bus      bus.Bus
	rng      *rand.Rand
	mu       sync.Mutex
	vehicles map[string]*vehicle
	order    []string
	simTime  float64
	rideSeq  int
}

func New(cfg Config, b bus.Bus) *Simulator {
	s := &Simulator{cfg: cfg, bus: b, rng: rand.New(rand.NewSource(cfg.Seed)), vehicles: map[string]*vehicle{}}
	for i := 0; i < cfg.Vehicles; i++ {
		id := fmt.Sprintf("RX-%03d", i+1)
		s.vehicles[id] = &vehicle{id: id, pos: geo.Austin.Random(s.rng), battery: 30 + s.rng.Float64()*70, state: events.StateIdle}
		s.order = append(s.order, id)
	}
	return s
}

func (s *Simulator) Run(ctx context.Context) error {
	go func() {
		if err := s.bus.Subscribe(ctx, "vehicle-sim", []string{events.TopicAssignment}, s.onAssignment); err != nil {
			slog.Error("sim subscribe", "err", err)
		}
	}()
	t := time.NewTicker(s.cfg.Tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			s.step(ctx)
		}
	}
}

func (s *Simulator) onAssignment(ctx context.Context, m bus.Message) error {
	var a events.RideAssignment
	if err := json.Unmarshal(m.Value, &a); err != nil {
		return err
	}
	s.mu.Lock()
	v, ok := s.vehicles[a.VehicleID]
	accept := ok && v.state == events.StateIdle
	if accept {
		v.assignment, v.state = &a, events.StateEnRoutePickup
	}
	s.mu.Unlock()
	if ok && !accept {
		// Vehicle changed state between telemetry and assignment: bounce it back.
		s.pub(ctx, events.TopicRideEvent, a.RideID, events.RideEvent{
			RideID: a.RideID, VehicleID: a.VehicleID, Status: events.RideVehicleFault,
			Reason: "vehicle unavailable on arrival of assignment", Timestamp: time.Now()})
	}
	return nil
}

func (s *Simulator) step(ctx context.Context) {
	dt := s.cfg.Tick.Seconds() * s.cfg.TimeScale
	now := time.Now()

	s.mu.Lock()
	s.simTime += dt
	var tel []events.Telemetry
	var rideEvents []events.RideEvent
	stepKm := s.cfg.SpeedMps * dt / 1000
	faultP := s.cfg.FaultsPerHour / 3600 * dt

	for _, id := range s.order {
		v := s.vehicles[id]
		speed := 0.0
		switch v.state {
		case events.StateOffline:
			if s.simTime >= v.offlineUntil {
				v.state = events.StateIdle
			}
		case events.StateCharging:
			v.battery += s.cfg.ChargePctPerSec * dt
			if v.battery >= 90 {
				v.battery, v.state = 90, events.StateIdle
			}
		case events.StateIdle:
			if v.battery < 20 {
				v.state = events.StateCharging
			}
		case events.StateEnRoutePickup, events.StateOnTrip:
			target := v.assignment.Pickup
			if v.state == events.StateOnTrip {
				target = v.assignment.Dropoff
			}
			var arrived bool
			prev := v.pos
			v.pos, arrived = geo.MoveToward(v.pos, target, stepKm)
			v.battery -= geo.DistanceKm(prev, v.pos) * s.cfg.BatteryPctPerKm
			speed = s.cfg.SpeedMps
			if arrived && v.state == events.StateEnRoutePickup {
				v.state = events.StateOnTrip
				rideEvents = append(rideEvents, events.RideEvent{RideID: v.assignment.RideID, VehicleID: id, Status: events.RidePickedUp, Timestamp: now})
			} else if arrived {
				rideEvents = append(rideEvents, events.RideEvent{RideID: v.assignment.RideID, VehicleID: id, Status: events.RideCompleted, Timestamp: now})
				v.state, v.assignment = events.StateIdle, nil
			}
		}
		// Random hardware/software fault: the vehicle performs a minimal-risk
		// maneuver (pulls over) and goes offline for a while.
		if v.state != events.StateOffline && s.rng.Float64() < faultP {
			if v.assignment != nil {
				rideEvents = append(rideEvents, events.RideEvent{RideID: v.assignment.RideID, VehicleID: id, Status: events.RideVehicleFault, Reason: "vehicle fault: minimal-risk maneuver", Timestamp: now})
			}
			v.state, v.assignment, speed = events.StateOffline, nil, 0
			v.offlineUntil = s.simTime + 60 + s.rng.Float64()*120
		}
		t := events.Telemetry{VehicleID: id, Position: v.pos, BatteryPct: v.battery, State: v.state, SpeedMps: speed, Timestamp: now}
		if v.assignment != nil {
			t.RideID = v.assignment.RideID
		}
		tel = append(tel, t)
	}

	// Demand: Poisson arrivals, concentrated around a few hot spots.
	var reqs []events.RideRequest
	lambda := s.cfg.RidesPerMinute / 60 * s.cfg.Tick.Seconds()
	for n := poisson(s.rng, lambda); n > 0; n-- {
		s.rideSeq++
		reqs = append(reqs, events.RideRequest{
			RideID: fmt.Sprintf("ride-%06d", s.rideSeq), RiderID: fmt.Sprintf("rider-%04d", s.rng.Intn(5000)),
			Pickup: s.demandPoint(), Dropoff: s.demandPoint(), RequestedAt: now,
		})
	}
	s.mu.Unlock()

	for _, t := range tel {
		s.pub(ctx, events.TopicTelemetry, t.VehicleID, t)
	}
	for _, ev := range rideEvents {
		s.pub(ctx, events.TopicRideEvent, ev.RideID, ev)
	}
	for _, r := range reqs {
		s.pub(ctx, events.TopicRideRequest, r.RideID, r)
	}
}

var hotspots = []geo.Point{
	{Lat: 30.2672, Lng: -97.7431}, // downtown
	{Lat: 30.2849, Lng: -97.7341}, // UT campus
	{Lat: 30.2500, Lng: -97.7490}, // South Congress
	{Lat: 30.2620, Lng: -97.7200}, // East Austin
	{Lat: 30.3160, Lng: -97.7180}, // Mueller-ish
}

func (s *Simulator) demandPoint() geo.Point {
	if s.rng.Float64() < 0.3 {
		return geo.Austin.Random(s.rng)
	}
	h := hotspots[s.rng.Intn(len(hotspots))]
	p := geo.Point{Lat: h.Lat + s.rng.NormFloat64()*0.012, Lng: h.Lng + s.rng.NormFloat64()*0.012}
	if !geo.Austin.Contains(p) {
		return h
	}
	return p
}

func poisson(r *rand.Rand, lambda float64) int {
	// Knuth; fine for small lambda.
	l, k, p := math.Exp(-lambda), 0, 1.0
	for {
		p *= r.Float64()
		if p <= l {
			return k
		}
		k++
	}
}

func (s *Simulator) pub(ctx context.Context, topic, key string, v any) {
	if err := bus.PublishJSON(ctx, s.bus, topic, key, v); err != nil && ctx.Err() == nil {
		slog.Error("publish", "topic", topic, "err", err)
	}
}
