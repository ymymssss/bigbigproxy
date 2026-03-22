#!/usr/bin/env bash
set -euo pipefail

REPO_URL_DEFAULT="https://github.com/ymymssss/bigbigproxy.git"
REPO_URL="${REPO_URL:-$REPO_URL_DEFAULT}"
INSTALL_DIR="${INSTALL_DIR:-/opt/proxy-pool}"
CONFIG_PATH="${CONFIG_PATH:-/etc/proxy-pool/config.yaml}"
SERVICE_NAME="${SERVICE_NAME:-proxy-pool}"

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

detect_pm() {
  if command -v apt-get >/dev/null 2>&1; then echo apt; return; fi
  if command -v dnf >/dev/null 2>&1; then echo dnf; return; fi
  if command -v yum >/dev/null 2>&1; then echo yum; return; fi
  if command -v pacman >/dev/null 2>&1; then echo pacman; return; fi
  if command -v apk >/dev/null 2>&1; then echo apk; return; fi
  echo unknown
}

install_pkgs() {
  local pm
  pm="$(detect_pm)"
  case "$pm" in
    apt)
      sudo apt-get update
      sudo apt-get install -y "$@"
      ;;
    dnf)
      sudo dnf install -y "$@"
      ;;
    yum)
      sudo yum install -y "$@"
      ;;
    pacman)
      sudo pacman -Sy --noconfirm "$@"
      ;;
    apk)
      sudo apk add --no-cache "$@"
      ;;
    *)
      say "无法识别包管理器，请手动安装依赖: git curl gcc"
      exit 1
      ;;
  esac
}

install_go() {
  if command -v go >/dev/null 2>&1; then
    return 0
  fi
  if ! ask "未检测到 Go，是否自动安装 Go 1.21.6？"; then
    say "请先安装 Go 1.21+ 后再运行脚本。"
    exit 1
  fi

  local arch os url tmp
  os="linux"
  arch="$(uname -m)"
  case "$arch" in
    x86_64|amd64) arch="amd64" ;;
    aarch64|arm64) arch="arm64" ;;
    *)
      say "不支持的架构: $arch"
      exit 1
      ;;
  esac
  url="https://go.dev/dl/go1.21.6.${os}-${arch}.tar.gz"
  tmp="/tmp/go1.21.6.tar.gz"
  say "下载 Go: $url"
  curl -fsSL "$url" -o "$tmp"
  sudo rm -rf /usr/local/go
  sudo tar -C /usr/local -xzf "$tmp"
  rm -f "$tmp"
  export PATH="/usr/local/go/bin:$PATH"
  say "Go 安装完成: $(go version)"
}

say "安装 proxy-pool 到: $INSTALL_DIR"

if ! command -v git >/dev/null 2>&1; then
  say "未检测到 git，准备安装..."
  install_pkgs git
fi

if ! command -v curl >/dev/null 2>&1; then
  say "未检测到 curl，准备安装..."
  install_pkgs curl
fi

if ! command -v gcc >/dev/null 2>&1; then
  say "未检测到 gcc，准备安装..."
  install_pkgs gcc
fi

install_go

sudo mkdir -p "$INSTALL_DIR"
sudo mkdir -p "$(dirname "$CONFIG_PATH")"

if [ ! -d "$INSTALL_DIR/.git" ]; then
  sudo git clone "$REPO_URL" "$INSTALL_DIR"
else
  sudo git -C "$INSTALL_DIR" pull --ff-only
fi

if [ ! -f "$CONFIG_PATH" ]; then
  sudo cp "$INSTALL_DIR/config.example.yaml" "$CONFIG_PATH"
  echo "Created $CONFIG_PATH from config.example.yaml"
fi

pushd "$INSTALL_DIR" >/dev/null
sudo CGO_ENABLED=1 go build -o proxy-pool ./cmd/server
popd >/dev/null

sudo tee "/etc/systemd/system/${SERVICE_NAME}.service" >/dev/null <<EOF
[Unit]
Description=proxy-pool
After=network.target

[Service]
Type=simple
WorkingDirectory=$INSTALL_DIR
ExecStart=$INSTALL_DIR/proxy-pool -c $CONFIG_PATH
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
EOF

sudo systemctl daemon-reload
sudo systemctl enable "$SERVICE_NAME"
sudo systemctl restart "$SERVICE_NAME"

say "安装完成。"
say "- 状态: sudo systemctl status $SERVICE_NAME"
say "- 日志: sudo journalctl -u $SERVICE_NAME -f"
say "- Web:  http://localhost:8080/"
