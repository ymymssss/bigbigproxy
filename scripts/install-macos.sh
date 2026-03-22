#!/usr/bin/env bash
set -euo pipefail

REPO_URL_DEFAULT="https://github.com/ymymssss/bigbigproxy.git"
REPO_URL="${REPO_URL:-$REPO_URL_DEFAULT}"
INSTALL_DIR="${INSTALL_DIR:-/usr/local/opt/proxy-pool}"
CONFIG_PATH="${CONFIG_PATH:-/usr/local/etc/proxy-pool/config.yaml}"
PLIST_PATH="${PLIST_PATH:-$HOME/Library/LaunchAgents/com.proxy-pool.plist}"

AUTO_YES="${AUTO_YES:-0}"

say() { echo -e "$*"; }
ask() {
  local prompt="$1"
  if [ "$AUTO_YES" = "1" ]; then
    return 0
  fi
  read -r -p "$prompt [Y/n]: " ans
  ans="${ans:-Y}"
  case "$ans" in
    y|Y|yes|YES) return 0 ;;
    *) return 1 ;;
  esac
}

ensure_brew() {
  if command -v brew >/dev/null 2>&1; then
    return 0
  fi
  if ! ask "未检测到 Homebrew，是否自动安装？"; then
    say "请先安装 Homebrew / 或自行安装 go git 后再运行脚本。"
    exit 1
  fi
  /bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"
  if [ -x /opt/homebrew/bin/brew ]; then
    eval "$(/opt/homebrew/bin/brew shellenv)"
  elif [ -x /usr/local/bin/brew ]; then
    eval "$(/usr/local/bin/brew shellenv)"
  fi
}

install_go() {
  if command -v go >/dev/null 2>&1; then
    return 0
  fi
  ensure_brew
  say "安装 Go..."
  brew install go
}

if ! command -v git >/dev/null 2>&1; then
  say "未检测到 git，请先安装 Xcode Command Line Tools：xcode-select --install" >&2
  exit 1
fi

install_go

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
echo "- 日志: Console.app 或前台运行: $INSTALL_DIR/proxy-pool -c $CONFIG_PATH"
