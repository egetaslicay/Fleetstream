package geo

import (
	"math"
	"testing"
)

func TestDistanceKm(t *testing.T) {
	// Texas Capitol -> UT Tower is ~1.3 km as the crow flies.
	d := DistanceKm(Point{30.2747, -97.7404}, Point{30.2862, -97.7394})
	if math.Abs(d-1.28) > 0.1 {
		t.Fatalf("unexpected distance %.3f", d)
	}
}

func TestMoveTowardArrives(t *testing.T) {
	a, b := Point{30.26, -97.74}, Point{30.27, -97.74}
	p, done := a, false
	for i := 0; i < 100 && !done; i++ {
		p, done = MoveToward(p, b, 0.1)
	}
	if !done || p != b {
		t.Fatalf("did not arrive: %+v", p)
	}
}
