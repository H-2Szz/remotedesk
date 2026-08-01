//go:build windows

package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media/samplebuilder"
	"golang.org/x/sys/windows"

	"remotedesk/internal/capture"
	"remotedesk/internal/clientversion"
	"remotedesk/internal/controlproto"
	"remotedesk/internal/identity"
	"remotedesk/internal/localstate"
	"remotedesk/internal/mfdecoder"
	"remotedesk/internal/mfencoder"
	"remotedesk/internal/password"
	"remotedesk/internal/peer"
	"remotedesk/internal/protocol"
	"remotedesk/internal/remote"
	"remotedesk/internal/remoteauth"
	"remotedesk/internal/securestore"
	"remotedesk/internal/session"
	"remotedesk/internal/signalingclient"
	"remotedesk/internal/video"
	"remotedesk/internal/videoproto"
	desktopviewer "remotedesk/internal/viewer"
	"remotedesk/internal/wincapture"
	"remotedesk/internal/wininput"
)

var clientVersion = clientversion.String()

const (
	remoteVideoMaxLatePackets = 256
	remoteVideoMaxWait        = 80 * time.Millisecond
)

var (
	workerUser32                      = windows.NewLazySystemDLL("user32.dll")
	setProcessDPIAwarenessContextProc = workerUser32.NewProc("SetProcessDpiAwarenessContext")
	setProcessDPIAwareProc            = workerUser32.NewProc("SetProcessDPIAware")
)

type application struct {
	manager       *remote.Manager
	state         localstate.State
	store         *localstate.Store
	deviceID      string
	reader        *bufio.Reader
	active        signalingclient.SessionInfo
	binding       string
	hostAuth      *remoteauth.Host
	authenticated bool
	injector      *wininput.Injector
	videoCancel   context.CancelFunc
	videoDone     <-chan struct{}
	videoErrors   chan error
	remoteConfig  *videoproto.Config
	remoteViewer  *desktopviewer.Viewer
	receiveCancel context.CancelFunc
	receiveDone   <-chan struct{}
	receiveTrack  *webrtc.TrackRemote
}

func main() {
	if hasCommandLineArgument("-worker") {
		enableWorkerDPIAwareness()
		if err := runWorker(); err != nil {
			fmt.Fprintf(os.Stderr, "RemoteDesk 错误：%v\n", err)
			os.Exit(1)
		}
		return
	}
	if err := runGUI(); err != nil {
		showGUIError(err)
	}
}

func enableWorkerDPIAwareness() {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 is the HANDLE value -4.
	if err := setProcessDPIAwarenessContextProc.Find(); err == nil {
		if succeeded, _, _ := setProcessDPIAwarenessContextProc.Call(^uintptr(3)); succeeded != 0 {
			return
		}
	}
	if err := setProcessDPIAwareProc.Find(); err == nil {
		setProcessDPIAwareProc.Call()
	}
}

func hasCommandLineArgument(want string) bool {
	for _, argument := range os.Args[1:] {
		if argument == want {
			return true
		}
	}
	return false
}

