# PickStranger Reverse Proxy Agent

로그인 요청의 위험도를 판정하는 Go 기반 리버스 프록시입니다.
모든 요청의 핑거프린트를 남기고 백엔드로 전달하며, 위험도 판정은 로그인 직후에만 수행합니다. 위험한 로그인은 차단하고, 평소와 다른 로그인에는 2차 인증을 요구합니다. AI 분석 서버가 응답하지 않을 때는 로그인을 허용해 서비스가 멈추지 않게 합니다.

- 기간: 2026.03 ~ 2026.12 (10개월)
- 인원: 2인 프로젝트
- 담당: 리버스 프록시 설계, gRPC 연동, 성능 검증 및 병목 분석, 최적화

## 아키텍처

```text
Client ──▶ rev (HTTPS :443) ──▶ 백엔드 (PickStranger SDK)
             │                      │
             │                      │ 로그인 직후, 내부망에서만 호출
             ◀──────────────────────┘
             │  /internal/analyze   위험도 판정
             │  /internal/confirm   2차 인증 통과 알림
             │  /internal/logins    최근 로그인 조회
             │
             ├── Redis              핑거프린트, 블랙리스트
             └── Circuit Breaker ──▶ ai-lb (Nginx, round-robin)
                                       ├── rba #1 (gRPC :50051)
                                       └── rba #2 (gRPC :50051)

Prometheus (5초마다 rev의 /metrics 수집) ──▶ Grafana
```

