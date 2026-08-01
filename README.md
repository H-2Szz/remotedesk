# RemoteDesk

RemoteDesk 是一个用 Go 编写、面向 Windows 10/11 x64 的自托管远程控制项目。控制端和被控端使用同一个带版本号的发布文件（例如 `RemoteDesk-v0.4.6.exe`），通过设备 ID 和本机固定密码连接，不需要知道对方内网 IP。

## 已实现

- Ed25519 稳定设备身份与 16 位设备 ID
- WSS 信令、签名 SDP/ICE、内存在线表与单人会话锁
- WebRTC UDP P2P，失败时自动改用自托管 TURN UDP/TCP
- 固定密码只保存在被控电脑，使用 Argon2id 验证材料和 P2P 挑战证明
- Windows DPAPI 加密本地身份、密码验证材料和设置
- 480p / 720p / 1080p，15 / 30 FPS 手动选择
- Windows GDI 屏幕采集、Media Foundation H.264 编码/解码
- 原生 Windows 主界面，可配置服务器、本机密码、目标 ID、画质和帧率
- 原生 Windows 远程画面窗口与键鼠输入注入
- 同一个设备只能处于空闲、控制、被控三种角色之一；同一时刻只允许一个控制者
- 服务端不解码、不落盘画面，不保存固定密码

V1 暂不包含声音、剪贴板、文件传输、多显示器和自动画质。

## 开发环境

完整开发和测试 Windows 客户端需要 Windows 10/11 x64、Go 1.26.0 或更高的 1.26.x 版本、Git 与 PowerShell 5.1+。VS Code 不是必需的，但仓库提供了可直接运行的构建和测试任务。

```powershell
go mod download
go test -mod=readonly ./...
.\scripts\build.ps1
```

构建脚本会优先使用 `.tools\go\bin\go.exe`，不存在时使用系统 `PATH` 中的 `go`。完整的环境准备、目录结构、调试、测试、发布和服务端环境变量说明见 [开发者指南](docs/development.md)。

## Windows 使用方法

运行发布目录中的 `RemoteDesk-v版本号.exe` 后：

1. 在“服务器地址”填写 `wss://你的域名/v1/ws`。两台电脑必须连接同一个服务器。
2. 被控电脑勾选“允许别人通过 ID 和密码控制本机”，输入两次至少 8 位的本机访问密码，再点“保存设置并重连”。
3. 被控电脑保持 RemoteDesk 窗口打开，并把本机设备 ID 和访问密码告诉控制者。
4. 控制电脑输入对方设备 ID 和密码，点“连接”。认证完成后会自动打开远程画面窗口。
5. 点“断开 / 待机”可结束当前控制并重新进入等待连接状态。

服务器地址、设备身份和密码验证材料使用 Windows DPAPI 加密保存；控制别人时输入的对方密码不会保存。软件关闭后设备立即离线，本版本不会开机自动启动。

### 本机安装

构建后会在 `dist\windows-amd64` 生成带版本号的客户端文件，可执行按用户安装脚本，无需管理员权限：

```powershell
.\scripts\install-local.ps1 -Launch
```

安装位置为 `%LOCALAPPDATA%\Programs\RemoteDesk`，并创建桌面和开始菜单快捷方式。

## 本机开发测试

终端 1 启动本地信令服务器：

```powershell
.\.tools\go\bin\go.exe run ./cmd/remotedesk-server
```

仍可通过后台工作模式进行命令行诊断：

```powershell
& "$env:LOCALAPPDATA\Programs\RemoteDesk\RemoteDesk.exe" -worker -server ws://127.0.0.1:8080/v1/ws
```

## 公网服务端

公网服务端只部署 `remotedesk-server`。推荐使用 Docker Compose + Caddy，具体步骤见 [docs/server-deployment.md](docs/server-deployment.md)。

接口：

- `GET /healthz`：存活检查
- `GET /v1/status`：仅返回版本、运行时间、在线设备数和活动会话数
- `GET /v1/ws`：WSS 信令

架构与安全边界见 [docs/architecture.md](docs/architecture.md)。
