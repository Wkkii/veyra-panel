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
// Server-rendered rather than drawn by a charting library: a month of bars
// does not justify a JavaScript dependency. No preserveAspectRatio="none" — that
// stretched bars and text with the card width, which is what made the old
// chart look deformed on wide screens.
func trafficChart(days []service.DailyTotal) template.HTML {
	const (
		height = 230
		top    = 26 // room for value labels above bars
		bottom = 34 // date labels
		left   = 64 // y-axis labels
		right  = 12
	)
	if len(days) == 0 {
		return ""
	}
	// A calendar month has up to 31 bars; widening the viewBox keeps each
	// slot (and the labels in it) from crowding, at the cost of slightly
	// smaller text once scaled to the card.
	width := 980
	dense := len(days) > 14
	if dense {
		width = left + right + len(days)*36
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
	today := time.Now().In(time.Local).Format("2006-01-02")

	var b strings.Builder
	fmt.Fprintf(&b, `<svg viewBox="0 0 %d %d" width="100%%" role="img" aria-label="每日流量" style="display:block;height:auto">`+
		`<defs><linearGradient id="aurora" x1="0" y1="0" x2="0" y2="1">`+
		`<stop offset="0%%" stop-color="#819FA7"/><stop offset="100%%" stop-color="#2A363A"/>`+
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
		dayStr := d.Day.Format("2006-01-02")
		isToday := dayStr == today
		isFuture := dayStr > today
		opacity := "0.75"
		if isToday {
			opacity = "1"
		}
		title := fmt.Sprintf("%s 合计 %s（上行 %s / 下行 %s）",
			d.Day.Format("01-02"), humanBytes(d.Bytes), humanBytes(d.Up), humanBytes(d.Down))
		if h > 0 {
			fmt.Fprintf(&b,
				`<rect x="%d" y="%d" width="%d" height="%d" fill="url(#aurora)" opacity="%s"><title>%s</title></rect>`,
				x, base-h, barW, h, opacity, title)
		} else {
			// Empty day: a short tick on the baseline so zero is visible,
			// not a missing bar. Future days of the month are fainter
			// still — they have not happened, they are not outages.
			tickOpacity := "0.25"
			if isFuture {
				tickOpacity = "0.1"
			}
			fmt.Fprintf(&b,
				`<rect x="%d" y="%d" width="%d" height="3" fill="url(#aurora)" opacity="%s"><title>%s</title></rect>`,
				x, base-3, barW, tickOpacity, title)
		}
		weight := ""
		if isToday {
			weight = ` font-weight="700"`
		}
		// Value above the bar (0 for empty days, nothing for future days).
		// Dense (month) charts use compact units so neighbouring labels
		// do not collide.
		if !isFuture {
			vy := base - h - 6
			if h == 0 {
				vy = base - 9
			}
			value := humanBytes(d.Bytes)
			if dense {
				value = compactBytes(d.Bytes)
			}
			fmt.Fprintf(&b,
				`<text x="%d" y="%d" font-size="11" fill="currentColor" opacity="0.85" text-anchor="middle"%s>%s</text>`,
				cx, vy, weight, value)
		}
		// Date under the bar; today says so. Dense charts label by day of
		// month only — the title already names the month.
		label := d.Day.Format("01-02")
		labelOpacity := "0.6"
		if dense {
			label = d.Day.Format("2")
		} else if isToday {
			label = "今天"
		}
		if isFuture {
			labelOpacity = "0.3"
		}
		fmt.Fprintf(&b,
			`<text x="%d" y="%d" font-size="11" fill="currentColor" opacity="%s" text-anchor="middle"%s>%s</text>`,
			cx, base+18, labelOpacity, weight, label)
	}

	b.WriteString(`</svg>`)
	// Only formatted numbers and dates are interpolated, so this is safe.
	return template.HTML(b.String())
}

// compactBytes is humanBytes without the unit suffix spelled out, for
// labels that have to fit a month chart's narrow slots: 8.8G, 31K, 0.
func compactBytes(n int64) string {
	s := humanBytes(n)
	s = strings.Replace(s, "iB", "", 1)
	s = strings.Replace(s, " B", "", 1)
	return strings.Replace(s, " ", "", 1)
}
