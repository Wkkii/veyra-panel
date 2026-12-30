package web

import (
	"fmt"
	"html/template"
	"strings"
	"time"

	"github.com/Zayvian/veyra-panel/internal/service"
)

// trafficChart renders a bar chart as inline SVG: one bar per day with its
// date and total labelled, today highlighted, empty days shown as a visible
// zero tick. Hovering a bar breaks the day into up/down.
//
// Server-rendered rather than drawn by a charting library: fourteen bars do
// not justify a JavaScript dependency. No preserveAspectRatio="none" — that
// stretched bars and text with the card width, which is what made the old
// chart look deformed on wide screens.
func trafficChart(days []service.DailyTotal) template.HTML {
	const (
		width  = 980
		height = 230
		top    = 26 // room for value labels above bars
		bottom = 34 // date labels
		left   = 64 // y-axis labels
		right  = 12
	)
	if len(days) == 0 {
		return ""
	}

	var peak int64
	for _, d := range days {
		if d.Bytes > peak {
			peak = d.Bytes
		}
	}
	plotW := width - left - right
	plotH := height - top - bottom
	slot := plotW / len(days)
	barW := slot * 34 / 100
	if barW > 24 {
		barW = 24
	}
	if barW < 6 {
		barW = 6
	}
	base := top + plotH
	today := time.Now().UTC().Format("2006-01-02")

	var b strings.Builder
	fmt.Fprintf(&b, `<svg viewBox="0 0 %d %d" width="100%%" role="img" aria-label="每日流量" style="display:block;height:auto">`+
		`<defs><linearGradient id="aurora" x1="0" y1="0" x2="0" y2="1">`+
		`<stop offset="0%%" stop-color="#8B5CF6"/><stop offset="100%%" stop-color="#06B6D4"/>`+
		`</linearGradient></defs>`,
		width, height)

	// Gridlines at peak and half peak, labelled on the left.
	for _, frac := range []struct {
		num, den int64
	}{{1, 1}, {1, 2}} {
		if peak == 0 {
			break
		}
		y := base - int(int64(plotH)*frac.num/frac.den)
		fmt.Fprintf(&b,
			`<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="currentColor" opacity="0.14" stroke-dasharray="3 4"/>`+
				`<text x="%d" y="%d" font-size="11" fill="currentColor" opacity="0.55" text-anchor="end">%s</text>`,
			left, y, width-right, y, left-8, y+4, humanBytes(peak*frac.num/frac.den))
	}
	fmt.Fprintf(&b, `<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="currentColor" opacity="0.35"/>`,
		left, base, width-right, base)

	for i, d := range days {
		cx := left + i*slot + slot/2
		x := cx - barW/2
		h := 0
		if peak > 0 && d.Bytes > 0 {
			h = int(int64(plotH) * d.Bytes / peak)
			if h < 3 {
				h = 3
			}
		}
		isToday := d.Day.Format("2006-01-02") == today
		opacity := "0.75"
		if isToday {
			opacity = "1"
		}
		title := fmt.Sprintf("%s 合计 %s（上行 %s / 下行 %s）",
			d.Day.Format("01-02"), humanBytes(d.Bytes), humanBytes(d.Up), humanBytes(d.Down))
		if h > 0 {
			fmt.Fprintf(&b,
				`<rect x="%d" y="%d" width="%d" height="%d" rx="%d" fill="url(#aurora)" opacity="%s"><title>%s</title></rect>`,
				x, base-h, barW, h, min(7, h/2), opacity, title)
		} else {
			// Empty day: a short tick on the baseline so zero is visible,
			// not a missing bar.
			fmt.Fprintf(&b,
				`<rect x="%d" y="%d" width="%d" height="3" rx="1" fill="url(#aurora)" opacity="0.25"><title>%s</title></rect>`,
				x, base-3, barW, title)
		}
		// Value above the bar (0 for empty days).
		vy := base - h - 6
		if h == 0 {
			vy = base - 9
		}
		weight := ""
		if isToday {
			weight = ` font-weight="700"`
		}
		fmt.Fprintf(&b,
			`<text x="%d" y="%d" font-size="11" fill="currentColor" opacity="0.85" text-anchor="middle"%s>%s</text>`,
			cx, vy, weight, humanBytes(d.Bytes))
		// Date under the bar; today says so.
		label := d.Day.Format("01-02")
		if isToday {
			label = "今天"
		}
		fmt.Fprintf(&b,
			`<text x="%d" y="%d" font-size="11" fill="currentColor" opacity="0.6" text-anchor="middle"%s>%s</text>`,
			cx, base+18, weight, label)
	}

	b.WriteString(`</svg>`)
	// Only formatted numbers and dates are interpolated, so this is safe.
	return template.HTML(b.String())
}
