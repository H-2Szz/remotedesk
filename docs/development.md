# RemoteDesk 开发者指南

本文说明从全新克隆开始，如何准备环境、运行测试、构建 Windows 客户端和 Linux 服务端，以及开发时需要注意的配置与发布约定。

## 1. 支持范围

| 组件 | 开发与构建环境 | 运行环境 |
| --- | --- | --- |
| Windows 客户端 | Windows 10/11 x64 | Windows 10/11 x64 |
| 信令与 TURN 服务端 | Windows 10/11 x64 或 Linux x64；也可使用 Docker 构建 | Linux x64，或支持 Linux 容器的 Docker 主机 |

客户端依赖 Windows 的 DPAPI、GDI、Media Foundation 和 `SendInput`，因此完整的采集、H.264 编解码、画面显示及键鼠控制测试必须在 Windows x64 上进行。服务端是纯 Go 程序，不需要图形界面。

## 2. 必需环境

### Windows 开发机

- Windows 10 或 Windows 11，64 位。
- Git 2.x。
- Go 1.26.0 或更高的 1.26.x 版本；版本下限以根目录的 `go.mod` 为准。
- Windows PowerShell 5.1 或 PowerShell 7。
- 能访问 Go 模块源的网络，用于首次下载依赖。

推荐但不强制：

- Visual Studio Code。
- VS Code 的官方 Go 扩展 `golang.go`。

本项目使用 `CGO_ENABLED=0`，不需要安装 .NET SDK、Python、Node.js、Visual Studio、Windows SDK、MinGW 或其他 C/C++ 编译器。运行客户端所需的 Media Foundation 随受支持的 Windows 版本提供。

构建脚本按以下顺序查找 Go：

1. 项目内的 `.tools\go\bin\go.exe`；
2. 系统 `PATH` 中的 `go.exe`。

`.tools` 不会提交到 Git。一般开发者直接安装 Go 并加入 `PATH` 即可；需要隔离工具链时，也可以自行把官方 Go SDK 解压到 `.tools\go`。

### 公网服务器

二选一：

- 直接部署：Linux x86-64、systemd，以及构建好的 `remotedesk-server`；
- 容器部署：Docker Engine 24+ 与 Docker Compose v2。

公网部署还需要一个公网 IPv4 地址供 TURN 使用。正式使用 WSS 时，推荐准备域名并使用 Caddy 提供 TLS；也可以通过 `REMOTEDESK_TLS_CERT` 和 `REMOTEDESK_TLS_KEY` 让服务端直接加载证书。完整部署流程见 [server-deployment.md](server-deployment.md)。

## 3. 获取代码

```powershell
git clone https://github.com/H-2Szz/remotedesk.git
cd remotedesk
go version
go mod download
```

`go version` 应显示 `go1.26.x windows/amd64`。依赖版本由 `go.mod` 和 `go.sum` 锁定，不要手工修改 `go.sum`。

## 4. 项目结构

```text
cmd/remotedesk/             Windows 客户端入口和原生 Win32 界面
cmd/remotedesk-server/      信令、状态接口和 TURN 服务端入口
internal/                   身份、协议、会话、采集、编解码和输入控制
deploy/caddy/               Caddy 反向代理示例
deploy/docker/              Dockerfile、Compose 和环境变量模板
deploy/systemd/             systemd 服务单元
docs/                       架构、开发和服务器部署文档
scripts/                    构建、本机安装和卸载脚本
internal/clientversion/     Windows 客户端版本号
```

## 5. 常用开发命令

先在项目根目录执行：

```powershell
go fmt ./...
go test -mod=readonly ./...
```

构建全部发布文件：

```powershell
.\scripts\build.ps1
```

脚本会先运行全部测试，再生成：

```text
dist/windows-amd64/RemoteDesk-v<版本号>.exe
dist/linux-amd64/remotedesk-server
```

`dist`、`bin`、`.cache` 和 `.tools` 都是本地生成内容，不会提交到 Git。

只构建调试客户端时可运行：

```powershell
go build -mod=readonly -o bin\RemoteDesk-dev.exe ./cmd/remotedesk
```

## 6. VS Code

用 VS Code 直接打开仓库根目录：

```powershell
code .
```

