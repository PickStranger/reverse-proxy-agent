package config

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"
)

// load는 임시 폴더에서 Load를 실행하고 로그를 돌려준다.
func load(t *testing.T, dotenv string) (*Config, string) {
	t.Helper()
	t.Chdir(t.TempDir())
	if dotenv != "" {
		if err := os.WriteFile(".env", []byte(dotenv), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return Load(), buf.String()
}

func TestLoadWarnsOnBrokenEnv(t *testing.T) {
	_, out := load(t, "WHITELIST_IPS\nSECRET=abc\n")
	if !strings.Contains(out, ".env 파싱 실패") {
		t.Errorf("경고가 없음: %q", out)
	}
	if strings.Contains(out, "abc") {
		t.Errorf(".env 내용이 로그에 노출됨: %q", out)
	}
}

func TestLoadMissingEnvIsSilent(t *testing.T) {
	if _, out := load(t, ""); out != "" {
		t.Errorf("예상하지 못한 로그: %q", out)
	}
}

func TestLoadNonPositiveBreakerThreshold(t *testing.T) {
	t.Setenv("CIRCUIT_BREAKER_THRESHOLD", "abc")
	if cfg, _ := load(t, ""); cfg.CircuitBreakerThreshold != 5 {
		t.Errorf("threshold = %d, want 5", cfg.CircuitBreakerThreshold)
	}
}

func TestLoadInternalAPIKey(t *testing.T) {
	t.Setenv("INTERNAL_API_KEY", "k")
	if cfg, _ := load(t, ""); cfg.InternalAPIKey != "k" {
		t.Errorf("InternalAPIKey = %q", cfg.InternalAPIKey)
	}
}