- **SDK:** [PickStranger-SDK](https://github.com/PickStranger/PickStranger-SDK)
- **AI 서버:** [PickStranger_AI](https://github.com/PickStranger/PickStranger_AI)

## 요청 흐름

```text
1. 모든 요청
   핑거프린트 추출 (IP + User-Agent + Accept-Language → SHA-256)
   → 세션 토큰을 발급해 Redis에 60초 저장
   → 블랙리스트에 있으면 403 차단 안내 화면 (화이트리스트 IP는 건너뜀)
   → X-Session-Token 헤더를 붙여 백엔드로 전달

2. 로그인 직후: SDK가 POST /internal/analyze 호출
   세션 토큰으로 핑거프린트 조회 → 국가와 기기 판별 → AI 판정
   → ALLOW      로그인 허용
   → CHALLENGE  2차 인증 요구
   → BLOCK      로그인 거부, 핑거프린트를 블랙리스트에 등록 (기본 1시간)

3. 2차 인증 통과: SDK가 POST /internal/confirm 호출
   → AI가 이 로그인을 평소 패턴으로 학습해 다음부터는 2차 인증을 요구하지 않음
```

## 위험도 판정

AI 서버가 사용자의 과거 로그인과 비교해 점수(0~100)를 매깁니다. 정상으로 확인된 로그인이 3번 미만이면 판정하지 않고 허용합니다. rev의 API는 이 점수를 0.0~1.0으로 응답합니다.

| 판정 | 기준 |
|---|---|
| **BLOCK** (70점 이상) | 아래 규칙의 합계가 70점 이상 |
| **CHALLENGE** (40점 이상) | XGBoost 모델이 평소와 다르다고 판단 |
| **ALLOW** | 나머지 |

**차단 규칙**

| 조건 | 점수 |
|---|---|
| 처음 보는 국가 | 45 |
| 처음 보는 기기 (OS, 브라우저, 기기 종류) | 40 |
| 3시간 안에 다른 국가로 이동 | 30 |
| 평소와 다른 시간대 (기록 10번 이상부터) | 10 |

**XGBoost 모델**
공개 데이터셋 [Login Data Set for Risk-Based Authentication](https://doi.org/10.5281/zenodo.6782156)(CC BY 4.0)으로 학습했습니다. 국가나 기기의 이름 대신 같은 기기·국가·IP로 로그인한 비율처럼 평소와 얼마나 다른지를 나타내는 값 14개를 입력으로 씁니다.

**탐지 성능** (학습에 쓰지 않은 사용자 20,021명)

| 2차 인증을 요구하거나 차단한 비율 | 규칙만 사용 | XGBoost + 차단 규칙 (현재) |
|---|---|---|
| 정상 로그인 (낮을수록 좋음) | 22.6% | 20.0% |
| 무작위 공격 | 97.2% | 97.0% |
| 국가를 맞춘 공격 | 84.7% | 82.8% |
| 국가와 기기를 맞춘 공격 | 0% | 0% |
| 실제 계정 탈취 | 45건 중 34건 | 45건 중 34건 |

실제 계정 탈취를 뺀 공격은 실제 공격 IP의 로그인으로 만든 가정입니다. 평가 방법과 한계는 [AI 저장소의 평가 문서](https://github.com/PickStranger/PickStranger_AI/blob/master/eval/README.md)에 있습니다.

## 내부 API

백엔드만 호출하는 API입니다. `POST`로 보내며, `X-Internal-Key` 헤더에 `INTERNAL_API_KEY` 값을 넣어야 합니다. HTTPS를 켜면 공개 주소에서는 제공하지 않고 내부 포트(9000)에서만 제공합니다.

| 경로 | 요청 | 응답 |
|---|---|---|
| `/internal/analyze` | `{"session_token": "...", "user_id": "..."}` | `{"action": "ALLOW", "risk_score": 0.1, "is_anomaly": false, "event_id": 1}` |
| `/internal/confirm` | `{"event_id": 1}` | `204 No Content` |
| `/internal/logins` | `{"user_id": "..."}` | `{"logins": [{"time": "...", "country": "KR", "os": "macOS", "browser": "Chrome", "action": "BLOCK", "risk_score": 0.75, "reasons": ["new_country"], "confirmed": false}]}` |

| 오류 | 이유 |
|---|---|
| 400 | 요청 형식이 잘못됨 |
| 401 | 키가 틀렸거나, 세션 토큰이 만료·사용됨 |
| 405 | `POST`가 아님 |
| 413 | 요청 본문이 4KB를 넘음 |
| 502 | 2차 인증 결과를 AI 서버에 전달하지 못함 (`confirm`) |

## 주요 구현

**핑거프린팅 프록시**
핑거프린트를 Redis에 저장하고 세션 토큰으로 로그인과 연결합니다. 토큰은 60초 동안 한 번만 쓸 수 있고, 클라이언트가 직접 보낸 `X-Session-Token`은 지워서 위조를 막습니다.

**세션 탈취 탐지**
`SESSION_COOKIE`에 백엔드의 세션 쿠키 이름을 설정하면, 쿠키를 발급받은 브라우저(User-Agent)와 국가를 기억합니다. 같은 쿠키가 다른 브라우저나 국가에서 오면 막고 그 세션을 끊어, 양쪽 모두 다시 로그인하게 합니다. IP만 바뀐 것은 허용하므로, 같은 국가에서 User-Agent까지 흉내 낸 공격은 막지 못합니다.

**HTTPS 자동 인증서**
`TLS_DOMAIN`을 설정하면 Let's Encrypt 인증서를 자동으로 발급하고 갱신합니다. 앞단에 Nginx를 두면 접속자 IP가 모두 Nginx로 보이므로 rev가 직접 HTTPS를 처리합니다.

**gRPC 연동**
환경변수로 Mock과 실제 AI 서버를 전환할 수 있어 AI 서버 없이도 테스트할 수 있습니다.

**Circuit Breaker (Fail-Open)**
AI 서버 호출이 연속 5회 실패하면 30초간 호출을 건너뛰고 ALLOW로 응답합니다. 잘못된 요청은 실패로 세지 않으므로, 공격자가 일부러 회로를 열어 탐지를 끌 수 없습니다.

**관측**
`/metrics`에서 Prometheus 지표를 제공합니다.

| 지표 | 내용 |
|---|---|
| `rev_http_requests_total` | 요청 수 |
| `rev_http_request_duration_seconds` | 응답 시간 |
| `rev_ai_grpc_duration_seconds` | AI 서버 호출 시간 |
| `rev_in_flight_requests` | 처리 중인 요청 수 |
| `rev_risk_decision_total` | 판정 결과별 횟수 |
| `rev_session_hijack_total` | 세션 탈취로 의심해 막은 요청 수 |
| `rev_ai_failopen_total` | AI나 Redis 장애로 판정 없이 허용한 횟수 |
| `rev_circuit_breaker_open` | Circuit Breaker 상태 (1이면 열림) |

## 실행 방법

### AI 서버 없이 로컬에서 실행

Go 1.26과 Docker가 필요합니다.

```bash
cp .env.example .env   # INTERNAL_API_KEY를 바꾸고, TARGET_URL에 백엔드 주소를 넣는다
docker run -d -p 127.0.0.1:6379:6379 redis:7-alpine
go run ./cmd
```

### Docker Compose로 실행

rev, Redis, AI 서버, Prometheus를 함께 실행합니다. `.env`에 다음 값을 설정합니다.

- `AI_IMAGE`: AI 서버 이미지
- `TARGET_URL`: 컨테이너에서 접근할 수 있는 백엔드 주소. 같은 컴퓨터에서 실행 중이면 `http://host.docker.internal:<포트>`

```bash
docker compose up -d --build
```

### Azure VM에 배포

[deploy/azure](deploy/azure/README.md)를 참고하세요.

### 테스트

```bash
go test -race ./...

# 부하 테스트 (k6)
k6 run -e BASE_URL=http://localhost:9000 rev_load_test.js
k6 run -e BASE_URL=http://localhost:9000 -e INTERNAL_API_KEY=<키> rev_analyze_load_test.js
```

`rev_analyze_load_test.js`는 백엔드가 `X-Session-Token`을 응답 헤더로 돌려줘야 동작합니다. AI 서버에 가짜 로그인 기록이 쌓이므로 운영 환경에서는 실행하지 마세요.

## 환경변수

| 환경변수 | 기본값 | 설명 |
|---|---|---|
| `INTERNAL_API_KEY` | (필수) | 백엔드와 공유하는 키. 없으면 시작하지 않음 |
| `TARGET_URL` | `http://localhost:8080` | 백엔드 주소 |
| `PORT` | `9000` | rev 포트. HTTPS를 켜면 내부용 |
| `REDIS_ADDR` | `localhost:6379` | Redis 주소 |
| `TLS_DOMAIN` | | HTTPS 도메인. 비우면 HTTP로 동작 |
| `TLS_CERT_DIR` | `/certs` | 발급받은 인증서를 보관할 폴더 |
| `PRESERVE_HOST_HEADER` | `false` | `true`면 원본 Host 헤더를 백엔드에 전달 |
| `TARGET_INSECURE_SKIP_VERIFY` | `false` | `true`면 백엔드의 TLS 인증서를 검증하지 않음 |
| `WHITELIST_IPS` | | 블랙리스트를 적용하지 않을 IP (쉼표로 구분) |
| `SESSION_COOKIE` | | 백엔드의 세션 쿠키 이름 (Spring Boot는 `JSESSIONID`). 비우면 세션 탈취 탐지가 꺼짐 |
| `BLACKLIST_TTL` | `3600` | 블랙리스트 유지 시간 (초) |
| `GEOIP_DB` | | 국가 판별용 `.mmdb` 경로. 비우면 국가 기반 탐지가 꺼짐 |
| `USE_MOCK_AI` | `false` | `true`면 실제 AI 서버 대신 Mock 사용 |
| `BLOCK_THRESHOLD` | `0.8` | Mock에서만 쓰는 차단 기준 |
| `AI_GRPC_ADDR` | `localhost:50051` | AI 서버(또는 ai-lb) 주소 |
| `AI_GRPC_TLS` | `false` | AI 서버 연결에 TLS 사용 |
| `AI_TIMEOUT` | `5s` | AI 응답 대기 시간 |
| `CIRCUIT_BREAKER_THRESHOLD` | `5` | 회로를 여는 연속 실패 횟수 |
| `CIRCUIT_BREAKER_COOLDOWN` | `30s` | 회로를 열어 두는 시간 |

## 디렉토리 구조

```text
reverse-proxy-agent/
├── cmd/
│   ├── main.go                  # 진입점: 설정 로드, 핸들러 등록, 서버 시작
│   ├── proxy.go                 # 블랙리스트 확인, 세션 토큰 발급, 백엔드로 전달
│   ├── analyze.go               # /internal/analyze
│   ├── confirm.go               # /internal/confirm
│   ├── logins.go                # /internal/logins
│   ├── session.go               # 세션 탈취 탐지
│   ├── session.html             # 다시 로그인 안내 화면
│   ├── tls.go                   # HTTPS, 자동 인증서
│   └── blocked.html             # 차단 안내 화면
├── internal/
│   ├── clientinfo/              # 기기(User-Agent)와 국가(GeoIP) 판별
│   ├── config/                  # 환경변수 로드
│   ├── grpc/                    # AI 클라이언트(실제, Mock), Circuit Breaker
│   ├── metrics/                 # Prometheus 지표 정의
│   ├── middleware/              # 핑거프린트, 세션 토큰, 지표 수집
│   └── redis/                   # 핑거프린트와 블랙리스트 저장
├── pkg/gen/                     # protoc 생성 코드
├── proto/
│   ├── rba_service.proto        # AI 서버 연동
│   └── environment.proto        # SDK 설정 연동용 (현재 미사용)
├── deploy/azure/                # Azure VM 배포 설정
├── static/fingerprint.js        # 브라우저 핑거프린트 스크립트 (현재 빈 파일)
├── docker-compose.yml
├── Dockerfile
├── prometheus.yml
├── rev_load_test.js             # k6: 프록시 경로 부하 테스트
└── rev_analyze_load_test.js     # k6: 위험도 판정 부하 테스트
```

## 처리 성능 검증 결과

> 위험도 판정 방식을 바꾸고 HTTPS를 적용하기 전 버전에서 측정한 결과입니다.

### 1. 병목 발견 (Circuit Breaker 적용 전, 100 VU)

| 지표 | 결과 |
|---|---|
| 요청 에러율 | 29.07% (성공률 70.9%) |
| P95 응답 시간 | 5.03초 (타임아웃 임계치 5초 초과) |
| 병목 위치 | AI 분석 서버 CPU 185% (2 vCPU 중) |
| Go 프록시 CPU | 1% 미만 (유휴) |

원인은 AI 추론 서버였습니다. 요청당 CPU를 약 120ms 사용하는 연산 집약 작업이라, 2 vCPU 호스트의 처리 한계가 약 15건/초로 계산됩니다.

### 2. 로드 밸런싱 효과 검증 (1대 vs 2대)

가설은 "AI 서버 2대로 늘리면 처리량이 늘어난다"였습니다. 5~50 VU를 단계별로 올리며(단계당 45초) 비교했습니다.

| 구성 | 처리 한계 | P95 |
|---|---|---|
| 1대 | 약 15건/초 | 10 VU까지 0.75초 이하, 50 VU 약 4초 |
| 2대 (Nginx grpc_pass) | 약 15건/초 (1대와 동일) | 동일 |

두 인스턴스는 같은 2 vCPU VM을 공유했습니다. 두 인스턴스가 각각 80~84%로 나뉘어 부하를 받았지만 합산 처리량은 늘지 않았습니다. 병목은 인스턴스 수가 아니라 **호스트 CPU 연산 용량**이었습니다.

### 3. 장애 격리 검증 (Circuit Breaker 적용 후)

- AI 서버를 강제로 중단한 상태에서 연속 실패 시 회로가 Closed(0)에서 Open(1)로 전환되는 것을 Grafana에서 확인
- 100 VU 과부하에서 요청의 62%가 Fail-Open으로 처리되어 서비스 응답은 유지
- 패스스루 경로(`/`)는 200 VU 기준 P95 65ms 유지

**트레이드오프**: Fail-Open은 가용성을 우선한 선택입니다. 우회된 요청은 AI 판정을 받지 않으므로, 보안과 가용성 사이의 비용을 수치로 확인하고 문서화했습니다.

## 결론과 다음 단계

- 같은 호스트에서 AI 서버를 늘려도 처리량은 늘지 않으므로, 추론 자체를 최적화하거나 **별도 호스트로 확장**하는 것이 필요합니다.
- 이번 검증은 2 vCPU 한 대에서 진행했으므로, 별도 호스트 구성은 아직 검증하지 않았습니다.

## 팀

- 2인 프로젝트 (리버스 프록시 설계, gRPC 연동, 성능 검증 및 병목 분석 담당)

## 라이선스

[Apache License 2.0](LICENSE)

국가 판별 데이터: [IP Geolocation by DB-IP](https://db-ip.com) (CC BY 4.0)
