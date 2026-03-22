#!/usr/bin/env bash
set -euo pipefail

REPO_URL_DEFAULT="https://github.com/REPLACE_ME/proxy-pool.git"
REPO_URL="${REPO_URL:-$REPO_URL_DEFAULT}"
INSTALL_DIR="${INSTALL_DIR:-/opt/proxy-pool}"
CONFIG_PATH="${CONFIG_PATH:-/etc/proxy-pool/config.yaml}"
SERVICE_NAME="${SERVICE_NAME:-proxy-pool}"

echo "Installing to $INSTALL_DIR"

if ! command -v git >/dev/null 2>&1; then
  echo "git not found. Install it first." >&2
  exit 1
fi

if ! command -v go >/dev/null 2>&1; then
  echo "go not found. Install Go 1.21+ first." >&2
  exit 1
fi

if ! command -v gcc >/dev/null 2>&1; then
  echo "gcc not found. Installing build-essential..." >&2
  if command -v apt-get >/dev/null 2>&1; then
    sudo apt-get update
    sudo apt-get install -y gcc
  else
    echo "Please install gcc using your package manager." >&2
    exit 1
  fi
fi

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

echo "OK"
echo "- status: sudo systemctl status $SERVICE_NAME"
echo "- logs:   sudo journalctl -u $SERVICE_NAME -f"
