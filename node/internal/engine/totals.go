package engine

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/experimental/v2rayapi"
	"github.com/sagernet/sing/service"

	"github.com/Zayvian/veyra-node/internal/proto"
)

// Counter names sing-box's statistics service uses.
const (
	userPrefix     = "user>>>"
	uplinkSuffix   = ">>>traffic>>>uplink"
	downlinkSuffix = ">>>traffic>>>downlink"
)

// statsQuerier is the in-process statistics service. Being in the same process
// means the counters can be read directly; the gRPC endpoint sing-box exposes
// for the same data would mean a listener, a client and generated stubs to
// reach a value already in memory.
type statsQuerier interface {
	QueryStats(context.Context, *v2rayapi.QueryStatsRequest) (*v2rayapi.QueryStatsResponse, error)
}

// readTotals returns the cumulative per-user byte counts.
//
// Reset_ is deliberately false. Resetting would hand back exact deltas with no
// bookkeeping, but it also consumes them: if the report that follows fails to
// reach the panel, that interval's traffic is gone with no way to recover it.
// Reading without resetting means a failed report costs nothing — the next one
// covers both intervals.
func (e *Engine) readTotals(ctx context.Context) (map[string]proto.Usage, error) {
	v2ray := service.FromContext[adapter.V2RayServer](ctx)
	if v2ray == nil {
		return nil, fmt.Errorf("v2ray_api is not enabled in this configuration")
	}
	querier, ok := v2ray.StatsService().(statsQuerier)
	if !ok {
		return nil, fmt.Errorf("the statistics service cannot be queried")
	}

	resp, err := querier.QueryStats(ctx, &v2rayapi.QueryStatsRequest{
		Patterns: []string{userPrefix},
	})
	if err != nil {
		return nil, fmt.Errorf("query stats: %w", err)
	}

	out := map[string]proto.Usage{}
	for _, stat := range resp.GetStat() {
		name, direction, ok := splitUserCounter(stat.GetName())
		if !ok {
			continue
		}
		usage := out[name]
		switch direction {
		case "up":
			usage.Up = stat.GetValue()
		case "down":
			usage.Down = stat.GetValue()
		}
		out[name] = usage
	}
	return out, nil
}

// splitUserCounter pulls the user name and direction out of a counter name like
// "user>>>alice>>>traffic>>>uplink".
func splitUserCounter(counter string) (name, direction string, ok bool) {
	rest, found := strings.CutPrefix(counter, userPrefix)
	if !found {
		return "", "", false
	}
	if n, found := strings.CutSuffix(rest, uplinkSuffix); found {
		return n, "up", n != ""
	}
	if n, found := strings.CutSuffix(rest, downlinkSuffix); found {
		return n, "down", n != ""
	}
	return "", "", false
}

var startedAt = time.Now()

var cpuSample struct {
	sync.Mutex
	idle, total uint64
}

// systemStats reports what the panel displays about the host: CPU% since
// the previous report and memory from /proc, falling back to the Go
// runtime where /proc is absent. Runs every thirty seconds, so reading
// two small proc files is noise next to moving packets.
func systemStats() *proto.SystemStats {
	out := &proto.SystemStats{Uptime: int64(time.Since(startedAt).Seconds())}
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		out.MemUsed, out.MemTotal = parseMeminfo(string(raw))
	}
	if out.MemTotal == 0 {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		out.MemUsed = int64(m.Sys)
	}
	if raw, err := os.ReadFile("/proc/stat"); err == nil {
		if idle, total, ok := parseProcStat(string(raw)); ok {
			cpuSample.Lock()
			if cpuSample.total > 0 && total > cpuSample.total {
				dTotal := float64(total - cpuSample.total)
				dIdle := float64(idle - cpuSample.idle)
				out.CPU = (1 - dIdle/dTotal) * 100
			}
			cpuSample.idle, cpuSample.total = idle, total
			cpuSample.Unlock()
		}
	}
	return out
}

// parseMeminfo returns used (total-available) and total bytes.
func parseMeminfo(raw string) (used, total int64) {
	var avail int64
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		kb, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total = kb * 1024
		case "MemAvailable:":
			avail = kb * 1024
		}
	}
	if total > 0 && avail > 0 && avail <= total {
		used = total - avail
	}
	return used, total
}

// parseProcStat returns idle (idle+iowait) and total jiffies from the
// aggregate cpu line.
func parseProcStat(raw string) (idle, total uint64, ok bool) {
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) < 9 || f[0] != "cpu" {
			continue
		}
		for i, v := range f[1:] {
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return 0, 0, false
			}
			total += n
			if i == 3 || i == 4 { // idle, iowait
				idle += n
			}
		}
		return idle, total, total > 0
	}
	return 0, 0, false
}
