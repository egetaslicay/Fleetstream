package dispatch

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/egetaslicay/fleetstream/internal/bus"
	"github.com/egetaslicay/fleetstream/internal/events"
)

// Service runs the Engine against the event bus. State is rebuilt from the
// telemetry stream, so a restarted dispatcher converges within one heartbeat.
type Service struct {
	Bus    bus.Bus
	Engine *Engine
	Tick   time.Duration
	Now    func() time.Time
	mu     sync.Mutex
}

func (s *Service) Run(ctx context.Context) error {
	if s.Now == nil {
		s.Now = time.Now
	}
	if s.Tick == 0 {
		s.Tick = 250 * time.Millisecond
	}
	go func() {
		err := s.Bus.Subscribe(ctx, "dispatcher",
			[]string{events.TopicTelemetry, events.TopicRideRequest, events.TopicRideEvent}, s.handle)
		if err != nil {
			slog.Error("dispatcher subscribe", "err", err)
		}
	}()
	t := time.NewTicker(s.Tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			s.mu.Lock()
			out := s.Engine.Tick(s.Now())
			s.mu.Unlock()
			s.publish(ctx, out)
		}
	}
}

func (s *Service) handle(ctx context.Context, m bus.Message) error {
	now := s.Now()
	var out Output
	s.mu.Lock()
	switch m.Topic {
	case events.TopicTelemetry:
		var t events.Telemetry
		if err := json.Unmarshal(m.Value, &t); err != nil {
			s.mu.Unlock()
			return err
		}
		out = s.Engine.OnTelemetry(t, now)
	case events.TopicRideRequest:
		var r events.RideRequest
		if err := json.Unmarshal(m.Value, &r); err != nil {
			s.mu.Unlock()
			return err
		}
		out = s.Engine.OnRideRequest(r, now)
	case events.TopicRideEvent:
		var ev events.RideEvent
		if err := json.Unmarshal(m.Value, &ev); err != nil {
			s.mu.Unlock()
			return err
		}
		out = s.Engine.OnRideEvent(ev, now)
	}
	s.mu.Unlock()
	s.publish(ctx, out)
	return nil
}

func (s *Service) publish(ctx context.Context, out Output) {
	for _, a := range out.Assignments {
		s.pub(ctx, events.TopicAssignment, a.VehicleID, a)
		slog.Info("assigned", "ride", a.RideID, "vehicle", a.VehicleID, "eta_s", a.PickupETA, "attempt", a.Attempt)
	}
	for _, ev := range out.RideEvents {
		s.pub(ctx, events.TopicRideEvent, ev.RideID, ev)
	}
	for _, al := range out.Alerts {
		s.pub(ctx, events.TopicAlert, al.VehicleID, al)
	}
}

func (s *Service) pub(ctx context.Context, topic, key string, v any) {
	if err := bus.PublishJSON(ctx, s.Bus, topic, key, v); err != nil && ctx.Err() == nil {
		slog.Error("publish", "topic", topic, "err", err)
	}
}
