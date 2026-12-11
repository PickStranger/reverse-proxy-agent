#!/bin/bash
# 이 Mac에 자동 백업을 설치한다. 사용법: install-backup.sh <사용자@주소> <SSH 키의 전체 경로>
# 해제: launchctl bootout gui/$(id -u)/com.pickstranger.backup 실행 후 아래 plist 삭제
set -euo pipefail
HOST=$1 KEY=$2 NAME=com.pickstranger.backup
[ -f "$KEY" ] || { echo "SSH 키가 없음: $KEY"; exit 1; }
# launchd는 데스크탑 폴더의 파일을 실행할 수 없어 복사해 둔다.
APP="$HOME/Library/Application Support/PickStranger"
PLIST="$HOME/Library/LaunchAgents/$NAME.plist"
mkdir -p "$APP" "$HOME/PickStranger-backup"
chmod 700 "$HOME/PickStranger-backup"
cp "$(dirname "$0")/backup.sh" "$APP/backup.sh"
cat > "$PLIST" <<XML
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>$NAME</string>
<key>ProgramArguments</key><array><string>/bin/bash</string><string>$APP/backup.sh</string><string>$HOST</string><string>$KEY</string></array>
<key>RunAtLoad</key><true/>
<key>StartInterval</key><integer>21600</integer>
<key>StandardOutPath</key><string>$HOME/PickStranger-backup/backup.log</string>
<key>StandardErrorPath</key><string>$HOME/PickStranger-backup/backup.log</string>
</dict></plist>
XML
plutil -lint -s "$PLIST"
launchctl bootout "gui/$(id -u)/$NAME" 2>/dev/null || true
launchctl bootstrap "gui/$(id -u)" "$PLIST"
echo "설치 완료. 백업 위치: $HOME/PickStranger-backup"
