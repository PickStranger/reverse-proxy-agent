# Azure VM 배포

VM의 `~/pickstranger`에서 쓰는 설정이다.

| 파일 | 내용 |
|---|---|
| `docker-compose.yml` | rev, AI, Redis, 모니터링 |
| `docker-compose.override.yml` | 로그인 백엔드, MySQL |
| `docker-compose.https.yml` | rev를 HTTPS(80, 443)로 공개 |
| `grafana/` | Grafana 대시보드와 알림. Grafana 화면이 아니라 이 파일을 고친다 |

## 새 VM에 배포하기

1. VM에 DNS 이름을 붙이고 80, 443 포트를 연다. 구글 OAuth 클라이언트에 `https://<도메인>/login/oauth2/code/google`을 등록한다.
2. 이 폴더를 `~/pickstranger`로 복사하고, `.env.example`을 `.env`로 복사해 채운 뒤 `chmod 600 .env`를 실행한다.
3. VM에서 이미지를 만든다. 레지스트리에 없는 이미지라 `docker compose pull`로는 받을 수 없다. 태그는 커밋 번호다.
   - `pickstranger-rev`: 이 저장소
   - `pickstranger-ai`: [PickStranger_AI](https://github.com/PickStranger/PickStranger_AI) `master`
   - `demo-backend`: `./gradlew bootJar` 후 demo-backend 저장소
4. [DB-IP Country Lite](https://db-ip.com/db/download/ip-to-country-lite)(MMDB)를 `geoip/dbip-country-lite.mmdb`로 저장한다.
5. `docker compose up -d`

외부에는 80, 443만 연다. Redis(6379), AI(50051), Prometheus(9090), Grafana(3000)는 VM에서 열려 있으므로 Azure NSG에서 막아야 한다.
로그인 백엔드의 포트는 외부에 열지 않는다. 열리면 `X-Session-Token`을 위조할 수 있다.