安装官方 Go 扩展后，可以从“终端 → 运行任务”选择：

- `RemoteDesk: test all`
- `RemoteDesk: run local server`
- `RemoteDesk: build Windows client`
- `RemoteDesk: build all releases`

VS Code 任务使用系统 `PATH` 中的 `go`。如果只使用项目内 `.tools` 工具链，请在当前终端把 `.tools\go\bin` 临时加入 `PATH` 后再启动 VS Code。

## 7. 本地调试

终端 1 启动仅用于本机测试的信令服务器：

```powershell
$env:REMOTEDESK_LISTEN = '127.0.0.1:8080'
go run ./cmd/remotedesk-server
```

未设置 `REMOTEDESK_TURN_PUBLIC_IP` 时 TURN 会关闭，这适合本机协议和界面调试，不代表复杂 NAT 环境下可以连接。

终端 2 构建并启动客户端：

```powershell
go build -mod=readonly -o bin\RemoteDesk-dev.exe ./cmd/remotedesk
.\bin\RemoteDesk-dev.exe
```

客户端服务器地址填写：

```text
ws://127.0.0.1:8080/v1/ws
```

完整远程控制验收应使用两台 Windows x64 电脑，并同时检查 P2P 直连和强制走 TURN 的场景。两台客户端必须连接同一个信令服务器。

## 8. 服务端环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `REMOTEDESK_LISTEN` | `:8080` | HTTP/WebSocket 监听地址；使用 Caddy 时建议 `127.0.0.1:8080` |
| `REMOTEDESK_TLS_CERT` | 空 | 原生 TLS 证书路径；必须与私钥同时设置 |
| `REMOTEDESK_TLS_KEY` | 空 | 原生 TLS 私钥路径；必须与证书同时设置 |
| `REMOTEDESK_TURN_PUBLIC_IP` | 空 | TURN 对外公布的公网 IPv4；为空时关闭 TURN |
| `REMOTEDESK_TURN_LISTEN` | `:3478` | STUN/TURN 的 UDP 与 TCP 监听地址 |
| `REMOTEDESK_TURN_REALM` | `remotedesk` | TURN realm |
| `REMOTEDESK_TURN_SECRET` | 无 | 开启 TURN 时必填，至少 32 个字符 |
| `REMOTEDESK_TURN_MIN_PORT` | `49160` | TURN 中继端口范围下限 |
| `REMOTEDESK_TURN_MAX_PORT` | `49200` | TURN 中继端口范围上限；整个范围至少包含 8 个端口 |

公网防火墙通常需要放行：

- `443/tcp`：HTTPS/WSS；
- `3478/udp`：STUN/TURN UDP；
- `3478/tcp`：TURN TCP 备用连接；
- `49160-49200/udp`：TURN 媒体中继。

健康检查：

```bash
curl http://127.0.0.1:8080/healthz
curl http://127.0.0.1:8080/v1/status
```

## 9. 版本与发布

Windows 客户端版本保存在 `internal/clientversion/VERSION`。修改后，界面、日志、安装信息和构建文件名都会使用该版本。

服务端版本目前独立定义在 `cmd/remotedesk-server/main.go` 的 `version` 常量中。发布服务端改动时要同步更新它，并确认 `/v1/status` 返回预期版本。

发布前至少执行：

```powershell
go fmt ./...
go test -mod=readonly ./...
.\scripts\build.ps1
```

随后在两台 Windows 电脑上验证：

1. 480p、720p、1080p；
2. 15 FPS 与 30 FPS；
3. 密码错误和密码正确流程；
4. 键盘、鼠标、断开和重新连接；
5. P2P 直连与 TURN 中继；
6. 第二个控制者被拒绝。

## 10. 密钥与本地文件

不要提交以下内容：

- `deploy/docker/remotedesk.env` 或任何 `.env`；
- TURN 密钥、TLS 私钥和真实访问密码；
- `%APPDATA%\RemoteDesk\state.bin`；
- `.tools`、`.cache`、`bin`、`dist`、日志和可执行文件。

这些路径已经由 `.gitignore` 覆盖。提交前仍应运行 `git status` 和敏感信息搜索，确认仓库里只有源码、模板和文档。
