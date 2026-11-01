// Package geo holds the small amount of geodesy the fleet needs.
package geo

import (
	"math"
	"math/rand"
)

type Point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// Bounds is a lat/lng rectangle, i.e. an operational design domain (ODD).
type Bounds struct {
	MinLat, MaxLat, MinLng, MaxLng float64
}

// Austin is a rough geofence around central Austin, TX.
var Austin = Bounds{MinLat: 30.20, MaxLat: 30.36, MinLng: -97.83, MaxLng: -97.66}

func (b Bounds) Contains(p Point) bool {
	return p.Lat >= b.MinLat && p.Lat <= b.MaxLat && p.Lng >= b.MinLng && p.Lng <= b.MaxLng
}

func (b Bounds) Random(r *rand.Rand) Point {
	return Point{
		Lat: b.MinLat + r.Float64()*(b.MaxLat-b.MinLat),
		Lng: b.MinLng + r.Float64()*(b.MaxLng-b.MinLng),
	}
}

const earthRadiusKm = 6371.0

// DistanceKm is the great-circle (haversine) distance between two points.
func DistanceKm(a, b Point) float64 {
	toRad := func(d float64) float64 { return d * math.Pi / 180 }
	dLat := toRad(b.Lat - a.Lat)
	dLng := toRad(b.Lng - a.Lng)
	h := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(toRad(a.Lat))*math.Cos(toRad(b.Lat))*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * earthRadiusKm * math.Asin(math.Sqrt(h))
}

// RoadFactor approximates the detour ratio of a street grid vs. a straight line.
const RoadFactor = 1.3

// RoadKm estimates driving distance.
func RoadKm(a, b Point) float64 { return DistanceKm(a, b) * RoadFactor }

// MoveToward advances from `from` toward `to` by at most stepKm.
// It returns the new point and whether the destination was reached.
func MoveToward(from, to Point, stepKm float64) (Point, bool) {
	d := DistanceKm(from, to)
	if d <= stepKm || d == 0 {
		return to, true
	}
	f := stepKm / d
	return Point{Lat: from.Lat + (to.Lat-from.Lat)*f, Lng: from.Lng + (to.Lng-from.Lng)*f}, false
}
