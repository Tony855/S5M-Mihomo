package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type ctxKey string

const userKey ctxKey = "user"

type loginAttempt struct {
	windowStart time.Time
	failures    int
	blockedTill time.Time
}

var loginAttempts = struct {
	sync.Mutex
	byIP map[string]loginAttempt
}{byIP: make(map[string]loginAttempt)}

func parseTrustedProxyCIDRs(raw string) ([]netip.Prefix, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var prefixes []netip.Prefix
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(item)
		if err != nil {
			return nil, fmt.Errorf("invalid trusted proxy CIDR %q: %w", item, err)
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

func remoteIP(remoteAddr string) (netip.Addr, string) {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = strings.TrimSpace(remoteAddr)
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		if remoteAddr == "" {
			return netip.Addr{}, "unknown"
		}
		return netip.Addr{}, remoteAddr
	}
	ip = ip.Unmap()
	return ip, ip.String()
}

func isTrustedProxy(ip netip.Addr, trusted []netip.Prefix) bool {
	for _, prefix := range trusted {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// loginIP only honors X-Forwarded-For when the immediate TCP peer belongs to
// an explicitly configured trusted proxy CIDR. It walks the chain from right
// to left so untrusted client-supplied values cannot override the real peer.
func ValidateTrustedProxyCIDRs(raw string) error {
	_, err := parseTrustedProxyCIDRs(raw)
	return err
}

func loginIP(r *http.Request, rawTrusted string) string {
	peer, peerText := remoteIP(r.RemoteAddr)
	trusted, err := parseTrustedProxyCIDRs(rawTrusted)
	if err != nil || !peer.IsValid() || !isTrustedProxy(peer, trusted) {
		return peerText
	}
	header := strings.TrimSpace(r.Header.Get("X-Forwarded-For"))
	if header == "" {
		return peerText
	}
	parts := strings.Split(header, ",")
	chain := make([]netip.Addr, 0, len(parts)+1)
	for _, part := range parts {
		ip, err := netip.ParseAddr(strings.TrimSpace(part))
		if err != nil {
			return peerText
		}
		chain = append(chain, ip.Unmap())
	}
	chain = append(chain, peer)
	for i := len(chain) - 1; i >= 0; i-- {
		if isTrustedProxy(chain[i], trusted) {
			continue
		}
		return chain[i].String()
	}
	return chain[0].String()
}

func loginAllowed(ip string, now time.Time) bool {
	loginAttempts.Lock()
	defer loginAttempts.Unlock()
	attempt, ok := loginAttempts.byIP[ip]
	if !ok {
		return true
	}
	if now.Before(attempt.blockedTill) {
		return false
	}
	if now.Sub(attempt.windowStart) >= 10*time.Minute || now.Before(attempt.windowStart) {
		delete(loginAttempts.byIP, ip)
	}
	return true
}

func recordLoginFailure(ip string, now time.Time) {
	loginAttempts.Lock()
	defer loginAttempts.Unlock()
	attempt := loginAttempts.byIP[ip]
	if attempt.windowStart.IsZero() || now.Sub(attempt.windowStart) >= 10*time.Minute || now.Before(attempt.windowStart) {
		attempt = loginAttempt{windowStart: now}
	}
	attempt.failures++
	if attempt.failures >= 5 {
		attempt.blockedTill = now.Add(10 * time.Minute)
	}
	if _, exists := loginAttempts.byIP[ip]; !exists && len(loginAttempts.byIP) >= 4096 {
		oldestKey := ""
		var oldest time.Time
		for key, value := range loginAttempts.byIP {
			if oldestKey == "" || value.windowStart.Before(oldest) {
				oldestKey, oldest = key, value.windowStart
			}
		}
		if oldestKey != "" {
			delete(loginAttempts.byIP, oldestKey)
		}
	}
	loginAttempts.byIP[ip] = attempt
}

func clearLoginFailures(ip string) {
	loginAttempts.Lock()
	delete(loginAttempts.byIP, ip)
	loginAttempts.Unlock()
}

func passwordFingerprint(hash string) string {
	sum := sha256.Sum256([]byte(hash))
	return hex.EncodeToString(sum[:])
}

func (a *App) signToken(u *User) (string, error) {
	claims := jwt.MapClaims{
		"sub":  u.ID,
		"usr":  u.Username,
		"role": u.Role,
		"pwdv": passwordFingerprint(u.PasswordHash),
		"exp":  time.Now().Add(12 * time.Hour).Unix(),
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(a.jwtKey)
}

func (a *App) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		if !strings.HasPrefix(h, "Bearer ") {
			writeErr(w, http.StatusUnauthorized, "未登录")
			return
		}

		t, err := jwt.Parse(strings.TrimPrefix(h, "Bearer "), func(t *jwt.Token) (any, error) {
			return a.jwtKey, nil
		}, jwt.WithValidMethods([]string{"HS256"}))
		if err != nil || t == nil || !t.Valid {
			writeErr(w, http.StatusUnauthorized, "登录已失效，请重新登录")
			return
		}

		claims, ok := t.Claims.(jwt.MapClaims)
		if !ok {
			writeErr(w, http.StatusUnauthorized, "登录凭证无效")
			return
		}

		username, ok := claims["usr"].(string)
		if !ok || strings.TrimSpace(username) == "" {
			writeErr(w, http.StatusUnauthorized, "登录凭证缺少用户信息")
			return
		}

		// 每次请求都读取数据库中的当前账号状态和角色。
		u, err := a.store.UserByUsername(username)
		if err != nil || u == nil || !u.Enabled {
			writeErr(w, http.StatusUnauthorized, "账号不存在或已禁用，请重新登录")
			return
		}
		pwdv, _ := claims["pwdv"].(string)
		if pwdv == "" || pwdv != passwordFingerprint(u.PasswordHash) {
			writeErr(w, http.StatusUnauthorized, "密码已变更，请重新登录")
			return
		}
		if strings.ToLower(strings.TrimSpace(u.Role)) != "admin" {
			writeErr(w, http.StatusForbidden, "当前账号没有管理员权限")
			return
		}

		ctx := context.WithValue(r.Context(), userKey, u)
		next(w, r.WithContext(ctx))
	}
}

func currentUser(r *http.Request) *User {
	if u, ok := r.Context().Value(userKey).(*User); ok {
		return u
	}
	return nil
}
