package hub

import (
	"testing"
	"time"
)

func TestNodeHealthRetainsSystemAndRate(t *testing.T) {
	h := &Hub{conns: map[int64]*conn{}}
	c := &conn{nodeID: 7}
	h.conns[7] = c

	h.noteStats(c, StatsData{
		Users:  map[string]Usage{"a": {Up: 100, Down: 200}},
		System: &SystemStats{CPU: 12.5, MemUsed: 1 << 30, MemTotal: 2 << 30, Uptime: 90061},
	})
	health := h.NodeHealth(7)
	if !health.Known || health.CPU != 12.5 || health.MemTotal != 2<<30 || health.Uptime != 90061 {
		t.Fatalf("health = %+v", health)
	}
	if health.RateUp != 0 {
		t.Fatalf("first report should have no rate, got %v", health.RateUp)
	}

	// Backdate the previous report by 10s: 10000 up bytes => ~1000 B/s.
	c.healthMu.Lock()
	c.lastStats = time.Now().Add(-10 * time.Second)
	c.healthMu.Unlock()
	h.noteStats(c, StatsData{Users: map[string]Usage{"a": {Up: 10000, Down: 20000}}})
	health = h.NodeHealth(7)
	if health.RateUp < 900 || health.RateUp > 1100 || health.RateDown < 1800 || health.RateDown > 2200 {
		t.Fatalf("rates = %v/%v", health.RateUp, health.RateDown)
	}
	// System stats survive a report that omits them.
	if !health.Known || health.CPU != 12.5 {
		t.Fatalf("system stats lost: %+v", health)
	}
	if h.NodeHealth(99).Known {
		t.Fatal("unknown node must not report health")
	}
}
