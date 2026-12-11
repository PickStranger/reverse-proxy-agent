#!/bin/bash
# VM의 DB와 설정을 이 Mac에 하루 한 번 백업한다. 사용법: backup.sh <사용자@주소> <SSH 키>
# VM이나 Mac이 꺼져 있을 수 있어, 여러 번 실행해도 오늘 백업이 있으면 바로 끝난다.
set -euo pipefail
umask 077
HOST=$1 KEY=$2
DIR="$HOME/PickStranger-backup"
mkdir -p "$DIR"
OUT="$DIR/pickstranger-$(date +%Y%m%d).tar.gz"
[ -f "$OUT" ] && exit 0

TMP=$(mktemp -d "$DIR/.tmp.XXXXXX")
finish() {
  code=$?
  rm -rf "$TMP"
  [ $code -eq 0 ] && exit 0
  echo "$(date '+%F %T') 백업 실패"
  if [ -z "$(find "$DIR" -name 'pickstranger-*.tar.gz' -mtime -3)" ]; then
    osascript -e 'display notification "최근 3일 동안 백업하지 못했습니다." with title "PickStranger 백업"' || true
  fi
  exit $code
}
trap finish EXIT

ssh -i "$KEY" -o BatchMode=yes -o ConnectTimeout=20 -o ServerAliveInterval=15 -o StrictHostKeyChecking=yes "$HOST" bash -s > "$TMP/b.tar.gz" <<'REMOTE'
set -euo pipefail
umask 077
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
cd ~/pickstranger
docker exec pickstranger-mysql sh -c 'MYSQL_PWD=$MYSQL_PASSWORD exec mysqldump -upickstranger --single-transaction --no-tablespaces --hex-blob pickstranger' > "$T/mysql.sql"
# 실행 중인 SQLite 파일을 그냥 복사하면 깨질 수 있어 백업 기능을 쓴다.
docker exec pickstranger-ai python -c "
import sqlite3
sqlite3.connect('data/events.db').backup(sqlite3.connect('/tmp/backup.db'))"
docker cp -q pickstranger-ai:/tmp/backup.db "$T/events.db"
docker exec pickstranger-ai rm /tmp/backup.db
cp -p .env docker-compose.yml docker-compose.override.yml docker-compose.https.yml prometheus.yml ./*.conf "$T/"
cp -rp grafana "$T/"
tar czf - -C "$T" .
REMOTE

# 복구할 수 있는 파일인지 확인한 뒤에만 백업으로 인정한다.
tar xzf "$TMP/b.tar.gz" -C "$TMP" ./mysql.sql ./events.db ./.env
tail -1 "$TMP/mysql.sql" | grep -q 'Dump completed'
grep -q 'CREATE TABLE `users`' "$TMP/mysql.sql"
[ "$(sqlite3 "$TMP/events.db" 'PRAGMA integrity_check; SELECT count(*) > 0 FROM login_events;')" = $'ok\n1' ]
mv "$TMP/b.tar.gz" "$OUT"
echo "$(date '+%F %T') 백업 완료 $(basename "$OUT") $(du -h "$OUT" | cut -f1)"

# 최근 14개만 남긴다.
ls -1 "$DIR"/pickstranger-*.tar.gz | sort -r | tail -n +15 | while read -r f; do rm "$f"; done
