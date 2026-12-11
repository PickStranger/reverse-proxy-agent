package config

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	TargetURL               string
	RedisAddr               string
	Port                    string
	TLSDomain               string // 설정하면 이 도메인의 HTTPS를 켠다
	TLSCertDir              string // 발급받은 인증서를 보관할 폴더
	InternalAPIKey          string // SDK가 /internal/analyze 호출 시 보내는 공유 키
	BlockThreshold          float64
	BlacklistTTL            time.Duration // int → time.Duration으로 변경
	WhitelistIPs            map[string]bool
	AITimeout               time.Duration
	CircuitBreakerThreshold int           // 연속 실패 N회 시 회로 open
	CircuitBreakerCooldown  time.Duration // open 상태 유지 시간

	// ─── AI gRPC 연동 ───────────────────────────────
	UseMockAI  bool   // true면 Mock, false면 실제 gRPC 서버 호출
	AIGrpcAddr string // AI 이상탐지 gRPC 서버 주소 (host:port)
	GeoIPDB    string // 국가 판별용 .mmdb 경로 (비어 있으면 국가 기반 탐지 꺼짐)
	AIGrpcTLS  bool   // AI gRPC 연결에 TLS 사용 여부

	// ─── 서비스앱(백엔드) HTTPS 연동 ─────────────────
	TargetInsecureSkipVerify bool   // self-signed 인증서 등 TLS 검증 skip
	SessionCookie            string // 백엔드의 세션 쿠키 이름 (비어 있으면 세션 탈취 탐지 꺼짐)
	PreserveHostHeader       bool   // true면 원본 Host 유지, false면 타깃 Host로 재작성
}

func Load() *Config {
	if err := godotenv.Load(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		// err에는 .env 내용(비밀값)이 포함될 수 있어 출력하지 않는다.
		log.Print("경고: .env 파싱 실패, 파일의 모든 설정이 무시됨 (모든 줄이 KEY=값 형식인지 확인)")
	}

	whitelistRaw := strings.Split(getEnv("WHITELIST_IPS", ""), ",")
	whitelist := make(map[string]bool)
	for _, ip := range whitelistRaw {
		trimmed := strings.TrimSpace(ip)
		if trimmed != "" {
			whitelist[trimmed] = true
		}
	}

	blockThreshold, _ := strconv.ParseFloat(getEnv("BLOCK_THRESHOLD", "0.8"), 64)
	blacklistTTL, _ := strconv.Atoi(getEnv("BLACKLIST_TTL", "3600"))

	// AI_TIMEOUT은 "5s", "500ms" 같은 Go duration 문자열을 받는다.
	// 기존 strconv.Atoi는 순수 숫자만 파싱 가능해 "5s" 입력 시 에러가 무시되고
	// 항상 0으로 떨어지는 버그가 있었음 → time.ParseDuration으로 교체.
	aiTimeout, err := time.ParseDuration(getEnv("AI_TIMEOUT", "5s"))
	if err != nil {
		aiTimeout = 5 * time.Second
	}

	cbThreshold, _ := strconv.Atoi(getEnv("CIRCUIT_BREAKER_THRESHOLD", "5"))
	if cbThreshold <= 0 {
		cbThreshold = 5
	}
	cbCooldown, err := time.ParseDuration(getEnv("CIRCUIT_BREAKER_COOLDOWN", "30s"))
	if err != nil {
		cbCooldown = 30 * time.Second
	}

	return &Config{
		TargetURL:               getEnv("TARGET_URL", "http://localhost:8080"),
		RedisAddr:               getEnv("REDIS_ADDR", "localhost:6379"),
		Port:                    getEnv("PORT", "9000"),
		TLSDomain:               getEnv("TLS_DOMAIN", ""),
		TLSCertDir:              getEnv("TLS_CERT_DIR", "/certs"),
		InternalAPIKey:          getEnv("INTERNAL_API_KEY", ""),
		BlockThreshold:          blockThreshold,
		BlacklistTTL:            time.Duration(blacklistTTL) * time.Second, // 변환
		WhitelistIPs:            whitelist,
		AITimeout:               aiTimeout,
		CircuitBreakerThreshold: cbThreshold,
		CircuitBreakerCooldown:  cbCooldown,

		UseMockAI:  getEnvBool("USE_MOCK_AI", false),
		AIGrpcAddr: getEnv("AI_GRPC_ADDR", "localhost:50051"),
		GeoIPDB:    getEnv("GEOIP_DB", ""),
		AIGrpcTLS:  getEnvBool("AI_GRPC_TLS", false),

		TargetInsecureSkipVerify: getEnvBool("TARGET_INSECURE_SKIP_VERIFY", false),
		SessionCookie:            getEnv("SESSION_COOKIE", ""),
		PreserveHostHeader:       getEnvBool("PRESERVE_HOST_HEADER", false),
	}
}

func getEnv(key, defaultVal string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultVal
}

// "true"/"1"/"yes"/"on" → true (대소문자 무시)
func getEnvBool(key string, defaultVal bool) bool {
	val := os.Getenv(key)
	if val == "" {
		return defaultVal
	}
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	default:
		return defaultVal
	}
}
