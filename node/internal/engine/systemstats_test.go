package engine

import "testing"

func TestParseMeminfo(t *testing.T) {
	used, total := parseMeminfo("MemTotal:       2048000 kB\nMemFree:         100000 kB\nMemAvailable:   1024000 kB\n")
	if total != 2048000*1024 || used != 1024000*1024 {
		t.Fatalf("used=%d total=%d", used, total)
	}
}

func TestParseProcStat(t *testing.T) {
	idle, total, ok := parseProcStat("cpu  100 0 100 800 200 0 0 0 0 0\ncpu0 1 2 3 4 5 6 7 8\n")
	if !ok || idle != 1000 || total != 1200 {
		t.Fatalf("idle=%d total=%d ok=%v", idle, total, ok)
	}
}
