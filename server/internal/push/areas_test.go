package push

import (
	"testing"
)

// Story 094: places in the request body.

func a(cell string, radius int) map[string]any { return map[string]any{"cell": cell, "radius_m": radius} }

func areas(items ...map[string]any) []any {
	out := make([]any, len(items))
	for i, it := range items {
		out[i] = it
	}
	return out
}

func TestSubscribeAreasReachTheStore(t *testing.T) {
	e := newAlertsEnv(t)
	m := goodBody(t)
	delete(m, "cells")
	// Two places in one cell collapse to the larger radius; the list is sorted by cell.
	m["areas"] = areas(a("srywcg", 5000), a("srywce", 2000), a("srywce", 10000))
	if rec := e.do("POST", m, ""); rec.Code != 204 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	got := e.store.rows[m["endpoint"].(string)]
	if got.Legacy || len(got.Areas) != 2 || got.Areas[0] != (Area{"srywce", 10000}) || got.Areas[1] != (Area{"srywcg", 5000}) {
		t.Errorf("stored %+v", got)
	}
}

func TestOldBodyIsALegacyTwoKmPlace(t *testing.T) {
	e := newAlertsEnv(t)
	m := goodBody(t) // carries the old `cells` body
	if rec := e.do("POST", m, ""); rec.Code != 204 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	got := e.store.rows[m["endpoint"].(string)]
	if !got.Legacy || len(got.Areas) != 1 || got.Areas[0].RadiusM != 2000 {
		t.Errorf("stored %+v", got)
	}
}