func runWorker() error {
	defaultServerURL := os.Getenv("REMOTEDESK_SERVER_URL")
	if defaultServerURL == "" {
		defaultServerURL = "ws://127.0.0.1:8080/v1/ws"
	}
	defaultStatePath, err := localstate.DefaultPath()
	if err != nil {
		return err
	}

	serverURL := flag.String("server", "", "WSS 信令服务器地址")
	_ = flag.Bool("worker", false, "作为图形界面的后台连接进程运行")
	statePath := flag.String("state", defaultStatePath, "本地加密状态文件")
	setPassword := flag.Bool("set-password", false, "安全设置或修改本机远程访问密码")
	configureOnly := flag.Bool("configure-only", false, "保存配置后退出")
	targetID := flag.String("connect", "", "连接目标设备 ID")
	resolution := flag.String("resolution", "", "画质：480p、720p 或 1080p")
	fps := flag.Int("fps", 0, "帧率：15 或 30")
	flag.Parse()

	store, err := localstate.NewStore(*statePath, securestore.NewUserProtector())
	if err != nil {
		return err
	}
	state, _, err := store.LoadOrCreate(defaultServerURL)
	if err != nil {
		return err
	}
	changed := false
	if *serverURL != "" && state.ServerURL != *serverURL {
		state.ServerURL = *serverURL
		if err := state.Validate(); err != nil {
			return err
		}
		changed = true
	}
	if *resolution != "" {
		selected := localstate.Resolution(strings.ToLower(strings.TrimSpace(*resolution)))
		if selected != localstate.Resolution480p && selected != localstate.Resolution720p && selected != localstate.Resolution1080p {
			return errors.New("resolution must be 480p, 720p, or 1080p")
		}
		if state.Quality.Resolution != selected {
			state.Quality.Resolution = selected
			changed = true
		}
	}
	if *fps != 0 {
		if *fps != 15 && *fps != 30 {
			return errors.New("fps must be 15 or 30")
		}
		if state.Quality.FPS != *fps {
			state.Quality.FPS = *fps
			changed = true
		}
	}
	reader := bufio.NewReader(os.Stdin)
	if *setPassword {
		first, err := readHiddenLine(reader, "请输入新的远程访问密码（至少 8 个字符）：")
		if err != nil {
			return err
		}
		second, err := readHiddenLine(reader, "请再次输入密码：")
		if err != nil {
			return err
		}
		if first != second {
			return errors.New("两次输入的密码不一致")
		}
		if err := state.SetPassword(first); err != nil {
			return err
		}
		changed = true
		fmt.Println("远程访问密码已安全保存。")
	}
	if changed {
		if err := store.Save(state); err != nil {
			return err
		}
	}
	if *configureOnly {
		return nil
	}

	publicKey, privateKey, err := state.Identity()
	if err != nil {
		return err
	}
	deviceID, err := identity.DeviceID(publicKey)
	if err != nil {
		return err
	}
	formattedID, _ := identity.FormatDeviceID(deviceID)
	fmt.Printf("RemoteDesk 客户端版本：v%s\n", clientVersion)
	fmt.Printf("RemoteDesk 设备 ID：%s\n", formattedID)
	fmt.Printf("画质：%s / %d FPS\n", state.Quality.Resolution, state.Quality.FPS)
	if !state.AcceptConnections || state.PasswordVerifier == "" {
		fmt.Println("本机被控功能尚未启用。请先运行 remotedesk.exe -set-password。")
	}

	connectContext, cancelConnect := context.WithTimeout(context.Background(), 15*time.Second)
	clientConfig := signalingclient.DefaultConfig()
	clientConfig.URL = state.ServerURL
	clientConfig.ClientVersion = clientVersion
	clientConfig.PrivateKey = privateKey
	signalingClient, err := signalingclient.Dial(connectContext, clientConfig)
	cancelConnect()
	if err != nil {
		return fmt.Errorf("连接信令服务器：%w", err)
	}
	iceServers := convertICEServers(signalingClient.ICEServers())
	manager, err := remote.NewManager(signalingClient, remote.Config{ICEServers: iceServers})
	if err != nil {
		signalingClient.Close()
		return err
	}
	defer manager.Close()
	injector, err := wininput.New()
	if err != nil {
		return err
	}
	fmt.Printf("已连接服务器：%s\n", state.ServerURL)
	if len(iceServers) > 0 {
		fmt.Printf("服务器已下发 %d 组 STUN/TURN 配置。\n", len(iceServers))
	}

	app := &application{
		manager:     manager,
		state:       state,
		store:       store,
		deviceID:    deviceID,
		reader:      reader,
		injector:    injector,
		videoErrors: make(chan error, 1),
	}
	defer app.stopVideo()
	defer app.stopRemoteView()
	if *targetID != "" {
		formattedTarget, err := identity.FormatDeviceID(*targetID)
		if err != nil {
			return err
		}
		requestContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, err = manager.RequestSession(requestContext, formattedTarget)
		cancel()
		if err != nil {
			return err
		}
		fmt.Printf("正在连接：%s\n", formattedTarget)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return app.eventLoop(ctx)
}

func (a *application) eventLoop(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-a.manager.Done():
			return errors.New("远程连接管理器已停止")
		case err := <-a.videoErrors:
			fmt.Fprintf(os.Stderr, "视频流错误：%v\n", err)
			a.stopVideo()
			a.stopRemoteView()
			if a.active.ID != "" {
				closeContext, cancel := context.WithTimeout(ctx, 5*time.Second)
				_ = a.manager.CloseSession(closeContext)
				cancel()
			}
		case event := <-a.manager.Events():
			if err := a.handleEvent(ctx, event); err != nil {
				fmt.Fprintf(os.Stderr, "会话错误：%v\n", err)
			}
		}
	}
}

