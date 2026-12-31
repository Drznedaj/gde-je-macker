package alerts

import (
	"math"
	"math/rand"
	"strings"
	"testing"

	"github.com/Drznedaj/gde-je-macker/server/internal/posts"
)

// Beograd, city centre.
const (
	bgLat = 44.8176
	bgLon = 20.4633
)

func cellOf(lat, lon float64) string { return encodeCell(lonIndex(lon), latIndex(lat)) }

func TestEncodeCellMatchesKnownGeohash(t *testing.T) {
	// Well-known geohash: (57.64911, 10.40744) = u4pruydqqvj; precision 6 prefix u4pruy.
	if got := cellOf(57.64911, 10.40744); got != "u4pruy" {
		t.Errorf("cell = %s, want u4pruy", got)
	}
	// Beograd lies in the srywc... block.
	if got := cellOf(bgLat, bgLon); !strings.HasPrefix(got, "srywc") {
		t.Errorf("Beograd cell = %s", got)
	}
}

func TestCoverCountsMatchSpikeTable(t *testing.T) {
	// Spike 022 upper bounds: 0.8 km <= 12, 1.6 km <= 35, 5 km <= 234 cells.
	// Lower bound: the circle's area over the cell area (0.87 x 0.61 km at this latitude).
	cellKm2 := cellLatDeg * 111.2 * cellLonDeg * 111.2 * math.Cos(bgLat*math.Pi/180)
	for _, tc := range []struct {
		radius float64
		max    int
	}{{800, 12}, {1600, 35}, {5000, 234}} {
		got := Cover(bgLat, bgLon, tc.radius)
		minWant := int(math.Pi * math.Pow(tc.radius/1000, 2) / cellKm2)
		if len(got) > tc.max || len(got) < minWant {
			t.Errorf("radius %.0f m: %d cells, want between %d and %d", tc.radius, len(got), minWant, tc.max)
		}
		t.Logf("radius %.0f m: %d cells (bound %d)", tc.radius, len(got), tc.max)
	}
}

func TestCoverKeepsOnlyCellsWithinRadius(t *testing.T) {
	for _, r := range []float64{800, 5000} {
		cells := Cover(bgLat, bgLon, r)
		in := map[string]bool{}
		for _, c := range cells {
			in[c] = true
		}
		if !in[cellOf(bgLat, bgLon)] {
			t.Errorf("r=%.0f: home cell missing", r)
		}
		// Complete: every point on and inside the circle falls in a returned cell.
		for bearing := 0.0; bearing < 360; bearing += 7 {
			for _, f := range []float64{0.2, 0.6, 0.999} {
				la, lo := offset(bgLat, bgLon, r*f, bearing)
				if !in[cellOf(la, lo)] {
					t.Fatalf("r=%.0f: point at %.0f m bearing %.0f is in cell %s, not covered", r, r*f, bearing, cellOf(la, lo))
				}
			}
		}
		// Tight: a point 1.2 km (about one cell and a half) beyond the radius is not covered.
		for bearing := 0.0; bearing < 360; bearing += 30 {
			la, lo := offset(bgLat, bgLon, r+1200, bearing)
			if in[cellOf(la, lo)] {
				t.Errorf("r=%.0f: point 1.2 km beyond the radius (bearing %.0f) is covered", r, bearing)
			}
		}
		// The overshoot is below about 1 km: no covered cell is farther than the radius from the post
		// by more than the cell diagonal, and each covered cell's nearest point is within the radius.
		for _, c := range cells {
			if d := boxDistance(t, c, bgLat, bgLon); d > r {
				t.Errorf("cell %s box is %.0f m away, radius %.0f", c, d, r)
			}
		}
	}
}

