# proxy-pool (bigbigproxy)

一个可自建的代理池服务，包含：

- 订阅导入（Clash/YAML + 常见节点链接）
- 节点检测 + 评分
- 订阅导出（Clash）
- SOCKS5 网关（客户端只连你的这台机器，由这台机器转发到上游节点）

## 主要入口

- Web 管理：`http://localhost:8080/`
- Clash 订阅：`http://localhost:8080/api/export?format=clash`
- SOCKS5 网关：`127.0.0.1:1080`

## 网关模式（自动选节点）

Clash 导出的订阅会额外注入一个节点：

- `Auto - ProxyPool Gateway`（类型 `socks5`）

在 Clash 里选择它后，Clash 只会连接你的这台机器；由网关从代理池里选择上游节点进行转发。

`config.yaml` -> `gateway.mode`：

- `best`：始终选择评分最高的上游
- `rotate`：每隔 `gateway.rotate_interval`（例如 5m）轮换上游
- `per_request`：每个新的 TCP 连接选择不同上游（适合爬虫/请求级换 IP）

跨设备（手机/电脑）使用时，建议在配置里填写：

- `gateway.public_host: "你的局域网IP或域名"`

否则订阅里可能出现 `127.0.0.1`，手机/电脑无法连接。

## 本地运行（开发/调试）

1) 复制配置：

```bash
cp config.example.yaml config.yaml
```

2) 编译运行：

```bash
CGO_ENABLED=1 go build -o proxy-pool ./cmd/server
./proxy-pool -c config.yaml
```

## 一键安装

Linux(systemd)：

```bash
curl -fsSL https://raw.githubusercontent.com/ymymssss/bigbigproxy/master/scripts/install-linux.sh | bash
```

macOS(launchd)：

```bash
curl -fsSL https://raw.githubusercontent.com/ymymssss/bigbigproxy/master/scripts/install-macos.sh | bash
```

Windows(PowerShell)：

```powershell
iwr -useb https://raw.githubusercontent.com/ymymssss/bigbigproxy/master/scripts/install-windows.ps1 | iex
```

Termux：

```bash
curl -fsSL https://raw.githubusercontent.com/ymymssss/bigbigproxy/master/scripts/install-termux.sh | bash
```

## 常用 API

- `GET /api/proxies`
- `POST /api/proxies/check-all`
- `GET /api/export?format=clash`
