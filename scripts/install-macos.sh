#!/usr/bin/env bash
set -euo pipefail

REPO_URL_DEFAULT="https://github.com/REPLACE_ME/proxy-pool.git"
REPO_URL="${REPO_URL:-$REPO_URL_DEFAULT}"
INSTALL_DIR="${INSTALL_DIR:-/usr/local/opt/proxy-pool}"
CONFIG_PATH="${CONFIG_PATH:-/usr/local/etc/proxy-pool/config.yaml}"
PLIST_PATH="${PLIST_PATH:-$HOME/Library/LaunchAgents/com.proxy-pool.plist}"

if ! command -v git >/dev/null 2>&1; then
  echo "git not found. Install Xcode command line tools." >&2
  exit 1
fi

if ! command -v go >/dev/null 2>&1; then
  echo "go not found. Install Go 1.21+ first." >&2
  exit 1
fi

mkdir -p "$INSTALL_DIR"
mkdir -p "$(dirname "$CONFIG_PATH")"

if [ ! -d "$INSTALL_DIR/.git" ]; then
  git clone "$REPO_URL" "$INSTALL_DIR"
else
  git -C "$INSTALL_DIR" pull --ff-only
fi

if [ ! -f "$CONFIG_PATH" ]; then
  cp "$INSTALL_DIR/config.example.yaml" "$CONFIG_PATH"
  echo "Created $CONFIG_PATH from config.example.yaml"
fi

pushd "$INSTALL_DIR" >/dev/null
CGO_ENABLED=1 go build -o proxy-pool ./cmd/server
popd >/dev/null

cat > "$PLIST_PATH" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.proxy-pool</string>
  <key>ProgramArguments</key>
  <array>
    <string>$INSTALL_DIR/proxy-pool</string>
    <string>-c</string>
    <string>$CONFIG_PATH</string>
  </array>
  <key>WorkingDirectory</key>
  <string>$INSTALL_DIR</string>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
</dict>
</plist>
EOF

launchctl unload "$PLIST_PATH" >/dev/null 2>&1 || true
launchctl load "$PLIST_PATH"

echo "OK"
echo "- logs: use Console.app or run in foreground: $INSTALL_DIR/proxy-pool -c $CONFIG_PATH"
