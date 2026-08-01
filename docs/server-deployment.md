# 公网服务器部署

服务器只运行 `remotedesk-server` 和 TLS 反向代理，不需要安装 Windows 客户端，也不保存画面。

## 端口

- `443/tcp`：Caddy 提供 HTTPS/WSS
- `3478/udp`：STUN/TURN UDP
- `3478/tcp`：TURN TCP 备用
- `49160-49200/udp`：TURN 媒体中继端口范围

`8080/tcp` 只在服务器本机供 Caddy 反向代理，不应直接暴露公网。

## Docker Compose

1. 把整个项目上传到 Linux x64 公网服务器。
2. 复制环境变量模板：

   ```bash
   cd deploy/docker
   cp remotedesk.env.example remotedesk.env
   ```

3. 修改 `remotedesk.env`：填写公网 IPv4，并生成至少 32 字节随机密钥：

   ```bash
   openssl rand -hex 32
   ```

4. 启动服务：

   ```bash
   docker compose up -d --build
   curl http://127.0.0.1:8080/healthz
   ```

5. 安装 Caddy，把 `deploy/caddy/Caddyfile.example` 中的域名替换为自己的域名并启动 Caddy。
6. 在云安全组和系统防火墙放行上面的公网端口。

客户端服务器地址填写：

```text
wss://remote.example.com/v1/ws
```

## 直接运行二进制

Windows 上执行 `scripts/build.ps1` 会生成 `dist/linux-amd64/remotedesk-server`。上传后设置和 Docker 示例相同的环境变量，再用 `deploy/systemd/remotedesk.service` 托管。

## 容量说明

P2P 成功时服务器只处理少量 WSS 信令。TURN 仅在直连失败时按会话带宽转发网络包；它不把画面保存到磁盘。服务器所需的主要资源是中继带宽，而不是存储。公网带宽不足时应限制同时中继会话数或降低客户端画质。
