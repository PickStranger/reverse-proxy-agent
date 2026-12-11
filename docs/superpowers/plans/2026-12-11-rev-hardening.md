# rev 보안·안정화 및 Azure 배포 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 점검에서 나온 문제를 고치고 Azure VM에 안전하게 배포한다.

**Architecture:** 프록시 구조는 유지한다. `/internal/analyze`만 테스트 가능한 핸들러로 분리하고, VM에서는 Docker Compose로 rev·Redis·AI·Prometheus를 묶어 rev만 공개한다.

**Tech Stack:** Go 1.26, net/http, go-redis v9, gRPC, Docker Compose

**Spec:** 2026-12-11 대화의 점검 결과 1~16번 + 추가 발견(A: AI `risk_score`는 0~100, B: AI DB가 컨테이너 안에 있음)

## Global Constraints

- 새 Go 의존성을 추가하지 않는다(Task 7 HTTPS 제외).
- Fail-Open: AI나 Redis 장애가 로그인·서비스를 막지 않는다.
- 키, `.env` 내용, 세션 토큰을 로그에 남기지 않는다.
- rev 내부와 SDK 응답의 `risk_score`는 0.0~1.0이다.
- `INTERNAL_API_KEY`는 필수다. 비어 있으면 서버가 시작되지 않는다.
- SDK가 `X-Internal-Key`를 보내기 전에는 Task 2를 배포하지 않는다.

## Review Focus

- 화이트리스트 IP의 로그인: 토큰이 백엔드에 전달되어 분석이 401이 되지 않아야 한다(Task 2).
- 클라이언트가 위조한 `X-Session-Token`: Redis 장애 중에도 백엔드에 전달되지 않아야 한다(Task 2).
- 복구 확인 중 동시 요청: AI에는 1건만 가고 나머지는 즉시 ALLOW여야 한다(Task 3).
- 파싱할 수 없는 `.env`: 내용을 노출하지 않고 경고가 남아야 한다(Task 1).
- 실제 방문자 IP: Docker 게이트웨이 IP가 아니라 접속자의 공인 IP가 기록되어야 한다(Task 6).

---

### Task 1: 설정 (3·4번)

**Files:** Modify `internal/config/config.go`, 로컬 `.env`; Create `.env.example`, `internal/config/config_test.go`; Modify `.gitignore` (`!.env.example`)

**Interfaces:** Produces `Config.InternalAPIKey string`

- [ ] **Step 1:** 실패하는 테스트 작성. 임시 폴더로 이동해 실행한다.
  - `TestLoadWarnsOnBrokenEnv`: `.env`가 `WHITELIST_IPS\nSECRET=abc`일 때 로그에 `.env 파싱 실패`가 있고 `abc`는 없다. godotenv 오류 문자열은 파일 내용을 포함할 수 있으므로 출력하지 않는다.
  - `TestLoadMissingEnvIsSilent`: 파일이 없으면 경고가 없다.
  - `TestLoadNonPositiveBreakerThreshold`: `CIRCUIT_BREAKER_THRESHOLD=abc`이면 값은 5다.
- [ ] **Step 2:** `go test ./internal/config` → FAIL
- [ ] **Step 3:** 구현. `.env`는 `WHITELIST_IPS=`, `AI_TIMEOUT=5s`, `AI_SERVER_ADDR` → `AI_GRPC_ADDR`로 고치고 `INTERNAL_API_KEY`를 추가한다. `.env.example`에는 키 이름과 가짜 값만 넣는다.
- [ ] **Step 4:** `go test ./internal/config` → PASS
- [ ] **Step 5:** 커밋 `fix: .env 파싱 실패 경고 및 설정 이름 정리`

### Task 2: 분석 API 보호 (1번, 2번 일부, 11번)

**Files:** Create `cmd/analyze.go`, `cmd/analyze_test.go`; Modify `cmd/main.go`, `internal/redis/client.go`, `internal/middleware/fingerprint.go`

**Interfaces:**
- Consumes `Config.InternalAPIKey`
- Produces `redis.ErrFingerprintNotFound`, `analyzeHandler(store fingerprintStore, ai aigrpc.AIClient, apiKey string, ttl time.Duration) http.Handler`
- `fingerprintStore`는 기존 `GetFingerprint`, `DeleteFingerprint`, `AddBlacklist` 3개 메서드의 인터페이스다.

- [ ] **Step 1:** 가짜 store와 AI로 실패하는 테스트 작성