func (a *application) handleEvent(ctx context.Context, event remote.Event) error {
	switch event.Kind {
	case remote.EventError:
		return event.Err
	case remote.EventServerError:
		fmt.Printf("服务器拒绝请求：%s（%s）\n", event.ServerError.Message, event.ServerError.Code)
	case remote.EventSessionStarted:
		a.active = event.Session
		a.authenticated = false
		controllerID := a.deviceID
		targetID := event.Session.PeerID
		if event.Session.Role == session.RoleControlled {
			controllerID = event.Session.PeerID
			targetID = a.deviceID
			if !a.state.AcceptConnections || a.state.PasswordVerifier == "" {
				fmt.Println("收到连接请求，但本机未启用被控功能，已拒绝。")
				closeContext, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				return a.manager.CloseSession(closeContext)
			}
		}
		binding, err := remoteauth.Binding(event.Session.ID, controllerID, targetID)
		if err != nil {
			return err
		}
		a.binding = binding
		if event.Session.Role == session.RoleControlled {
			a.hostAuth, err = remoteauth.NewHost(a.state.PasswordVerifier, binding)
			if err != nil {
				return err
			}
		}
		fmt.Printf("会话已建立，身份：%s，对方：%s\n", event.Session.Role, event.Session.PeerID)
	case remote.EventSessionClosed:
		a.stopVideo()
		a.stopRemoteView()
		fmt.Println("远程会话已结束。")
		a.active = signalingclient.SessionInfo{}
		a.binding = ""
		a.hostAuth = nil
		a.authenticated = false
	case remote.EventPeer:
		return a.handlePeerEvent(ctx, event.Peer)
	}
	return nil
}

func (a *application) handlePeerEvent(ctx context.Context, event peer.Event) error {
	switch event.Kind {
	case peer.EventError:
		return event.Err
	case peer.EventConnectionState:
		fmt.Printf("P2P 状态：%s\n", event.ConnectionState)
		if event.ConnectionState == webrtc.PeerConnectionStateConnected {
			if path, err := a.manager.ConnectionPath(); err == nil {
				fmt.Printf("P2P 传输路径：%s\n", path)
			}
		}
	case peer.EventDataChannelOpen:
		fmt.Println("P2P 控制通道已连接。")
		if a.active.Role == session.RoleControlled && a.hostAuth != nil {
			challenge, err := a.hostAuth.InitialMessage()
			if err != nil {
				return err
			}
			return a.manager.SendControl(ctx, challenge)
		}
	case peer.EventControlMessage:
		return a.handleControlMessage(ctx, event.Data)
	case peer.EventVideoTrack:
		fmt.Println("已收到桌面视频轨道。")
		a.receiveTrack = event.VideoTrack
		if a.remoteConfig == nil {
			return nil
		}
		return a.startRemoteReceiver(event.VideoTrack)
	}
	return nil
}

