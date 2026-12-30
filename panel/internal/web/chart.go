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
	return trafficChartID(days, "m")
}

func trafficChartID(days []service.DailyTotal, id string) template.HTML {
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
		`<defs><linearGradient id="bar-%s" x1="0" y1="0" x2="0" y2="1">`+
		`<stop offset="0%%" stop-color="#e4e4e7"/><stop offset="100%%" stop-color="#a1a1aa" stop-opacity="0.18"/>`+
		`</linearGradient><linearGradient id="peak-%s" x1="0" y1="0" x2="0" y2="1">`+
		`<stop offset="0%%" stop-color="#fcd34d"/><stop offset="100%%" stop-color="#d97706" stop-opacity="0.22"/>`+
		`</linearGradient></defs>`,
		width, height, id, id)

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
		isPeak := peak > 0 && d.Bytes == peak
		opacity := "0.75"
		if isToday || isPeak {
			opacity = "1"
		}
		fill := "url(#bar-" + id + ")"
		if isPeak {
			fill = "url(#peak-" + id + ")"
		}
		title := fmt.Sprintf("%s 合计 %s（上行 %s / 下行 %s）",
			d.Day.Format("01-02"), humanBytes(d.Bytes), humanBytes(d.Up), humanBytes(d.Down))
		if h > 0 {
			extra := ""
			if isPeak {
				extra += ` style="filter:drop-shadow(0 0 8px rgba(252,211,77,.45))"`
			}
			if isToday {
				extra += ` stroke="#e4e4e7" stroke-width="1"`
			}
			// 2px top corners only (border-radius:2px 2px 0 0 in Duo's
			// CSS): an SVG rect rx would round the baseline corners too,
			// so draw the bar as a path.
			r := 2
			if h < r {
				r = h
			}
			if barW/2 < r {
				r = barW / 2
			}
			y := base - h
			fmt.Fprintf(&b,
				`<path class="chart-bar" data-tip="%s" d="M%d %d L%d %d Q%d %d %d %d L%d %d Q%d %d %d %d L%d %d Z" fill="%s" opacity="%s"%s><title>%s</title></path>`,
				title, x, base, x, y+r, x, y, x+r, y, x+barW-r, y, x+barW, y, x+barW, y+r, x+barW, base, fill, opacity, extra, title)
		} else {
			// Empty day: a short tick on the baseline so zero is visible,
			// not a missing bar. Future days of the month are fainter
			// still — they have not happened, they are not outages.
			tickOpacity := "0.25"
			if isFuture {
				tickOpacity = "0.1"
			}
			fmt.Fprintf(&b,
				`<rect x="%d" y="%d" width="%d" height="3" fill="#232730" opacity="%s"><title>%s</title></rect>`,
				x, base-3, barW, tickOpacity, title)
		}
		weight := ""
		if isToday {
			weight = ` font-weight="700"`
		}
		// Value above the bar (0 for empty days, nothing for future days).
		// Dense (month) charts use compact units so neighbouring labels
		// do not collide.
		if !isFuture && d.Bytes > 0 {
			vy := base - h - 6
			value := humanBytes(d.Bytes)
			if dense {
				value = compactBytes(d.Bytes)
			}
			vfill, vop, vw := "#e4e4e7", "0.85", weight
			if isPeak {
				vfill, vop, vw = "#fcd34d", "1", ` font-weight="700"`
			}
			fmt.Fprintf(&b,
				`<text x="%d" y="%d" font-size="11" fill="%s" opacity="%s" text-anchor="middle"%s>%s</text>`,
				cx, vy, vfill, vop, vw, value)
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
		if isToday {
			labelOpacity = "1"
		}
		fmt.Fprintf(&b,
			`<text x="%d" y="%d" font-size="11" fill="currentColor" opacity="%s" text-anchor="middle"%s>%s</text>`,
			cx, base+18, labelOpacity, weight, label)
	}

	b.WriteString(`</svg>`)
	// Only formatted numbers and dates are interpolated, so this is safe.
	return template.HTML(b.String())
}

