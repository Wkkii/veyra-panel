package web

import (
	"strings"
	"testing"
	"time"

	"github.com/Zayvian/veyra-panel/internal/service"
)

func days(values ...int64) []service.DailyTotal {
	base := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	out := make([]service.DailyTotal, len(values))
	for i, v := range values {
		out[i] = service.DailyTotal{Day: base.AddDate(0, 0, i), Bytes: v}
	}
	return out
}

func TestTrafficChartIsWellFormed(t *testing.T) {
	svg := string(trafficChart(days(0, 100, 5000, 250, 0, 900, 1<<30)))

	if !strings.HasPrefix(svg, "<svg ") || !strings.HasSuffix(svg, "</svg>") {
		t.Fatalf("not a complete svg element: %.60s…", svg)
	}
	if got := strings.Count(svg, "<title>"); got != 7 {
		t.Errorf("drew %d bars, want 7", got)
	}
	if strings.Count(svg, "<path ") != strings.Count(svg, "</path>") ||
		strings.Count(svg, "<rect ") != strings.Count(svg, "</rect>") {
		t.Error("unbalanced bar elements")
	}
	if !strings.Contains(svg, `role="img"`) {
		t.Error("no accessible role")
	}
}

func TestEmptyHistoryDrawsNothing(t *testing.T) {
	if got := trafficChart(nil); got != "" {
		t.Errorf("expected no chart for no data, got %q", got)
	}
}

// A day with no traffic must stay visible as a gap. Drawing it at full height,
// or omitting it, turns an outage into something that looks normal.
func TestZeroDaysAreDrawnFaint(t *testing.T) {
	svg := string(trafficChart(days(0, 1000)))
	if !strings.Contains(svg, `opacity="0.25"`) {
		t.Error("a zero day was not drawn as a faint tick")
	}
	if !strings.Contains(svg, `opacity="0.75"`) && !strings.Contains(svg, `opacity="1"`) {
		t.Error("a non-zero day was not drawn solid")
	}
	// Date and value labels are part of the chart now.
	if !strings.Contains(svg, "09-01") || !strings.Contains(svg, "1000 B") && !strings.Contains(svg, "1000") {
		t.Errorf("labels missing: %s", svg)
	}
}

// Every bar must be at least a pixel tall. A day with real but small traffic
// that renders as nothing reads as an outage.
func TestSmallValuesStayVisible(t *testing.T) {
	svg := string(trafficChart(days(1, 1<<40)))
	if strings.Contains(svg, `height="0"`) {
		t.Error("a non-zero day was drawn with zero height")
	}
}

// Byte counts are int64 and a busy day can exceed float32's exact range;
// scaling has to stay in integers.
func TestLargeValuesDoNotOverflow(t *testing.T) {
	svg := string(trafficChart(days(1<<62, 1<<61)))
	if strings.Contains(svg, "height=\"-") || strings.Contains(svg, "NaN") {
		t.Errorf("scaling overflowed: %s", svg)
	}
}

// Today is highlighted and labelled as today, not by date.
func TestChartLabelsToday(t *testing.T) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	svg := string(trafficChart([]service.DailyTotal{
		{Day: today.AddDate(0, 0, -1), Bytes: 100, Up: 40, Down: 60},
		{Day: today, Bytes: 200, Up: 50, Down: 150},
	}))
	if !strings.Contains(svg, "今天") {
		t.Errorf("today not labelled: %s", svg)
	}
	if strings.Contains(svg, "preserveAspectRatio") {
		t.Error("chart must not stretch with preserveAspectRatio")
	}
	// Hover title breaks the day into up/down.
	if !strings.Contains(svg, "上行") || !strings.Contains(svg, "下行") {
		t.Errorf("hover up/down missing: %s", svg)
	}
}

// A calendar month (31 bars) labels by day of month with compact values,
// so neighbouring labels do not collide.
func TestMonthChartDenseLabels(t *testing.T) {
	vals := make([]int64, 31)
	vals[27] = 8<<30 + 800<<20
	vals[28] = 7 << 30
	svg := string(trafficChart(days(vals...)))
	if got := strings.Count(svg, "<title>"); got != 31 {
		t.Errorf("drew %d bars, want 31", got)
	}
	if !strings.Contains(svg, ">30<") || !strings.Contains(svg, ">1<") {
		t.Errorf("day-of-month labels missing")
	}
	if strings.Contains(svg, "GiB</text>") && strings.Count(svg, "GiB</text>") > 2 {
		t.Errorf("dense value labels should be compact: %s", svg)
	}
}

// Duo's redesign: total + cumulative pill, 7/14/month toggle, amber peak.
func TestTrafficChartBlock(t *testing.T) {
	month := days(make([]int64, 31)...)
	month[27].Bytes = 8 << 30
	html := string(trafficChartBlock("2026年12月流量", month, days(1, 2, 3), days(4, 5)))
	for _, want := range []string{"2026年12月流量", "本月累计", "近 7 天", "近 14 天", "本月", "峰值",
		`data-chart-view="7"`, `data-chart-panel="m"`, "#fcd34d", "#e4e4e7", "drop-shadow", "data-tip="} {
		if !strings.Contains(html, want) {
			t.Errorf("chart block missing %q", want)
		}
	}
	if strings.Count(html, "<svg ") != 3 {
		t.Errorf("want 3 view svgs, got %d", strings.Count(html, "<svg "))
	}
}