func (a *application) handleControlMessage(ctx context.Context, data []byte) error {
	if a.authenticated {
		if a.active.Role == session.RoleControlled {
			return a.injector.HandleMessage(data)
		}
		envelope, err := controlproto.Decode(data)
		if err != nil {
			return err
		}
		if envelope.Type != controlproto.TypeVideoConfig {
			return errors.New("控制端收到不支持的会话消息")
		}
		config, err := videoproto.Decode(data)
		if err != nil {
			return err
		}
		return a.prepareRemoteView(config)
	}
	if a.active.Role == session.RoleControlled {
		if a.hostAuth == nil {
			return errors.New("本机认证器未初始化")
		}
		outcome, err := a.hostAuth.HandleProofMessage(data)
		if err != nil {
			return err
		}
		if err := a.manager.SendControl(ctx, outcome.Response); err != nil {
			return err
		}
		if outcome.Accepted {
			a.authenticated = true
			fmt.Println("对方密码验证成功，远程控制已授权。")
			if err := a.startVideo(); err != nil {
				return fmt.Errorf("启动桌面视频流：%w", err)
			}
		}
		if outcome.Disconnect {
			fmt.Println("密码错误次数过多，正在断开会话。")
			return a.manager.CloseSession(ctx)
		}
		return nil
	}

	envelope, err := controlproto.Decode(data)
	if err != nil {
		return err
	}
	switch envelope.Type {
	case controlproto.TypeAuthChallenge:
		challenge, err := remoteauth.ParseChallengeMessage(data)
		if err != nil {
			return err
		}
		return a.promptAndSendProof(ctx, challenge, 0)
	case controlproto.TypeAuthResult:
		result, err := remoteauth.ParseResultMessage(data)
		if err != nil {
			return err
		}
		if result.Accepted {
			a.authenticated = true
			fmt.Println("密码验证成功，P2P 远程控制已授权。")
			return nil
		}
		if result.Disconnect {
			return errors.New("密码错误次数过多，对方已拒绝连接")
		}
		if result.NextChallenge == nil {
			return errors.New("对方未提供下一次密码挑战")
		}
		fmt.Printf("密码错误，请在 %.1f 秒后重试。\n", float64(result.RetryAfterMS)/1000)
		return a.promptAndSendProof(ctx, *result.NextChallenge, time.Duration(result.RetryAfterMS)*time.Millisecond)
	default:
		return errors.New("认证完成前收到不允许的控制消息")
	}
}

func (a *application) startVideo() error {
	if a.active.Role != session.RoleControlled || !a.authenticated {
		return errors.New("桌面视频流需要已认证的被控会话")
	}
	if a.videoCancel != nil {
		return nil
	}
	verticalPixels, err := resolutionHeight(a.state.Quality.Resolution)
	if err != nil {
		return err
	}
	capturer, err := wincapture.New(verticalPixels)
	if err != nil {
		return err
	}
	width, height := capturer.Dimensions()
	colorMatrix := video.ColorMatrixForHeight(height)
	bitrate := mfencoder.DefaultBitrate(height)
	encoder, err := mfencoder.New(mfencoder.Config{
		Width:   width,
		Height:  height,
		FPS:     a.state.Quality.FPS,
		Bitrate: bitrate,
	})
	if err != nil {
		_ = capturer.Close()
		return err
	}
	configMessage, err := videoproto.Encode(videoproto.Config{
		Width:       width,
		Height:      height,
		FPS:         a.state.Quality.FPS,
		ColorMatrix: string(colorMatrix),
	})
	if err != nil {
		_ = encoder.Close()
		_ = capturer.Close()
		return err
	}
	configContext, cancelConfig := context.WithTimeout(context.Background(), 5*time.Second)
	err = a.manager.SendControl(configContext, configMessage)
	cancelConfig()
	if err != nil {
		_ = encoder.Close()
		_ = capturer.Close()
		return fmt.Errorf("发送视频参数：%w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.videoCancel = cancel
	a.videoDone = done
	go a.runVideo(ctx, done, capturer, encoder, colorMatrix)
	fmt.Printf("桌面视频流已启动：%dx%d / %d FPS / %s / %.1f Mbps\n", width, height, a.state.Quality.FPS, colorMatrix, float64(bitrate)/1_000_000)
	return nil
}

func (a *application) runVideo(ctx context.Context, done chan<- struct{}, capturer *wincapture.Capturer, encoder *mfencoder.Encoder, colorMatrix video.ColorMatrix) {
	defer close(done)
	pipelineContext, cancelPipeline := context.WithCancel(ctx)
	frames := make(chan capture.Frame, 1)
	availableBuffers := make(chan []byte, 2)
	for range 2 {
		availableBuffers <- nil
	}
	captureResult := make(chan error, 1)
	go captureFrames(pipelineContext, capturer, a.state.Quality.FPS, availableBuffers, frames, captureResult)
	defer func() {
		cancelPipeline()
		<-captureResult
		_ = encoder.Close()
		_ = capturer.Close()
	}()

	var nv12 []byte
	for {
		select {
		case <-pipelineContext.Done():
			return
		case err := <-captureResult:
			if err != nil && !errors.Is(err, context.Canceled) {
				a.reportVideoError(err)
			}
			captureResult <- err
			return
		case frame := <-frames:
			var err error
			nv12, err = video.BGRAtoNV12WithMatrix(nv12, frame, colorMatrix)
			recycleCaptureBuffer(availableBuffers, frame.BGRA)
			if err != nil {
				a.reportVideoError(err)
				return
			}
			samples, err := encoder.Encode(pipelineContext, nv12)
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					a.reportVideoError(err)
				}
				return
			}
			for _, sample := range samples {
				if err := a.manager.WriteH264Sample(sample.Data, sample.Duration); err != nil {
					a.reportVideoError(err)
					return
				}
			}
		}
	}
}

