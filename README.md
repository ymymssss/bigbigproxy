# proxy-pool

Proxy pool with:

- subscription import (Clash/YAML and common node links)
- health checking + scoring
- subscription export (Clash)
- SOCKS5 gateway (client connects to this machine; this machine routes to upstream nodes)

## Quick Start (local)

1) Copy config:

```bash
cp config.example.yaml config.yaml
```

2) Build & run:

```bash
CGO_ENABLED=1 go build -o proxy-pool ./cmd/server
./proxy-pool -c config.yaml
```

3) Open:

- Web: `http://localhost:8080/`
- Clash export: `http://localhost:8080/api/export?format=clash`
- SOCKS5 gateway: `127.0.0.1:1080`

## Gateway

The Clash export injects one extra node:

- `Auto - ProxyPool Gateway` (type `socks5`)

Choose it in Clash. Your client connects to this machine (gateway), and the gateway routes traffic to an upstream proxy selected from the pool.

Gateway modes (`config.yaml` -> `gateway.mode`):

- `best`: always pick the highest score upstream
- `rotate`: rotate upstream every `gateway.rotate_interval` (e.g. 5m)
- `per_request`: pick a different upstream for each new TCP connection

## Install

See `scripts/install-linux.sh` (systemd) and `scripts/install-macos.sh` (launchd).

## API

- `GET /api/proxies`
- `POST /api/proxies/check-all`
- `GET /api/export?format=clash`
