package copilot

import (
	"context"
	"fmt"

	"github.com/egetaslicay/fleetstream/internal/events"
)

// Rules is a deterministic summarizer. It's the fallback when no API key is
// configured or the model call fails, so the console never goes quiet.
type Rules struct{}

func (Rules) Name() string { return "rules" }

func (Rules) Summarize(_ context.Context, ic IncidentContext) (Draft, error) {
	a := ic.Alert
	d := Draft{Severity: string(a.Severity)}
	var best *NearbyVehicle
	if len(ic.NearbyIdle) > 0 {
		best = &ic.NearbyIdle[0]
	}
	// A replacement only makes sense when a rider is affected.
	if best != nil && (a.Kind == "rider_stranded" || ic.Ride != nil) {
		d.SuggestedVehicle = best.VehicleID
	}
	backup := "No idle vehicle nearby; widen the search or pull one off charging."
	if best != nil {
		backup = fmt.Sprintf("Send %s (%.1f km, ~%.0f min, %.0f%% battery).", best.VehicleID, best.DistanceKm, best.ETASeconds/60, best.BatteryPct)
	}
	switch a.Kind {
	case "rider_stranded":
		d.Severity = string(events.SevCritical)
		d.Headline = fmt.Sprintf("Rider stranded in %s", a.VehicleID)
		d.Summary = fmt.Sprintf("%s faulted mid-trip on %s with a rider on board.", a.VehicleID, a.RideID)
		d.Actions = []string{"Call the rider and confirm they are safe.", backup, "Dispatch roadside support to recover the vehicle."}
	case "vehicle_offline":
		d.Headline = fmt.Sprintf("%s pulled over with a fault", a.VehicleID)
		d.Summary = fmt.Sprintf("%s reported a fault and performed a minimal-risk stop.", a.VehicleID)
		if ic.Ride != nil {
			d.Summary += fmt.Sprintf(" It was serving %s (%s).", ic.Ride.RideID, ic.Ride.Status)
		}
		d.Actions = []string{"Check the vehicle's camera feeds and fault code.", "Keep it out of dispatch until diagnostics clear."}
		if ic.Ride != nil {
			d.Actions = append(d.Actions, backup)
		}
	case "heartbeat_lost":
		d.Headline = fmt.Sprintf("Lost contact with %s", a.VehicleID)
		d.Summary = fmt.Sprintf("No telemetry from %s: %s.", a.VehicleID, a.Message)
		d.Actions = []string{"Try to reach the vehicle over the backup link.", "If it stays dark, send field support to its last known position."}
	case "ride_unserved":
		d.Headline = fmt.Sprintf("%s went unserved", a.RideID)
		d.Summary = "No vehicle could take this ride before the SLA ran out."
		d.Actions = []string{"Notify the rider and offer a credit.", "Check whether the area needs more vehicles repositioned."}
	default:
		d.Headline = a.Kind
		d.Summary = a.Message
	}
	return d, nil
}
