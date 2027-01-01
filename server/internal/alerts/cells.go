package alerts

import (
	"math"
	"sort"
)

// Geohash precision 6 has 30 bits: 15 for longitude, 15 for latitude (ADR 0007).
const (
	precisionBits = 15
	gridSize      = 1 << precisionBits
	cellLonDeg    = 360.0 / gridSize
	cellLatDeg    = 180.0 / gridSize
	earthRadiusM  = 6371008.8
	base32        = "0123456789bcdefghjkmnpqrstuvwxyz"
)

// Cover returns the precision-6 geohash cells whose box lies within radiusM of
// the point (distance from the point to the nearest point of the box), sorted.
// A device in any returned cell can be at most about one cell (1 km) beyond
// the radius from the post, and every cell that really intersects the circle is
// included.
func Cover(lat, lon, radiusM float64) []string {
	if radiusM <= 0 || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return nil
	}
	dLat := radiusM / earthRadiusM * 180 / math.Pi
	cosLat := math.Cos(lat * math.Pi / 180)
	dLon := 180.0
	if cosLat > 1e-6 {
		dLon = math.Min(180, dLat/cosLat)
	}
	y0, y1 := latIndex(lat-dLat), latIndex(lat+dLat)
	x0, x1 := lonIndex(lon-dLon), lonIndex(lon+dLon)
	var out []string
	for y := y0; y <= y1; y++ {
		south, north := -90+float64(y)*cellLatDeg, -90+float64(y+1)*cellLatDeg
		for x := x0; x <= x1; x++ {
			west, east := -180+float64(x)*cellLonDeg, -180+float64(x+1)*cellLonDeg
			nearLat := math.Min(math.Max(lat, south), north)
			nearLon := math.Min(math.Max(lon, west), east)
			if haversineM(lat, lon, nearLat, nearLon) <= radiusM {
				out = append(out, encodeCell(x, y))
			}
		}
	}
	sort.Strings(out)
	return out
}

// AreaRadii are the radii a person can choose for a place (metres, ADR 0014).
var AreaRadii = [...]int{2000, 5000, 10000}

// CoverArea returns the cells whose place of radius radiusM matches the post at
// (lat, lon). It is Cover with 1 % extra: the web circle is drawn on a slightly
// different earth model than the haversine here and the box distance clamps
// latitude and longitude separately, so without the margin a device right at
// the edge of its circle could be missed by a few metres.
func CoverArea(lat, lon float64, radiusM int) []string {
	return Cover(lat, lon, float64(radiusM)*1.01)
}

// CellOf returns the precision-6 geohash cell holding the point ("" outside the globe).
func CellOf(lat, lon float64) string {
	if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return ""
	}
	return encodeCell(lonIndex(lon), latIndex(lat))
}

func latIndex(lat float64) int {
	return clampIdx(int(math.Floor((lat + 90) / cellLatDeg)))
}

func lonIndex(lon float64) int {
	return clampIdx(int(math.Floor((lon + 180) / cellLonDeg)))
}

func clampIdx(i int) int { return min(max(i, 0), gridSize-1) }

// encodeCell interleaves the longitude bits (first) and latitude bits of the
// grid indices and writes them in the geohash base 32 alphabet.
func encodeCell(x, y int) string {
	var bits uint32
	for i := precisionBits - 1; i >= 0; i-- {
		bits = bits<<1 | uint32(x>>i&1)
		bits = bits<<1 | uint32(y>>i&1)
	}
	var b [6]byte
	for i := 5; i >= 0; i-- {
		b[i] = base32[bits&31]
		bits >>= 5
	}
	return string(b[:])
}

func haversineM(lat1, lon1, lat2, lon2 float64) float64 {
	const rad = math.Pi / 180
	dLat, dLon := (lat2-lat1)*rad, (lon2-lon1)*rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * earthRadiusM * math.Asin(math.Min(1, math.Sqrt(a)))
}
