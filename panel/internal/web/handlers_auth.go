// handlers_auth.go - 完整替换文件
//
// 修改：postSetup / postLogin 成功后签发 CSRF token
//       postLogout 时清除 CSRF token
//
// 其他 handler 不变（GET 请求不需要 CSRF token）

package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/Zayvian/veyra-panel/internal/ratelimit"
	"github.com/Zayvian/veyra-panel/internal/service"
	"github.com/Zayvian/veyra-panel/internal/store"
)

func (s *Server) getSetup(w http.ResponseWriter, r *http.Request) {
	exists, err := s.svc.AdminExists()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if exists {
		s.redirect(w, r, "/login")
		return
	}
	// The setup form is only available within a bounded window after the
	// panel's first boot. After that, /setup is locked even if no admin
	// has been created — a hand-run binary left unattended cannot stay
	// open forever, or anyone who reaches it first takes the account.
	open, err := s.setupOpen(time.Now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !open {
		s.errorBanner(w, http.StatusForbidden,
			"setup window has expired; restart the panel with the -set-admin flag")
		return
	}
	s.page(w, r, "setup", nil)
}

func (s *Server) postSetup(w http.ResponseWriter, r *http.Request) {
	exists, err := s.svc.AdminExists()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if exists {
		s.redirect(w, r, "/login")
		return
	}
	open, err := s.setupOpen(time.Now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !open {
		s.errorBanner(w, http.StatusForbidden,
			"setup window has expired; restart the panel with the -set-admin flag")
		return
	}
	username := r.FormValue("username")
	password := r.FormValue("password")
	if password != r.FormValue("password2") {
		s.errorBanner(w, http.StatusBadRequest, "the two passwords do not match")
		return
	}
	// Claimed inside the write, not checked beforehand: two requests
	// arriving together would otherwise both pass the check above and
	// the later one would take the account.
	created, err := s.svc.CreateAdmin(username, password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !created {
		s.redirect(w, r, "/login")
		return
	}
	// Now that there is a session, hand the browser the CSRF token it
	// will need to make any state-changing request from this point on.
	// The token is bound to the username: a cookie issued here only
	// verifies for forms posted by this user.
	s.sess.issue(w, username, s.secureCookies, s.sessionGen)
	s.csrf.issue(w, username, s.secureCookies)
	s.redirect(w, r, "/")
}

func (s *Server) getLogin(w http.ResponseWriter, r *http.Request) {
	exists, err := s.svc.AdminExists()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !exists {
		s.redirect(w, r, "/setup")
		return
	}
	if _, err := s.sess.user(r, s.sessionGen); err == nil {
		s.redirect(w, r, "/")
		return
	}
	totp, err := s.svc.TOTPStatus()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.page(w, r, "login", map[string]any{"TOTP": totp.Enabled})
}

func (s *Server) postLogin(w http.ResponseWriter, r *http.Request) {
	ip := ratelimit.ClientIP(r)
	// Before the password check, not after: the check is a bcrypt, so
	// an unthrottled one is both a guessing oracle and a way to
	// spend the panel's CPU without holding any credential.
	if !s.logins.Allow(ip, time.Now()) {
		s.log.Warn("login rate limited", "remote", r.RemoteAddr)
		s.svc.Notify("login_rate_limited", ip, "面板登录被限流：来源 "+ip+" 尝试过于频繁。")
		s.errorBanner(w, http.StatusTooManyRequests, "太多次尝试，请稍候再试")
		return
	}
	username := r.FormValue("username")
	// Persisted lockout: ten consecutive failures from this address for
	// this username lock the pair for fifteen minutes, across restarts.
	// Checked before the password so a locked pair costs no bcrypt.
	if until, err := s.svc.LoginLockedUntil(ip, username, time.Now()); err != nil {
		s.log.Warn("login lockout check", "error", err)
	} else if !until.IsZero() {
		s.log.Warn("login locked out", "username", username, "remote", r.RemoteAddr, "until", until)
		s.errorBanner(w, http.StatusTooManyRequests, "失败次数太多，请 15 分钟后再试")
		return
	}
	if err := s.svc.CheckAdminLogin(username, r.FormValue("password"), r.FormValue("code"), time.Now()); err != nil {
		if errors.Is(err, service.ErrBadCredentials) {
			// One message for a wrong username, password or code: telling
			// them apart is free reconnaissance.
			s.log.Warn("failed login", "username", username, "remote", r.RemoteAddr)
			if locked, lerr := s.svc.RecordLoginFailure(ip, username, time.Now()); lerr != nil {
				s.log.Warn("record login failure", "error", lerr)
			} else if locked {
				s.log.Warn("login lockout engaged", "username", username, "remote", r.RemoteAddr)
				s.svc.Notify("login_lockout", ip,
					"面板登录已锁定 15 分钟：来源 "+ip+" 对账号 "+username+" 连续失败 10 次。")
			}
			s.errorBanner(w, http.StatusUnauthorized, "用户名、密码或验证码错误")
			return
		}
		s.fail(w, r, err)
		return
	}
	if err := s.svc.ClearLoginFailures(ip, username); err != nil {
		s.log.Warn("clear login failures", "error", err)
	}
	s.sess.issue(w, username, s.secureCookies, s.sessionGen)
	// Pair the session cookie with a CSRF cookie. They are issued
	// together because the verifier binds them: a token signed for
	// this user only verifies for this user, and there is no token
	// without a session to bind it to.
	s.csrf.issue(w, username, s.secureCookies)
	s.redirect(w, r, "/")
}

func (s *Server) postLogout(w http.ResponseWriter, r *http.Request) {
	s.sess.clear(w, s.secureCookies)
	// Drop the CSRF cookie too. A logged-out browser should not
	// still be carrying a token that the server would otherwise
	// accept (against a new, identical session) until the TTL runs
	// out.
	s.csrf.clear(w, s.secureCookies)
	// Bump the session generation so every cookie issued before this
	// logout is invalidated, whether the browser deleted it or not. A
	// copied or resurrected cookie can no longer authenticate.
	if next, err := s.bumpSessionGeneration(); err != nil {
		s.log.Warn("bump session generation", "error", err)
	} else {
		s.sessionGen = next
	}
	s.redirect(w, r, "/login")
}

func (s *Server) getDashboard(w http.ResponseWriter, r *http.Request) {
	users, err := s.svc.Users()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	nodes, err := s.svc.Nodes()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	inbounds, err := s.svc.Inbounds()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var totalTraffic int64
	active := 0
	for _, u := range users {
		totalTraffic += u.TrafficUsed
		if u.Active(nowFunc()) {
			active++
		}
	}
	history, err := s.svc.MonthTrafficHistory()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	last14, err := s.svc.TrafficHistory(14)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	last7 := last14
	if len(last14) > 7 {
		last7 = last14[len(last14)-7:]
	}
	online := s.nodes.OnlineUsers()
	nodesUp := 0
	for _, n := range nodes {
		if s.nodes.Connected(n.ID) {
			nodesUp++
		}
	}
	// Per node, because a single total answers "how much" and
	// nothing else. It cannot say which node is carrying the load,
	// which one stopped carrying any, or which one is about to need
	// a bigger plan.
	byNode, err := s.svc.NodeTraffic(dashboardDays)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows := make([]nodeTrafficRow, 0, len(nodes))
	var ledgerTotal int64
	var totals struct {
		Inbounds, Up, Down, Period int64
	}
	for _, n := range nodes {
		u := byNode[n.ID]
		total := u.Up + u.Down
		period := n.StatsUp + n.StatsDown
		ledgerTotal += total
		totals.Inbounds += int64(countInbounds(inbounds, n.ID))
		totals.Up += n.StatsUp
		totals.Down += n.StatsDown
		totals.Period += period
		rows = append(rows, nodeTrafficRow{
			Node:      n,
			Up:        u.Up,
			Down:      u.Down,
			Total:     total,
			Recent:    u.Recent,
			Period:    period,
			Connected: s.nodes.Connected(n.ID),
			Inbounds:  countInbounds(inbounds, n.ID),
			Health:    s.nodes.NodeHealth(n.ID),
			Remaining: remainingText(n),
		})
	}
	// Busiest first: the interesting node is the one at the top, and
	// with more than a handful of them alphabetical order buries it.
	sort.Slice(rows, func(i, j int) bool { return rows[i].Period > rows[j].Period })
	chartTitle := "本月流量"
	if len(history) > 0 {
		chartTitle = fmt.Sprintf("%d年%d月流量", history[0].Day.Year(), int(history[0].Day.Month()))
	}
	s.page(w, r, "dashboard", map[string]any{
		"Users":       len(users),
		"ActiveUsers": active,
		"Attention":   len(service.NeedsAttention(users, nowFunc())),
		"OnlineUsers": len(online),
		"Nodes":       len(nodes),
		"NodesUp":     nodesUp,
		"Inbounds":    len(inbounds),
		"Traffic":     totalTraffic,
		"Chart":       trafficChartBlock(chartTitle, history, last14, last7),
		"NodeTraffic": rows,
		"ChartTitle":  chartTitle,
		// The per-node ledger and the per-user totals are counted
		// separately — deleting a node drops its rows, deleting a
		// user drops theirs — so they drift apart. Showing both and
		// letting the difference be visible beats picking one and
		// being quietly wrong.
		"LedgerTotal": ledgerTotal,
		"NodeTotals":  totals,
	})
}

func remainingText(n *store.Node) string {
	if n.StatsQuotaBytes <= 0 {
		return "剩余流量 不限"
	}
	rem := n.StatsQuotaBytes - (n.StatsUp + n.StatsDown)
	if rem < 0 {
		rem = 0
	}
	return "剩余流量 " + humanBytes(rem)
}

// getDashboardNodes is the dashboard's polling endpoint: just the live
// per-node health/rate cells, so the page can refresh them in place
// instead of reloading. Nodes report health every second, so the page
// polls every second for a realtime rate.
func (s *Server) getDashboardNodes(w http.ResponseWriter, r *http.Request) {
	nodes, err := s.svc.Nodes()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type row struct {
		ID        int64   `json:"id"`
		Connected bool    `json:"connected"`
		Health    string  `json:"health"`
		Uptime    string  `json:"uptime"`
		RateUp    string  `json:"rate_up"`
		RateDown  string  `json:"rate_down"`
		CPU       float64 `json:"cpu"`
		MemPct    float64 `json:"mem_pct"`
		CPULabel  string  `json:"cpu_label"`
		MemLabel  string  `json:"mem_label"`
	}
	out := make([]row, 0, len(nodes))
	for _, n := range nodes {
		h := s.nodes.NodeHealth(n.ID)
		rw := row{ID: n.ID, Connected: s.nodes.Connected(n.ID),
			RateUp: humanRate(h.RateUp), RateDown: humanRate(h.RateDown)}
		if h.Known {
			mem := "—"
			if h.MemTotal > 0 {
				mem = fmt.Sprintf("%.0f%%", float64(h.MemUsed)/float64(h.MemTotal)*100)
			}
			rw.CPU = h.CPU
			if h.MemTotal > 0 {
				rw.MemPct = float64(h.MemUsed) / float64(h.MemTotal) * 100
			}
			rw.CPULabel = humanCPU(h.CPU)
			rw.MemLabel = mem
			if h.MemTotal > 0 {
				rw.MemLabel = fmt.Sprintf("%s · %s/%s", mem, humanBytes(h.MemUsed), humanBytes(h.MemTotal))
			}
			rw.Health = fmt.Sprintf("CPU %s · 内存 %s", humanCPU(h.CPU), mem)
			rw.Uptime = "已运行 " + humanUptime(h.Uptime) + " · " + remainingText(n)
		}
		out = append(out, rw)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(out)
}

// dashboardDays is the window for the per-node "recent" figure.
const dashboardDays = 14

type nodeTrafficRow struct {
	Node      *store.Node
	Up        int64
	Down      int64
	Total     int64
	Recent    int64
	Period    int64
	Connected bool
	Inbounds  int
	Health    service.NodeHealth
	Remaining string
}

func countInbounds(inbounds []*store.Inbound, nodeID int64) int {
	n := 0
	for _, in := range inbounds {
		if in.NodeID == nodeID {
			n++
		}
	}
	return n
}
