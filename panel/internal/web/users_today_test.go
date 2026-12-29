package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Zayvian/veyra-panel/internal/service"
)

// The users table carries a 今日 column: today's raw up+down, bucketed by
// the panel time zone's calendar day, and zero for a user with none.
func TestUsersPageTodayTraffic(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	old := time.Local
	time.Local = loc
	defer func() { time.Local = old }()

	// 2026-12-28 23:57 in Shanghai is still the 28th there, whatever UTC says.
	late := time.Date(2026, 12, 28, 23, 57, 0, 0, loc)
	early := time.Date(2026, 12, 29, 0, 1, 0, 0, loc)
	if service.DayOrdinal(early)-service.DayOrdinal(late) != 1 {
		t.Fatal("day bucket does not roll at Shanghai midnight")
	}

	svc, c := newAdminClient(t)
	alice, err := svc.CreateUser(service.NewUser{Name: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateUser(service.NewUser{Name: "bob"}); err != nil {
		t.Fatal(err)
	}
	node, _, err := svc.CreateNode("hk", "example.com", "HK")
	if err != nil {
		t.Fatal(err)
	}
	today := service.DayOrdinal(time.Now())
	if _, err := svc.Store().AddTraffic(node.ID, today,
		map[int64][2]int64{alice.ID: {1024, 2048}}); err != nil {
		t.Fatal(err)
	}
	// Yesterday's traffic must not leak into the column.
	if _, err := svc.Store().AddTraffic(node.ID, today-1,
		map[int64][2]int64{alice.ID: {1 << 30, 0}}); err != nil {
		t.Fatal(err)
	}

	body := c.do(http.MethodGet, "/users", nil).Body.String()
	if !strings.Contains(body, "今日") {
		t.Fatal("今日 column missing")
	}
	if !strings.Contains(body, `>累计</th>`) {
		t.Fatal("累计 column missing")
	}
	if !strings.Contains(body, `data-label="今日">3.0 KiB<`) {
		t.Fatalf("alice today traffic wrong: %s", body)
	}
	if !strings.Contains(body, `data-label="今日">0 B<`) {
		t.Fatal("bob today traffic should read 0 B")
	}
}