| 테스트 | 기대 결과 |
|---|---|
| 키 없음 / 틀림 | 401, AI 호출 0회 |
| 없는 토큰 | 401, AI 호출 0회 |
| 빈 `user_id` | 400, AI 호출 0회 |
| 4096바이트 초과 본문 | 413, AI 호출 0회 |
| Redis 오류 | 200 `ALLOW`, AI 호출 0회 |
| 정상 / 이상 판정 | 200 `ALLOW` / 200 `BLOCK` + 블랙리스트 1회 |

  프록시 테스트 2개: 화이트리스트 IP도 새 토큰이 백엔드에 전달된다. 저장 실패 시 클라이언트의 `X-Session-Token`은 제거된다.
- [ ] **Step 2:** `go test ./cmd` → FAIL
- [ ] **Step 3:** 구현. 키는 `subtle.ConstantTimeCompare`, 본문은 `http.MaxBytesReader`. 들어온 `X-Session-Token`은 맨 먼저 삭제하고 새 토큰은 화이트리스트 검사 전에 넣는다. `ReadTimeout`/`WriteTimeout`은 `ReadHeaderTimeout: 10 * time.Second`로 교체한다. 토큰 로그는 삭제한다.
- [ ] **Step 4:** `go test ./cmd` → PASS
- [ ] **Step 5:** 커밋 `fix: 분석 API 인증 및 입력 검증 추가`

### Task 3: AI 판정과 차단기 (2·9·10·14번, A)

**Files:** Modify `internal/grpc/circuit_breaker.go`, `internal/grpc/grpc_client.go`, `cmd/analyze.go`; Create `internal/grpc/circuit_breaker_test.go`, `internal/grpc/grpc_client_test.go`

**Interfaces:** `CircuitBreaker.Predict`는 AI 오류 시 `PredictResult{}`(ALLOW)와 `nil`을 반환한다.

- [ ] **Step 1:** 실패하는 테스트 작성
  - `Unavailable`/`DeadlineExceeded` 5회 → 매번 ALLOW, 6번째는 AI 호출 없음
  - `ResourceExhausted` 5회 → 매번 ALLOW, 차단기는 닫힘
  - cooldown 후 동시 10건 → AI 호출 1건, 성공하면 닫힘
  - gRPC 응답 `risk_score=90` → `RiskScore=0.9`
  - 판정: `(false, 0.39)` ALLOW, `(false, 0.4)` CHALLENGE, `(true, 0.1)` BLOCK
- [ ] **Step 2:** `go test ./...` → FAIL
- [ ] **Step 3:** 구현. 점수는 `grpc_client.go`에서 100으로 나눈다. 복구 확인은 `probing bool` 하나로 처리한다. 더는 도달하지 않는 504/500 분기를 삭제한다.
- [ ] **Step 4:** `go test -race ./...` → PASS
- [ ] **Step 5:** 커밋 `fix: AI 장애 시 Fail-Open 보장 및 risk_score 단위 수정`

### Task 4: 메트릭·WebSocket·Redis (5·7·8번)

**Files:** Modify `internal/middleware/metrics.go`, `internal/redis/client.go`, `cmd/analyze.go`, `internal/grpc/grpc_client.go`; Create `internal/middleware/metrics_test.go`, `internal/redis/client_test.go`

- [ ] **Step 1:** 실패하는 테스트 작성: 다른 경로 1,000개와 임의 메서드 100개 → `proxy` 시계열은 2개 이하. WebSocket 업그레이드 → 101. 응답 없는 TCP 서버에 Redis 호출 → 1초 안에 오류.
- [ ] **Step 2:** `go test ./internal/...` → FAIL
- [ ] **Step 3:** 구현. 경로는 `/internal/analyze`, `/metrics`, `proxy`. 표준이 아닌 메서드는 `OTHER`. `statusRecorder.Unwrap()` 추가. Redis 제한 시간 3개는 200ms. `AIRequestDuration`과 `RiskDecisionTotal`은 실제로 기록한다.
- [ ] **Step 4:** `go test -race ./...` → PASS
- [ ] **Step 5:** 커밋 `fix: 메트릭 메모리 증가, WebSocket, Redis 지연 수정`

### Task 5: 정리와 부하 테스트 (13·15·16번)

**Files:** Delete `internal/proxy/`, `pkg/gen/anomaly/`, `pkg/gen/environment/`, `proto/anomaly.proto`, 추적 중인 `.DS_Store`; Modify k6 파일 2개

`pkg/gen/env`와 `proto/environment.proto`는 `feature/environment` 브랜치가 남아 있어 유지한다.

