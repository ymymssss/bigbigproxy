#!/data/data/com.termux/files/usr/bin/bash
set -euo pipefail

REPO_URL_DEFAULT="https://github.com/ymymssss/bigbigproxy.git"
REPO_URL="${REPO_URL:-$REPO_URL_DEFAULT}"
INSTALL_DIR="${INSTALL_DIR:-$HOME/proxy-pool}"
CONFIG_PATH="${CONFIG_PATH:-$HOME/.config/proxy-pool/config.yaml}"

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

say "Termux 安装 proxy-pool 到: $INSTALL_DIR"

if ! command -v git >/dev/null 2>&1; then
  say "安装依赖: git"
  pkg update -y
  pkg install -y git
fi

if ! command -v go >/dev/null 2>&1; then
  say "安装依赖: golang"
  pkg update -y
  pkg install -y golang
fi

if [ ! -d "$INSTALL_DIR/.git" ]; then
  git clone "$REPO_URL" "$INSTALL_DIR"
else
  git -C "$INSTALL_DIR" pull --ff-only
fi

mkdir -p "$(dirname "$CONFIG_PATH")"
if [ ! -f "$CONFIG_PATH" ]; then
  cp "$INSTALL_DIR/config.example.yaml" "$CONFIG_PATH"
  say "已生成配置: $CONFIG_PATH"
fi

pushd "$INSTALL_DIR" >/dev/null
go build -o proxy-pool ./cmd/server
popd >/dev/null

say "安装完成。你可以前台运行："
say "$INSTALL_DIR/proxy-pool -c $CONFIG_PATH"
