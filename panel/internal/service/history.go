package service

import (
	"time"

	"github.com/Zayvian/veyra-panel/internal/store"
)

// DailyTotal is one day of traffic across every user and node.
type DailyTotal struct {
	Day   time.Time
	Bytes int64
	Up    int64
	Down  int64
}

// TrafficHistory returns the last n days, oldest first, with empty days filled
// in.
//
// The gaps matter: a chart drawn straight from the rows would silently close up
// a day with no traffic, turning an outage into a flat line between its
// neighbours rather than a visible hole.
func (s *Service) TrafficHistory(days int) ([]DailyTotal, error) {
	if days < 1 {
		days = 14
	}
	rows, err := s.st.TotalTrafficByDay(days)
	if err != nil {
		return nil, err
	}
	byDay := make(map[int64]DailyTotal, len(rows))
	for _, r := range rows {
		byDay[r.Day] = DailyTotal{Bytes: r.Up + r.Down, Up: r.Up, Down: r.Down}
	}

	today := DayOrdinal(time.Now())
	out := make([]DailyTotal, 0, days)
	for d := today - int64(days) + 1; d <= today; d++ {
		dt := byDay[d]
		dt.Day = time.Unix(d*86400, 0).UTC()
		out = append(out, dt)
	}
	return out, nil
}

// MonthTrafficHistory returns every day of the current calendar month
// (panel time zone), oldest first, empty and future days filled in. A
// calendar month rather than a rolling window: the chart's bars then sit
// at a fixed density and line up with the month people bill and renew by.
func (s *Service) MonthTrafficHistory() ([]DailyTotal, error) {
	now := time.Now().In(time.Local)
	y, m, _ := now.Date()
	daysInMonth := time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
	// One extra day of lookback covers the store query's UTC day boundary
	// sitting behind the local date early in the morning.
	rows, err := s.st.TotalTrafficByDay(daysInMonth + 1)
	if err != nil {
		return nil, err
	}
	byDay := make(map[int64]DailyTotal, len(rows))
	for _, r := range rows {
		byDay[r.Day] = DailyTotal{Bytes: r.Up + r.Down, Up: r.Up, Down: r.Down}
	}
	first := DayOrdinal(time.Date(y, m, 1, 0, 0, 0, 0, time.Local))
	out := make([]DailyTotal, 0, daysInMonth)
	for i := 0; i < daysInMonth; i++ {
		d := first + int64(i)
		dt := byDay[d]
		dt.Day = time.Unix(d*86400, 0).UTC()
		out = append(out, dt)
	}
	return out, nil
}

// UserTrafficHistory is the same for one user.
// NodeTraffic is what each node has carried: all time, and over the last days.
func (s *Service) NodeTraffic(days int) (map[int64]store.NodeUsage, error) {
	return s.st.TrafficByNode(days)
}

func (s *Service) UserTrafficHistory(userID int64, days int) ([]store.DailyUsage, error) {
	return s.st.UserTrafficHistory(userID, days)
}