// trafficChartBlock is the dashboard chart card content: title, big total
// with a cumulative pill, a 近7天/近14天/本月 toggle and an amber peak pill,
// per Duo's design. All three views are server-rendered; the toggle only
// shows/hides panels and swaps the total/peak text, so no extra request.
func trafficChartBlock(title string, month, last14, last7 []service.DailyTotal) template.HTML {
	type view struct {
		key, label, cum string
		days            []service.DailyTotal
	}
	views := []view{
		{"7", "近 7 天", "近7天累计", last7},
		{"14", "近 14 天", "近14天累计", last14},
		{"m", "本月", "本月累计", month},
	}
	sumPeak := func(days []service.DailyTotal) (int64, int64) {
		var sum, peak int64
		for _, d := range days {
			sum += d.Bytes
			if d.Bytes > peak {
				peak = d.Bytes
			}
		}
		return sum, peak
	}
	var b strings.Builder
	b.WriteString(`<div class="chart-block">`)
	// Header row: title/total left, toggle + peak pill right.
	b.WriteString(`<div class="chart-head"><div>`)
	fmt.Fprintf(&b, `<div class="k">%s</div>`, template.HTMLEscapeString(title))
	mSum, mPeak := sumPeak(month)
	fmt.Fprintf(&b, `<div class="chart-total-row"><span class="chart-total" data-chart-total>%s</span>`+
		`<span class="chart-cum" data-chart-cum>本月累计</span></div></div>`, humanBytes(mSum))
	b.WriteString(`<div class="chart-head-right"><div class="chart-toggle" role="tablist">`)
	for _, v := range views {
		sum, peak := sumPeak(v.days)
		on := ""
		if v.key == "m" {
			on = ` class="on"`
		}
		fmt.Fprintf(&b, `<button type="button"%s data-chart-view="%s" data-total="%s" data-cum="%s" data-peak="%s">%s</button>`,
			on, v.key, humanBytes(sum), v.cum, humanBytes(peak), v.label)
	}
	b.WriteString(`</div>`)
	fmt.Fprintf(&b, `<span class="chart-peak"><span class="chart-peak-dot"></span>峰值 <span data-chart-peak>%s</span></span>`,
		humanBytes(mPeak))
	b.WriteString(`</div></div>`)
	for _, v := range views {
		hidden := ""
		if v.key != "m" {
			hidden = " hidden"
		}
		fmt.Fprintf(&b, `<div class="chart-wrap" data-chart-panel="%s"%s>%s</div>`,
			v.key, hidden, trafficChartID(v.days, v.key))
	}
	b.WriteString(`<div class="chart-tip" hidden></div>`)
	b.WriteString(`<script>(function(){var root=document.currentScript.closest('.chart-block');if(!root)return;` +
		`var tip=root.querySelector('.chart-tip');` +
		`root.querySelectorAll('[data-chart-view]').forEach(function(btn){btn.addEventListener('click',function(){` +
		`root.querySelectorAll('[data-chart-view]').forEach(function(x){x.classList.toggle('on',x===btn)});` +
		`root.querySelectorAll('[data-chart-panel]').forEach(function(p){p.hidden=p.dataset.chartPanel!==btn.dataset.chartView});` +
		`root.querySelector('[data-chart-total]').textContent=btn.dataset.total;` +
		`root.querySelector('[data-chart-cum]').textContent=btn.dataset.cum;` +
		`root.querySelector('[data-chart-peak]').textContent=btn.dataset.peak;tip.hidden=true;root.querySelectorAll('.chart-wrap').forEach(function(w){w.scrollLeft=w.scrollWidth});});});` +
		`root.addEventListener('mousemove',function(e){var bar=e.target.closest('.chart-bar');` +
		`if(!bar){tip.hidden=true;return}tip.textContent=bar.dataset.tip;tip.hidden=false;` +
		`var r=root.getBoundingClientRect();var x=e.clientX-r.left+12,y=e.clientY-r.top-30;` +
		`x=Math.max(0,Math.min(x,r.width-tip.offsetWidth));y=Math.max(0,y);` +
		`tip.style.left=x+'px';tip.style.top=y+'px';});` +
		`root.addEventListener('mouseleave',function(){tip.hidden=true});` +
		`root.querySelectorAll('.chart-wrap').forEach(function(w){w.scrollLeft=w.scrollWidth});})();</script>`)
	b.WriteString(`</div>`)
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