type frameCapturer interface {
	CaptureInto([]byte) (capture.Frame, error)
}

func captureFrames(ctx context.Context, capturer frameCapturer, fps int, availableBuffers chan []byte, frames chan capture.Frame, result chan<- error) {
	interval := time.Second / time.Duration(fps)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	finish := func(err error) {
		select {
		case result <- err:
		default:
		}
	}
	for {
		var buffer []byte
		select {
		case <-ctx.Done():
			finish(ctx.Err())
			return
		case buffer = <-availableBuffers:
		}
		frame, err := capturer.CaptureInto(buffer)
		if err != nil {
			finish(err)
			return
		}
		if !queueLatestFrame(ctx, frames, availableBuffers, frame) {
			finish(ctx.Err())
			return
		}
		select {
		case <-ctx.Done():
			finish(ctx.Err())
			return
		case <-ticker.C:
		}
	}
}

func queueLatestFrame(ctx context.Context, frames chan capture.Frame, availableBuffers chan []byte, frame capture.Frame) bool {
	select {
	case frames <- frame:
		return true
	default:
	}

	select {
	case stale := <-frames:
		recycleCaptureBuffer(availableBuffers, stale.BGRA)
	default:
	}

	select {
	case <-ctx.Done():
		recycleCaptureBuffer(availableBuffers, frame.BGRA)
		return false
	case frames <- frame:
		return true
	}
}

func recycleCaptureBuffer(availableBuffers chan []byte, buffer []byte) {
	select {
	case availableBuffers <- buffer:
	default:
	}
}

func (a *application) reportVideoError(err error) {
	select {
	case a.videoErrors <- err:
	default:
	}
}

func (a *application) stopVideo() {
	if a.videoCancel == nil {
		return
	}
	a.videoCancel()
	<-a.videoDone
	a.videoCancel = nil
	a.videoDone = nil
}

func (a *application) prepareRemoteView(config videoproto.Config) error {
	if a.active.Role != session.RoleControlling || !a.authenticated {
		return errors.New("远程画面参数只能用于已认证的控制端会话")
	}
	if a.remoteViewer != nil || a.remoteConfig != nil {
		return errors.New("远程画面已经初始化")
	}
	remoteViewer, err := desktopviewer.New(desktopviewer.Config{
		Width:       config.Width,
		Height:      config.Height,
		Title:       fmt.Sprintf("RemoteDesk v%s - %s", clientVersion, a.active.PeerID),
		ColorMatrix: video.ColorMatrix(config.ColorMatrix),
		OnInput: func(data []byte) error {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			return a.manager.SendControl(ctx, data)
		},
	})
	if err != nil {
		return err
	}
	configCopy := config
	a.remoteConfig = &configCopy
	a.remoteViewer = remoteViewer
	fmt.Printf("远程画面窗口已准备：%dx%d / %d FPS / %s\n", config.Width, config.Height, config.FPS, config.ColorMatrix)
	if a.receiveTrack != nil {
		return a.startRemoteReceiver(a.receiveTrack)
	}
	return nil
}

