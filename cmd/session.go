package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/PickStranger/reverse-proxy-agent/internal/metrics"
	"github.com/PickStranger/reverse-proxy-agent/internal/middleware"
	redisclient "github.com/PickStranger/reverse-proxy-agent/internal/redis"
)

//go:embed session.html
var sessionPage []byte

// shortcut: 마지막 요청 뒤 24시간까지 기억한다. 백엔드의 세션이 이보다 오래가면 늘려야 한다.
const sessionTTL = 24 * time.Hour

// 훔친 것으로 판단해 더는 쓸 수 없게 한 세션의 표시
const revoked = "revoked"

type sessionStore interface {
	middleware.FingerprintStore
	GetFingerprint(ctx context.Context, key string, dest interface{}) error
	ExtendFingerprint(ctx context.Context, key string, ttl time.Duration) error
}

// sessionGuard는 세션 쿠키를 발급받은 기기와 국가를 기억해, 훔친 쿠키를 다른 곳에서 쓰지 못하게 한다.
type sessionGuard struct {
	store   sessionStore
	cookie  string // 백엔드의 세션 쿠키 이름. 비어 있으면 검사하지 않는다.
	country func(ip string) string
}

// 세션 ID 자체를 저장하면 Redis가 유출됐을 때 그대로 쓸 수 있으므로 해시만 저장한다.
func sessionKey(id string) string { return fmt.Sprintf("session:%x", sha256.Sum256([]byte(id))) }

// bind는 백엔드가 세션 쿠키를 발급하면 요청한 기기를 기억한다(ReverseProxy.ModifyResponse).
func (g *sessionGuard) bind(resp *http.Response) error {
	if g.cookie == "" {
		return nil
	}
	for _, c := range resp.Cookies() {
		if c.Name == g.cookie && c.Value != "" && c.MaxAge >= 0 {
			if err := g.store.StoreFingerprint(resp.Request.Context(), sessionKey(c.Value), middleware.NewFingerprint(resp.Request), sessionTTL); err != nil {
				log.Printf("세션 기기 저장 실패: %v", err)
			}
		}
	}
	return nil
}

// allow는 요청을 백엔드로 보내도 되면 true를 반환한다. 안 되면 직접 응답한다.
func (g *sessionGuard) allow(w http.ResponseWriter, r *http.Request, fp middleware.Fingerprint) bool {
	if g.cookie == "" {
		return true
	}
	// 백엔드가 쿠키를 다르게 해석해 검사를 피하지 못하도록, rev가 읽은 쿠키만 전달한다.
	cookies := r.Cookies()
	r.Header.Del("Cookie")
	id, count := "", 0
	for _, c := range cookies {
		r.AddCookie(c)
		if c.Name == g.cookie {
			id, count = c.Value, count+1
		}
	}
	if count > 1 {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return false
	}
	if id == "" {
		return true
	}

	var owner middleware.Fingerprint
	if err := g.store.GetFingerprint(r.Context(), sessionKey(id), &owner); err != nil {
		if !errors.Is(err, redisclient.ErrFingerprintNotFound) {
			log.Printf("세션 기기 조회 실패: %v", err)
		}
		return true
	}
	isPage := strings.Contains(r.Header.Get("Accept"), "text/html")
	if owner.Hash != revoked {
		// IP만 바뀌는 일은 흔하므로(와이파이에서 LTE로 이동) 국가만 비교한다.
		from, now := g.country(owner.IP), g.country(fp.IP)
		newCountry := from != "" && now != "" && from != now
		if owner.UserAgent == fp.UserAgent && !newCountry {
			// 다시 저장하면, 같은 순간에 끊긴 세션이 되살아날 수 있어 시간만 늘린다.
			if err := g.store.ExtendFingerprint(r.Context(), sessionKey(id), sessionTTL); err != nil {
				log.Printf("세션 기억 시간 연장 실패: %v", err)
			}
			return true
		}
		metrics.SessionHijackTotal.Inc()
		log.Printf("세션 탈취 의심: 다른 기기=%v 다른 국가=%v", owner.UserAgent != fp.UserAgent, newCountry)
		// 브라우저가 아이콘 등을 받을 때는 다른 User-Agent를 쓰기도 하므로 로그인을 끊지 않는다.
		if isPage {
			owner.Hash = revoked
			if err := g.store.StoreFingerprint(context.WithoutCancel(r.Context()), sessionKey(id), owner, sessionTTL); err != nil {
				log.Printf("세션 끊기 실패: %v", err)
			}
		}
	}
	if !isPage {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return false
	}
	http.SetCookie(w, &http.Cookie{Name: g.cookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: r.TLS != nil})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	w.Write(sessionPage)
	return false
}