- [ ] **Step 1:** 삭제 후 `go build ./... && go test ./...` → PASS
- [ ] **Step 2:** k6의 주소를 `__ENV.BASE_URL`, 키를 `__ENV.INTERNAL_API_KEY`로 바꾼다. 토큰은 `mendhak/http-https-echo` 응답의 `headers.x-session-token`에서 읽는다.
- [ ] **Step 3:** Mock AI와 echo 백엔드로 `k6 run --vus 1 --iterations 1 rev_analyze_load_test.js` → check 100%
- [ ] **Step 4:** 커밋 `chore: 미사용 코드 제거 및 부하 테스트 수정`

### Task 6: Azure VM 배포 (B)

**Files:** Create `docker-compose.yml`; 기존 `prometheus.yml` 커밋

- [ ] **Step 1:** VM에서 `docker ps`, `docker compose version`, `ss -tlnp`로 현재 상태를 기록한다. 이미 있는 컨테이너와 겹치면 멈추고 확인한다.
- [ ] **Step 2:** Compose 작성

| 서비스 | 공개 | 설정 |
|---|---|---|
| rev | `9000:9000` | `env_file: .env`, `REDIS_ADDR=redis:6379`, `AI_GRPC_ADDR=ai:50051`, `host.docker.internal:host-gateway` |
| redis | 없음 | `redis:7-alpine` |
| ai | 없음 | `${AI_IMAGE}`, 볼륨 `ai-data:/app/data` (재배포 시 로그인 기록 보존) |
| prometheus | `127.0.0.1:9090:9090` | `prometheus.yml` 마운트 |

  모두 `restart: unless-stopped`. 백엔드가 같은 VM이면 `TARGET_URL=http://host.docker.internal:<포트>`다. 컨테이너 안의 `localhost`는 VM이 아니다.
- [ ] **Step 3:** Azure NSG(방화벽): 22는 관리자 IP만, 9000은 공개, 6379·50051·9090·백엔드 포트는 차단. 백엔드 포트가 열려 있으면 rev를 우회할 수 있다.
- [ ] **Step 4:** 기존 AI 컨테이너가 있으면 `/app/data/events.db`를 백업한 뒤 `docker compose up -d --build`
- [ ] **Step 5:** 확인
  - 외부 `GET /` → 백엔드 응답
  - 키 없이 `POST /internal/analyze` → 401
  - 외부에서 6379·50051·9090 → 연결 실패
  - `docker compose logs rev` → 내 공인 IP가 보임
  - `docker compose stop ai` → 로그인 정상
  - `docker compose stop redis` → 사이트가 1초 안에 응답
  - 확인 후 `docker compose start ai redis`
- [ ] **Step 6:** 커밋 `feat: Azure VM용 Docker Compose 추가`

롤백: 배포 전 `docker tag <현재 rev 이미지> rev:previous`. 문제가 생기면 그 이미지로 되돌린다.

### Task 7: HTTPS

**Files:** Modify `cmd/main.go`, `docker-compose.yml`, `go.mod`

현재 9000은 HTTP라 로그인 쿠키가 암호화되지 않는다. 앞에 Nginx를 두면 모든 접속자 IP가 Nginx IP로 보이므로 rev가 직접 처리한다.

- [ ] **Step 1:** VM에 도메인을 연결한다(Azure DNS 이름 `<이름>.<지역>.cloudapp.azure.com` 가능).
- [ ] **Step 2:** `TLS_DOMAIN`이 있으면 `golang.org/x/crypto/acme/autocert`로 443 제공, 80은 인증·리다이렉트. 없으면 기존 동작. 인증서는 볼륨에 저장한다. `app` 사용자가 볼륨에 쓸 수 있어야 한다.
- [ ] **Step 3:** NSG에서 80·443을 열고 9000을 닫는다. OAuth 제공자의 redirect URI를 HTTPS로 바꾼다.
- [ ] **Step 4:** `curl -I https://<도메인>/` → 인증서 오류 없음. 실제 로그인 1회 성공.
- [ ] **Step 5:** 커밋 `feat: HTTPS 지원`

## 이번에 하지 않는 것

- 6번(IP 단위 차단): 같은 학교·회사 Wi-Fi 사용자 전체가 막힐 수 있다. 팀 결정 후 진행.
- 12번(OS·브라우저 전송): 학습 데이터와 표기가 다르면 AI가 모두 "모름"으로 처리한다. AI 팀과 형식을 정한 뒤 진행.