func (a *application) startRemoteReceiver(track *webrtc.TrackRemote) error {
	if track == nil || a.remoteConfig == nil || a.remoteViewer == nil {
		return errors.New("远程视频轨道或画面参数尚未准备")
	}
	if a.receiveCancel != nil {
		return nil
	}
	decoder, err := mfdecoder.New(mfdecoder.Config{
		Width:  a.remoteConfig.Width,
		Height: a.remoteConfig.Height,
		FPS:    a.remoteConfig.FPS,
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.receiveCancel = cancel
	a.receiveDone = done
	a.receiveTrack = track
	go a.runRemoteReceiver(ctx, done, track, decoder, a.remoteViewer)
	go a.watchRemoteViewer(ctx, a.remoteViewer)
	_ = a.manager.RequestKeyFrame(uint32(track.SSRC()))
	return nil
}

func (a *application) runRemoteReceiver(ctx context.Context, done chan<- struct{}, track *webrtc.TrackRemote, decoder *mfdecoder.Decoder, remoteViewer *desktopviewer.Viewer) {
	defer close(done)
	defer decoder.Close()
	clockRate := track.Codec().ClockRate
	if clockRate == 0 {
		clockRate = 90000
	}
	builder := samplebuilder.New(
		remoteVideoMaxLatePackets,
		&codecs.H264Packet{},
		clockRate,
		samplebuilder.WithMaxTimeDelay(remoteVideoMaxWait),
	)
	for {
		if err := track.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			a.reportVideoError(err)
			return
		}
		packet, _, err := track.ReadRTP()
		if err != nil {
			select {
			case <-ctx.Done():
				return
			default:
			}
			if networkError, ok := err.(net.Error); ok && networkError.Timeout() {
				continue
			}
			a.reportVideoError(err)
			return
		}
		builder.Push(packet)
		for {
			sample := builder.Pop()
			if sample == nil {
				break
			}
			if sample.PrevDroppedPackets > 0 {
				_ = a.manager.RequestKeyFrame(uint32(track.SSRC()))
			}
			if len(sample.Data) == 0 {
				continue
			}
			frames, err := decoder.Decode(ctx, sample.Data, sample.Duration)
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					a.reportVideoError(err)
				}
				return
			}
			for _, frame := range frames {
				if err := remoteViewer.ShowNV12(frame.Width, frame.Height, frame.Stride, frame.NV12); err != nil {
					a.reportVideoError(err)
					return
				}
			}
		}
	}
}

func (a *application) watchRemoteViewer(ctx context.Context, remoteViewer *desktopviewer.Viewer) {
	select {
	case <-ctx.Done():
		return
	case err := <-remoteViewer.Errors():
		a.reportVideoError(err)
	case <-remoteViewer.Done():
		select {
		case <-ctx.Done():
			return
		default:
			a.reportVideoError(errors.New("远程画面窗口已关闭"))
		}
	}
}

func (a *application) stopRemoteView() {
	if a.receiveCancel != nil {
		a.receiveCancel()
		if a.receiveTrack != nil {
			_ = a.receiveTrack.SetReadDeadline(time.Now())
		}
		<-a.receiveDone
		a.receiveCancel = nil
		a.receiveDone = nil
	}
	if a.remoteViewer != nil {
		_ = a.remoteViewer.Close()
		a.remoteViewer = nil
	}
	a.remoteConfig = nil
	a.receiveTrack = nil
}

func resolutionHeight(value localstate.Resolution) (int, error) {
	switch value {
	case localstate.Resolution480p:
		return 480, nil
	case localstate.Resolution720p:
		return 720, nil
	case localstate.Resolution1080p:
		return 1080, nil
	default:
		return 0, errors.New("不支持的桌面分辨率")
	}
}

func convertICEServers(values []protocol.ICEServer) []webrtc.ICEServer {
	result := make([]webrtc.ICEServer, 0, len(values))
	for _, value := range values {
		result = append(result, webrtc.ICEServer{
			URLs:       append([]string(nil), value.URLs...),
			Username:   value.Username,
			Credential: value.Credential,
		})
	}
	return result
}

func (a *application) promptAndSendProof(ctx context.Context, challenge password.ProofChallenge, delay time.Duration) error {
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	candidate, err := readHiddenLine(a.reader, "请输入对方电脑的远程访问密码：")
	if err != nil {
		return err
	}
	proof, err := remoteauth.BuildProofMessage(challenge, candidate, a.binding)
	if err != nil {
		return err
	}
	return a.manager.SendControl(ctx, proof)
}

func readHiddenLine(reader *bufio.Reader, prompt string) (string, error) {
	fmt.Print(prompt)
	var originalMode uint32
	consoleMode := windows.GetConsoleMode(windows.Stdin, &originalMode) == nil
	if consoleMode {
		if err := windows.SetConsoleMode(windows.Stdin, originalMode&^windows.ENABLE_ECHO_INPUT); err != nil {
			return "", err
		}
		defer windows.SetConsoleMode(windows.Stdin, originalMode)
	}
	line, err := reader.ReadString('\n')
	fmt.Println()
	if err != nil {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}
