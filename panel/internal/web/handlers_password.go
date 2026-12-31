package web

import (
	"errors"
	"net/http"
	"time"

	"github.com/Zayvian/veyra-panel/internal/ratelimit"
	"github.com/Zayvian/veyra-panel/internal/service"
)

// The 修改管理员密码 card on the settings page.
//
// Verifying the current password is the same bcrypt a login pays, so it
// goes through the same defences: the per-address rate limiter first, then
// the persisted lockout, and a wrong current password is recorded as a
// login failure. Someone holding a stolen session cookie therefore cannot
// guess the password here any faster than at the login form, and ten wrong
// guesses lock the pair out of both.
//
// On success the session generation is bumped, which invalidates every
// session cookie issued before the change — the same mechanism logout
// uses — and this browser is immediately issued a fresh session and CSRF
// cookie under the new generation, so the operator stays signed in while
// every other browser has to sign in again with the new password.
func (s *Server) postChangePassword(w http.ResponseWriter, r *http.Request) {
	username, err := s.sess.user(r, s.sessionGen)
	if err != nil {
		s.redirect(w, r, "/login")
		return
	}
	if r.FormValue("new_password") != r.FormValue("new_password2") {
		s.errorBanner(w, http.StatusBadRequest, "两次输入的新密码不一致")
		return
	}
	ip := ratelimit.ClientIP(r)
	if !s.logins.Allow(ip, time.Now()) {
		s.log.Warn("password change rate limited", "remote", r.RemoteAddr)
		s.errorBanner(w, http.StatusTooManyRequests, "太多次尝试，请稍候再试")
		return
	}
	if until, err := s.svc.LoginLockedUntil(ip, username, time.Now()); err != nil {
		s.log.Warn("login lockout check", "error", err)
	} else if !until.IsZero() {
		s.log.Warn("password change locked out", "username", username, "remote", r.RemoteAddr, "until", until)
		s.errorBanner(w, http.StatusTooManyRequests, "失败次数太多，请 15 分钟后再试")
		return
	}
	err = s.svc.ChangeAdminPassword(r.FormValue("current_password"), r.FormValue("new_password"))
	if err != nil {
		if errors.Is(err, service.ErrBadCredentials) {
			s.log.Warn("failed password change: wrong current password", "username", username, "remote", r.RemoteAddr)
			if locked, lerr := s.svc.RecordLoginFailure(ip, username, time.Now()); lerr != nil {
				s.log.Warn("record login failure", "error", lerr)
			} else if locked {
				s.log.Warn("login lockout engaged", "username", username, "remote", r.RemoteAddr)
				s.svc.Notify("login_lockout", ip,
					"面板登录已锁定 15 分钟：来源 "+ip+" 对账号 "+username+" 连续失败 10 次。")
			}
			s.errorBanner(w, http.StatusUnauthorized, "当前密码不正确")
			return
		}
		s.fail(w, r, err)
		return
	}
	if err := s.svc.ClearLoginFailures(ip, username); err != nil {
		s.log.Warn("clear login failures", "error", err)
	}
	// Invalidate every session issued before the change, then re-issue
	// this browser's under the new generation. If the bump fails the
	// password is already changed, so report success anyway and log it:
	// telling the operator it failed would invite a retry with the old
	// current password, which no longer verifies.
	if next, err := s.bumpSessionGeneration(); err != nil {
		s.log.Warn("bump session generation after password change", "error", err)
	} else {
		s.sessionGen = next
		s.sess.issue(w, username, s.secureCookies, s.sessionGen)
		s.csrf.issue(w, username, s.secureCookies)
	}
	s.svc.Notify("admin_password_changed", ip, "面板管理员密码已修改，来源 "+ip+"。其他已登录的浏览器需要用新密码重新登录。")
	s.renderSettingsWith(w, r, "管理员密码已修改，其他浏览器需要用新密码重新登录", nil)
}
