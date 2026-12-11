package middleware

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"net/http"
	"time"
)

type Fingerprint struct {
	IP        string
	UserAgent string
	Language  string
	Hash      string
}

type FingerprintStore interface {
	StoreFingerprint(ctx context.Context, sessionToken string, data interface{}, ttl time.Duration) error
}

func ExtractAndStoreFingerprint(r *http.Request, store FingerprintStore) (Fingerprint, string, error) {
	// 1. fingerprint 추출
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	ua := r.Header.Get("User-Agent")
	lang := r.Header.Get("Accept-Language")

	raw := ip + ua + lang
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))

	fp := Fingerprint{
		IP:        ip,
		UserAgent: ua,
		Language:  lang,
		Hash:      hash,
	}

	// 2. session_token 발급 (session_token.go에서 호출)
	sessionToken, err := generateSessionToken()
	if err != nil {
		return fp, "", err
	}

	// 3. Redis에 임시 저장 (TTL 60초)
	ctx := context.Background()
	err = store.StoreFingerprint(ctx, sessionToken, fp, 60*time.Second)
	// 저장에 실패해도 토큰은 돌려준다. 분석 요청이 와야 Fail-Open으로 허용할 수 있다.
	return fp, sessionToken, err
}
