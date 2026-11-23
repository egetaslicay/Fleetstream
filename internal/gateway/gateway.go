// Package gateway is the operations backend: it materializes a read model from
// every topic and serves it over REST + Server-Sent Events to the ops console.
package gateway

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"math/rand"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/egetaslicay/fleetstream/internal/bus"
	"github.com/egetaslicay/fleetstream/internal/events"
	"github.com/egetaslicay/fleetstream/internal/geo"
)

// The React console is built into dist/app (see web/). dist/.gitkeep keeps
// the embed valid before the first frontend build.
//
//go:embed all:dist
var distFS embed.FS

type Ride struct {
	RideID      string            `json:"ride_id"`
	VehicleID   string            `json:"vehicle_id,omitempty"`
	Status      events.RideStatus `json:"status"`
	Pickup      geo.Point         `json:"pickup"`
	Dropoff     geo.Point         `json:"dropoff"`
	PickupETA   float64           `json:"pickup_eta_s,omitempty"`
	Attempt     int               `json:"attempt,omitempty"`
	RequestedAt time.Time         `json:"requested_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
}

type Stats struct {
	Requested    int            `json:"requested"`
	Assigned     int            `json:"assigned"`
	Completed    int            `json:"completed"`
	Unserved     int            `json:"unserved"`
	Faults       int            `json:"faults"`
	Redispatched int            `json:"redispatched"`
	AvgPickupETA float64        `json:"avg_pickup_eta_s"`
	P95AssignMs  float64        `json:"p95_assign_latency_ms"`
	ByState      map[string]int `json:"by_state"`
	EventsPerSec float64        `json:"events_per_sec"`
	FleetBattery float64        `json:"fleet_avg_battery"`
}

type Snapshot struct {
	Vehicles  []events.Telemetry `json:"vehicles"`
	Rides     []Ride             `json:"rides"`
	Alerts    []events.Alert     `json:"alerts"`
	Incidents []events.Incident  `json:"incidents"`
	Stats     Stats              `json:"stats"`
	At        time.Time          `json:"at"`
}

type Gateway struct {
	Bus   bus.Bus
	Group string

	mu         sync.RWMutex
	vehicles   map[string]events.Telemetry
	rides      map[string]*Ride
	alerts     []events.Alert
	incidents  []events.Incident
	stats      Stats
	etaSum     float64
	assignLat  []float64 // ring buffer of request->assignment latency (ms)
	evCount    int
	evRate     float64
	lastRateAt time.Time
}

func (g *Gateway) init() {
	g.vehicles = map[string]events.Telemetry{}
	g.rides = map[string]*Ride{}
	g.lastRateAt = time.Now()
	if g.Group == "" {
		g.Group = "ops-gateway"
	}
}

func (g *Gateway) Consume(ctx context.Context) {
	g.init()
	go g.janitor(ctx)
	if err := g.Bus.Subscribe(ctx, g.Group, events.AllTopics, g.handle); err != nil {
		slog.Error("gateway subscribe", "err", err)
	}
}

func (g *Gateway) handle(_ context.Context, m bus.Message) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.evCount++
	now := time.Now()
	switch m.Topic {
	case events.TopicTelemetry:
		var t events.Telemetry
		if err := json.Unmarshal(m.Value, &t); err != nil {
			return err
		}
		g.vehicles[t.VehicleID] = t
	case events.TopicRideRequest:
		var r events.RideRequest
		if err := json.Unmarshal(m.Value, &r); err != nil {
			return err
		}
		if _, ok := g.rides[r.RideID]; !ok {
			g.stats.Requested++
			g.rides[r.RideID] = &Ride{RideID: r.RideID, Status: events.RideRequested, Pickup: r.Pickup, Dropoff: r.Dropoff, RequestedAt: r.RequestedAt, UpdatedAt: now}
		}
	case events.TopicAssignment:
		var a events.RideAssignment
		if err := json.Unmarshal(m.Value, &a); err != nil {
			return err
		}
		if r, ok := g.rides[a.RideID]; ok {
			r.VehicleID, r.PickupETA, r.Attempt, r.Status, r.UpdatedAt = a.VehicleID, a.PickupETA, a.Attempt, events.RideAssigned, now
			if a.Attempt == 1 {
				g.stats.Assigned++
				g.etaSum += a.PickupETA
				g.assignLat = append(g.assignLat, float64(a.AssignedAt.Sub(r.RequestedAt).Milliseconds()))
				if len(g.assignLat) > 500 {
					g.assignLat = g.assignLat[1:]
				}
			}
		}
	case events.TopicRideEvent:
		var ev events.RideEvent
		if err := json.Unmarshal(m.Value, &ev); err != nil {
			return err
		}
		r, ok := g.rides[ev.RideID]
		if !ok || ev.Status == events.RideAssigned {
			return nil
		}
		switch ev.Status {
		case events.RideCompleted:
			g.stats.Completed++
		case events.RideUnserved:
			g.stats.Unserved++
		case events.RideVehicleFault:
			g.stats.Faults++
		}
		r.Status, r.UpdatedAt = ev.Status, now
	case events.TopicAlert:
		var a events.Alert
		if err := json.Unmarshal(m.Value, &a); err != nil {
			return err
		}
		if a.Kind == "redispatch" {
			g.stats.Redispatched++
		}
		g.alerts = append([]events.Alert{a}, g.alerts...)
		if len(g.alerts) > 60 {
			g.alerts = g.alerts[:60]
		}
	case events.TopicIncident:
		var inc events.Incident
		if err := json.Unmarshal(m.Value, &inc); err != nil {
			return err
		}
		g.incidents = append([]events.Incident{inc}, g.incidents...)
		if len(g.incidents) > 20 {
			g.incidents = g.incidents[:20]
		}
	}
	return nil
}

// janitor evicts terminal rides so the read model stays bounded.
func (g *Gateway) janitor(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			g.mu.Lock()
			for id, r := range g.rides {
				terminal := r.Status == events.RideCompleted || r.Status == events.RideUnserved
				if terminal && now.Sub(r.UpdatedAt) > 5*time.Second {
					delete(g.rides, id)
				}
			}
			el := now.Sub(g.lastRateAt).Seconds()
			g.evRate, g.evCount, g.lastRateAt = float64(g.evCount)/el, 0, now
			g.mu.Unlock()
		}
	}
}

func (g *Gateway) Snapshot() Snapshot {
	g.mu.RLock()
	defer g.mu.RUnlock()
	s := Snapshot{At: time.Now(), Vehicles: []events.Telemetry{}, Rides: []Ride{}, Alerts: append([]events.Alert{}, g.alerts...), Incidents: append([]events.Incident{}, g.incidents...), Stats: g.stats}
	s.Stats.ByState = map[string]int{}
	var batt float64
	for _, v := range g.vehicles {
		s.Vehicles = append(s.Vehicles, v)
		s.Stats.ByState[string(v.State)]++
		batt += v.BatteryPct
	}
	if n := len(g.vehicles); n > 0 {
		s.Stats.FleetBattery = batt / float64(n)
	}
	sort.Slice(s.Vehicles, func(i, j int) bool { return s.Vehicles[i].VehicleID < s.Vehicles[j].VehicleID })
	for _, r := range g.rides {
		s.Rides = append(s.Rides, *r)
	}
	sort.Slice(s.Rides, func(i, j int) bool { return s.Rides[i].RequestedAt.After(s.Rides[j].RequestedAt) })
	if g.stats.Assigned > 0 {
		s.Stats.AvgPickupETA = g.etaSum / float64(g.stats.Assigned)
	}
	if n := len(g.assignLat); n > 0 {
		c := append([]float64(nil), g.assignLat...)
		sort.Float64s(c)
		s.Stats.P95AssignMs = c[int(float64(n-1)*0.95)]
	}
	s.Stats.EventsPerSec = g.evRate
	return s
}

func (g *Gateway) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", consoleHandler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /api/snapshot", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, g.Snapshot()) })
	mux.HandleFunc("GET /api/stream", g.stream)
	mux.HandleFunc("POST /api/rides", g.requestRide)
	return mux
}

// stream pushes snapshots over Server-Sent Events.
func (g *Gateway) stream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	t := time.NewTicker(400 * time.Millisecond)
	defer t.Stop()
	for {
		buf, _ := json.Marshal(g.Snapshot())
		fmt.Fprintf(w, "data: %s\n\n", buf)
		fl.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-t.C:
		}
	}
}

// requestRide lets an operator (or a rider app) inject a ride through Kafka.
func (g *Gateway) requestRide(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Pickup  *geo.Point `json:"pickup"`
		Dropoff *geo.Point `json:"dropoff"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	if body.Pickup == nil {
		p := geo.Austin.Random(rng)
		body.Pickup = &p
	}
	if body.Dropoff == nil {
		p := geo.Austin.Random(rng)
		body.Dropoff = &p
	}
	req := events.RideRequest{
		RideID: fmt.Sprintf("ops-%d", time.Now().UnixNano()), RiderID: "ops-console",
		Pickup: *body.Pickup, Dropoff: *body.Dropoff, RequestedAt: time.Now(),
	}
	if err := bus.PublishJSON(r.Context(), g.Bus, events.TopicRideRequest, req.RideID, req); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, req)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// consoleHandler serves the built React app, or a hint if it hasn't been built.
func consoleHandler() http.Handler {
	app, err := fs.Sub(distFS, "dist/app")
	if err == nil {
		if _, err = fs.Stat(app, "index.html"); err == nil {
			return http.FileServer(http.FS(app))
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<p style="font-family:sans-serif">Console not built yet. Run <code>make web</code> (or <code>cd web && npm run dev</code>). The API is up at <a href="/api/snapshot">/api/snapshot</a>.</p>`)
	})
}