// Story 094: nobody inside the drawn circle is missed. The device pin is a random point of Serbia,
// the post a random point inside the circle around it (distance at most the radius, as the web
// draws it); the pin's cell must be among the cells matched for that post.
func TestNobodyInsideTheCircleIsMissed(t *testing.T) {
	rnd := rand.New(rand.NewSource(94))
	for _, r := range AreaRadii {
		for i := 0; i < 4000; i++ {
			pinLat, pinLon := 42.3+rnd.Float64()*3.8, 19.0+rnd.Float64()*3.9
			dist, bearing := float64(r)*math.Sqrt(rnd.Float64()), rnd.Float64()*360
			if i%4 == 0 {
				dist = float64(r) // right on the edge
			}
			la, lo := offset(pinLat, pinLon, dist, bearing)
			la, lo = posts.Round3(la), posts.Round3(lo)
			// The rounded point is what matching sees; the circle contains it up to the rounding (< 80 m),
			// which the 1 % margin does not cover at 2 km, so measure the distance to the rounded point.
			if haversineM(pinLat, pinLon, la, lo) > float64(r) {
				continue
			}
			if !contains(CoverArea(la, lo, r), CellOf(pinLat, pinLon)) {
				t.Fatalf("r=%d: pin %.5f,%.5f inside the circle of post %.3f,%.3f (%.0f m) is not matched", r, pinLat, pinLon, la, lo, dist)
			}
		}
	}
}

// A place whose circle is clearly out of reach (more than the radius plus one cell and a half away) is never matched.
func TestPostJustOutsideIsNotMatched(t *testing.T) {
	for _, r := range AreaRadii {
		for bearing := 0.0; bearing < 360; bearing += 15 {
			la, lo := offset(bgLat, bgLon, float64(r)+1500, bearing)
			if contains(CoverArea(bgLat, bgLon, r), CellOf(la, lo)) {
				t.Errorf("r=%d bearing %.0f: pin 1.5 km beyond the radius is matched", r, bearing)
			}
		}
	}
}

func TestCoverAreaSizesAndNesting(t *testing.T) {
	prev := 0
	for _, r := range AreaRadii {
		n := len(CoverArea(bgLat, bgLon, r))
		if n <= prev {
			t.Errorf("r=%d covers %d cells, not more than the smaller radius (%d)", r, n, prev)
		}
		prev = n
		t.Logf("%d m covers %d cells", r, n)
	}
	if prev > 800 {
		t.Errorf("10 km covers %d cells, want about 700", prev)
	}
}

func TestCoverRejectsBadInput(t *testing.T) {
	if Cover(95, 20, 500) != nil || Cover(44, 20, 0) != nil || Cover(44, 200, 500) != nil {
		t.Error("bad input must give no cells")
	}
}


// offset moves a point by dist metres along bearing (degrees from north).
func offset(lat, lon, dist, bearing float64) (float64, float64) {
	const rad = math.Pi / 180
	d := dist / earthRadiusM
	b := bearing * rad
	la1, lo1 := lat*rad, lon*rad
	la2 := math.Asin(math.Sin(la1)*math.Cos(d) + math.Cos(la1)*math.Sin(d)*math.Cos(b))
	lo2 := lo1 + math.Atan2(math.Sin(b)*math.Sin(d)*math.Cos(la1), math.Cos(d)-math.Sin(la1)*math.Sin(la2))
	return la2 / rad, lo2 / rad
}

// boxDistance decodes a geohash independently of encodeCell and measures the
// distance from (lat, lon) to the nearest point of its box.
func boxDistance(t *testing.T, cell string, lat, lon float64) float64 {
	t.Helper()
	latLo, latHi, lonLo, lonHi := -90.0, 90.0, -180.0, 180.0
	even := true
	for _, ch := range cell {
		v := strings.IndexRune(base32, ch)
		for i := 4; i >= 0; i-- {
			bit := v >> i & 1
			if even {
				mid := (lonLo + lonHi) / 2
				if bit == 1 {
					lonLo = mid
				} else {
					lonHi = mid
				}
			} else {
				mid := (latLo + latHi) / 2
				if bit == 1 {
					latLo = mid
				} else {
					latHi = mid
				}
			}
			even = !even
		}
	}
	return haversineM(lat, lon, math.Min(math.Max(lat, latLo), latHi), math.Min(math.Max(lon, lonLo), lonHi))
}
