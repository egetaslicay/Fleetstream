package copilot

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/egetaslicay/fleetstream/internal/bus"
	"github.com/egetaslicay/fleetstream/internal/events"
)

// Service consumes the fleet streams and publishes an incident to
// ops.incidents for each alert worth a human's attention.
type Service struct {
	Bus        bus.Bus
	Summarizer Summarizer
	Workers    int
	Now        func() time.Time

	mu     sync.Mutex
	state  *State
	dedupe *deduper
	jobs   chan IncidentContext
}

func (s *Service) Run(ctx context.Context) error {
	if s.Now == nil {
		s.Now = time.Now
	}
	if s.Workers == 0 {
		s.Workers = 2
	}
	s.state = NewState()
	s.dedupe = &deduper{window: 60 * time.Second, seen: map[string]time.Time{}}
	s.jobs = make(chan IncidentContext, 32)
	for i := 0; i < s.Workers; i++ {
		go s.worker(ctx)
	}
	slog.Info("copilot ready", "summarizer", s.Summarizer.Name())
	return s.Bus.Subscribe(ctx, "ops-copilot",
		[]string{events.TopicTelemetry, events.TopicAssignment, events.TopicRideEvent, events.TopicAlert}, s.handle)
}

func (s *Service) handle(_ context.Context, m bus.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch m.Topic {
	case events.TopicTelemetry:
		var t events.Telemetry
		if err := json.Unmarshal(m.Value, &t); err != nil {
			return err
		}
		s.state.OnTelemetry(t)
	case events.TopicAssignment:
		var a events.RideAssignment
		if err := json.Unmarshal(m.Value, &a); err != nil {
			return err
		}
		s.state.OnAssignment(a)
	case events.TopicRideEvent:
		var e events.RideEvent
		if err := json.Unmarshal(m.Value, &e); err != nil {
			return err
		}
		s.state.OnRideEvent(e)
	case events.TopicAlert:
		var a events.Alert
		if err := json.Unmarshal(m.Value, &a); err != nil {
			return err
		}
		s.state.OnAlert(a)
		if !triggers[a.Kind] || !s.dedupe.allow(a, s.Now()) {
			return nil
		}
		select {
		case s.jobs <- s.state.Build(a):
		default:
			slog.Warn("copilot queue full, skipping alert", "kind", a.Kind, "vehicle", a.VehicleID)
		}
	}
	return nil
}

func (s *Service) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case ic := <-s.jobs:
			inc := s.summarize(ctx, ic)
			if err := bus.PublishJSON(ctx, s.Bus, events.TopicIncident, inc.VehicleID, inc); err != nil && ctx.Err() == nil {
				slog.Error("publish incident", "err", err)
			}
		}
	}
}

// summarize calls the configured summarizer and falls back to rules on error,
// so an API outage degrades the write-up instead of dropping it.
func (s *Service) summarize(ctx context.Context, ic IncidentContext) events.Incident {
	start := s.Now()
	source := s.Summarizer.Name()
	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	d, err := s.Summarizer.Summarize(cctx, ic)
	cancel()
	if err != nil {
		slog.Warn("summarizer failed, using rules", "summarizer", source, "err", err)
		d, _ = Rules{}.Summarize(ctx, ic)
		source = "rules"
	}
	return finalize(ic, d, source, s.Now().Sub(start))
}

// finalize validates a draft against the context before it reaches operators.
func finalize(ic IncidentContext, d Draft, source string, took time.Duration) events.Incident {
	sev := events.Severity(d.Severity)
	if sev != events.SevCritical && sev != events.SevWarning && sev != events.SevInfo {
		sev = ic.Alert.Severity
	}
	// Only accept a suggested vehicle that actually is a nearby idle vehicle.
	suggested := ""
	for _, v := range ic.NearbyIdle {
		if v.VehicleID == d.SuggestedVehicle {
			suggested = v.VehicleID
		}
	}
	if len(d.Actions) > 4 {
		d.Actions = d.Actions[:4]
	}
	return events.Incident{
		ID:        fmt.Sprintf("inc-%d", ic.Alert.Timestamp.UnixNano()),
		AlertKind: ic.Alert.Kind, VehicleID: ic.Alert.VehicleID, RideID: ic.Alert.RideID,
		Severity: sev, Headline: d.Headline, Summary: d.Summary, Actions: d.Actions,
		SuggestedVehicle: suggested, Source: source, LatencyMs: took.Milliseconds(), Timestamp: ic.Alert.Timestamp,
	}
}
