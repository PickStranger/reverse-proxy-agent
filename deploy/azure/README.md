# Azure VM 배포

VM의 `~/pickstranger`에서 쓰는 설정이다.

| 파일 | 내용 |
|---|---|
| `docker-compose.yml` | rev, AI, Redis, 모니터링 |
| `docker-compose.override.yml` | 로그인 백엔드, MySQL |
| `docker-compose.https.yml` | rev를 HTTPS(80, 443)로 공개 |
| `backup.sh`, `install-backup.sh` | 관리자 Mac에 자동 백업 설치 |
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

외부에는 80, 443만 연다. Redis(6379), AI(50051), Prometheus(9090), Grafana(3000)는 VM 안에서만 접속된다. Grafana는 아래 명령을 실행해 둔 채 http://localhost:3000 으로 본다.

```bash
ssh -N -L 3000:127.0.0.1:3000 -i <SSH 키> <사용자@VM주소>
```

로그인 백엔드의 포트는 외부에 열지 않는다. 열리면 `X-Session-Token`을 위조할 수 있다.

## 백업

관리자의 Mac에서 하루 한 번 VM의 DB와 설정을 `~/PickStranger-backup`에 내려받아 최근 14개를 보관한다. 6시간마다 확인하므로 VM이나 Mac이 꺼져 있었어도 나중에 다시 시도한다.

```bash
./install-backup.sh <사용자@VM주소> <SSH 키의 전체 경로>   # 처음 한 번
tail ~/PickStranger-backup/backup.log                      # 결과 확인
```

백업 파일에는 **비밀번호와 키(`.env`)가 들어 있다.** 다른 사람에게 보내거나 GitHub에 올리지 않는다.

### 복구

백업 파일을 VM의 `~/pickstranger`에서 풀고(`tar xzf`) 이미지를 준비한 뒤 실행한다. 지금 있는 데이터는 백업 시점의 것으로 바뀐다.

```bash
docker compose up -d
docker compose stop demo-backend rba rba2
docker compose exec -T mysql sh -c 'MYSQL_PWD=$MYSQL_PASSWORD mysql -upickstranger pickstranger' < mysql.sql
docker cp events.db pickstranger-ai:/app/data/events.db
docker compose up -d && docker compose restart ai-lb
rm mysql.sql events.db
```
