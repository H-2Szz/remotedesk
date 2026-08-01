//go:build windows

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"remotedesk/internal/identity"
	"remotedesk/internal/localstate"
	"remotedesk/internal/securestore"
)

const (
	guiWindowWidth  = 760
	guiWindowHeight = 760

	guiWSOverlapped  = 0x00000000
	guiWSCaption     = 0x00C00000
	guiWSSysMenu     = 0x00080000
	guiWSMinimizeBox = 0x00020000
	guiWSChild       = 0x40000000
	guiWSVisible     = 0x10000000
	guiWSTabStop     = 0x00010000
	guiWSVScroll     = 0x00200000
	guiWSClipChild   = 0x02000000

	guiWSExClientEdge = 0x00000200

	guiESLeft        = 0x0000
	guiESPassword    = 0x0020
	guiESAutoHScroll = 0x0080
	guiESReadOnly    = 0x0800
	guiESMultiline   = 0x0004
	guiESAutoVScroll = 0x0040

	guiBSPushButton    = 0x0000
	guiBSDefaultButton = 0x0001
	guiBSGroupBox      = 0x0007
	guiBSAutoCheckbox  = 0x0003

	guiCBSDropDownList = 0x0003

	guiCWUseDefault = 0x80000000
	guiSWShow       = 5
	guiColorWindow  = 5
	guiIDCArrow     = 32512

	guiWMDestroy      = 0x0002
	guiWMClose        = 0x0010
	guiWMCommand      = 0x0111
	guiWMSetFont      = 0x0030
	guiWMSetText      = 0x000C
	guiWMApp          = 0x8000
	guiWMApplyUpdates = guiWMApp + 1
	guiBMGetCheck     = 0x00F0
	guiBMSetCheck     = 0x00F1
	guiBSTChecked     = 1
	guiCBAddString    = 0x0143
	guiCBGetCurSel    = 0x0147
	guiCBSetCurSel    = 0x014E
	guiEMSetSel       = 0x00B1
	guiEMScrollCaret  = 0x00B7
	guiEMSetLimitText = 0x00C5
	guiBNClicked      = 0
	guiDefaultGUIFont = 17
	guiMBIconError    = 0x00000010
	guiCFUnicodeText  = 13
	guiGMEMMoveable   = 0x0002

	guiIDCopyDevice = 1001
	guiIDAccept     = 1002
	guiIDSave       = 1003
	guiIDConnect    = 1004
	guiIDDisconnect = 1005
)

var (
	guiUser32                  = windows.NewLazySystemDLL("user32.dll")
	guiKernel32                = windows.NewLazySystemDLL("kernel32.dll")
	guiGDI32                   = windows.NewLazySystemDLL("gdi32.dll")
	guiRegisterClassExProc     = guiUser32.NewProc("RegisterClassExW")
	guiCreateWindowExProc      = guiUser32.NewProc("CreateWindowExW")
	guiDefWindowProc           = guiUser32.NewProc("DefWindowProcW")
	guiShowWindowProc          = guiUser32.NewProc("ShowWindow")
	guiUpdateWindowProc        = guiUser32.NewProc("UpdateWindow")
	guiGetMessageProc          = guiUser32.NewProc("GetMessageW")
	guiTranslateMessageProc    = guiUser32.NewProc("TranslateMessage")
	guiDispatchMessageProc     = guiUser32.NewProc("DispatchMessageW")
	guiPostMessageProc         = guiUser32.NewProc("PostMessageW")
	guiPostQuitMessageProc     = guiUser32.NewProc("PostQuitMessage")
	guiDestroyWindowProc       = guiUser32.NewProc("DestroyWindow")
	guiSendMessageProc         = guiUser32.NewProc("SendMessageW")
	guiSetWindowTextProc       = guiUser32.NewProc("SetWindowTextW")
	guiGetWindowTextProc       = guiUser32.NewProc("GetWindowTextW")
	guiGetWindowTextLengthProc = guiUser32.NewProc("GetWindowTextLengthW")
	guiEnableWindowProc        = guiUser32.NewProc("EnableWindow")
	guiLoadCursorProc          = guiUser32.NewProc("LoadCursorW")
	guiMessageBoxProc          = guiUser32.NewProc("MessageBoxW")
	guiOpenClipboardProc       = guiUser32.NewProc("OpenClipboard")
	guiCloseClipboardProc      = guiUser32.NewProc("CloseClipboard")
	guiEmptyClipboardProc      = guiUser32.NewProc("EmptyClipboard")
	guiSetClipboardDataProc    = guiUser32.NewProc("SetClipboardData")
	guiGetModuleHandleProc     = guiKernel32.NewProc("GetModuleHandleW")
	guiGlobalAllocProc         = guiKernel32.NewProc("GlobalAlloc")
	guiGlobalLockProc          = guiKernel32.NewProc("GlobalLock")
	guiGlobalUnlockProc        = guiKernel32.NewProc("GlobalUnlock")
	guiGlobalFreeProc          = guiKernel32.NewProc("GlobalFree")
	guiCopyMemoryProc          = guiKernel32.NewProc("RtlMoveMemory")
	guiGetStockObjectProc      = guiGDI32.NewProc("GetStockObject")
	guiClassName, _            = windows.UTF16PtrFromString("RemoteDesk.MainWindow.v1")
	guiWindowProcedure         = syscall.NewCallback(guiWindowProc)
	guiRegisterOnce            sync.Once
	guiRegisterError           error
	guiWindows                 sync.Map
)

type guiPoint struct {
	X int32
	Y int32
}

type guiMessage struct {
	Window  uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Point   guiPoint
	Private uint32
}

type guiWindowClass struct {
	Size        uint32
	Style       uint32
	WindowProc  uintptr
	ClassExtra  int32
	WindowExtra int32
	Instance    uintptr
	Icon        uintptr
	Cursor      uintptr
	Background  uintptr
	MenuName    *uint16
	ClassName   *uint16
	IconSmall   uintptr
}

type guiSettings struct {
	ServerURL         string
	Resolution        localstate.Resolution
	FPS               int
	AcceptConnections bool
	Password          string
	ConfirmPassword   string
}

type guiCallbacks struct {
	Save       func(guiSettings)
	Connect    func(targetID, password string)
	Disconnect func()
}

type guiWindow struct {
	hwnd            uintptr
	font            uintptr
	deviceID        string
	callbacks       guiCallbacks
	serverEdit      uintptr
	deviceIDEdit    uintptr
	acceptCheck     uintptr
	passwordEdit    uintptr
	confirmEdit     uintptr
	targetIDEdit    uintptr
	targetPassEdit  uintptr
	resolutionCombo uintptr
	fpsCombo        uintptr
	saveButton      uintptr
	connectButton   uintptr
	disconnectBtn   uintptr
	statusLabel     uintptr
	logEdit         uintptr
	updateQueue     chan func()
	logLines        []string
}

type guiApp struct {
	store       *localstate.Store
	stateMu     sync.RWMutex
	state       localstate.State
	deviceID    string
	window      *guiWindow
	operationMu sync.Mutex
	workerMu    sync.Mutex
	worker      *guiWorker
	nextWorker  uint64
}

type guiWorker struct {
	id      uint64
	command *exec.Cmd
	stdin   io.WriteCloser
	done    chan struct{}
}

func runGUI() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	defaultServerURL := os.Getenv("REMOTEDESK_SERVER_URL")
	if defaultServerURL == "" {
		defaultServerURL = "ws://127.0.0.1:8080/v1/ws"
	}
	statePath, err := localstate.DefaultPath()
	if err != nil {
		return err
	}
	store, err := localstate.NewStore(statePath, securestore.NewUserProtector())
	if err != nil {
		return err
	}
	state, _, err := store.LoadOrCreate(defaultServerURL)
	if err != nil {
		return err
	}
	deviceID, err := state.DeviceID()
	if err != nil {
		return err
	}
	formattedID, err := identity.FormatDeviceID(deviceID)
	if err != nil {
		return err
	}

	app := &guiApp{store: store, state: state, deviceID: deviceID}
	window, err := newGUIWindow(formattedID, state, guiCallbacks{
		Save:       app.saveSettings,
		Connect:    app.connectTarget,
		Disconnect: app.disconnectSession,
	})
	if err != nil {
		return err
	}
	app.window = window
	window.postLog("客户端已启动。程序保持打开时，别人才能通过 ID 和密码连接本机。")
	go func() {
		app.operationMu.Lock()
		defer app.operationMu.Unlock()
		app.restartWorker("", "")
	}()
	defer app.stopWorker()
	return window.run()
}

func showGUIError(err error) {
	if err == nil {
		return
	}
	title := guiUTF16(fmt.Sprintf("RemoteDesk v%s", clientVersion))
	message := guiUTF16("RemoteDesk 无法启动：\r\n" + err.Error())
	guiMessageBoxProc.Call(0, uintptr(unsafe.Pointer(message)), uintptr(unsafe.Pointer(title)), guiMBIconError)
}

func (a *guiApp) saveSettings(settings guiSettings) {
	go func() {
		a.operationMu.Lock()
		defer a.operationMu.Unlock()
		a.window.postBusy(true)
		defer a.window.postBusy(false)

		serverURL, err := normalizeServerURL(settings.ServerURL)
		if err != nil {
			a.window.postStatus("设置未保存：服务器地址格式不正确")
			a.window.postLog("设置错误：" + err.Error())
			return
		}
		if settings.Password != settings.ConfirmPassword {
			a.window.postStatus("设置未保存：两次密码不一致")
			return
		}

		a.stateMu.RLock()
		next := a.state
		a.stateMu.RUnlock()
		next.ServerURL = serverURL
		next.Quality.Resolution = settings.Resolution
		next.Quality.FPS = settings.FPS
		if settings.Password != "" {
			if err := next.SetPassword(settings.Password); err != nil {
				a.window.postStatus("设置未保存：" + err.Error())
				return
			}
		}
		next.AcceptConnections = settings.AcceptConnections
		if next.AcceptConnections && next.PasswordVerifier == "" {
			a.window.postStatus("请先设置至少 8 位的本机访问密码")
			return
		}
		if err := next.Validate(); err != nil {
			a.window.postStatus("设置未保存：" + err.Error())
			return
		}

		a.stopWorker()
		if err := a.store.Save(next); err != nil {
			a.window.postStatus("设置保存失败")
			a.window.postLog("保存本机加密配置失败：" + err.Error())
			a.startWorker("", "")
			return
		}
		a.stateMu.Lock()
		a.state = next
		a.stateMu.Unlock()
		a.window.postServerURL(serverURL)
		a.window.postClearPasswords()
		a.window.postLog(fmt.Sprintf("设置已保存：%s，%s / %d FPS。", serverURL, next.Quality.Resolution, next.Quality.FPS))
		a.window.postStatus("设置已保存，正在重新连接服务器…")
		a.startWorker("", "")
	}()
}

func (a *guiApp) connectTarget(targetID, targetPassword string) {
	go func() {
		a.operationMu.Lock()
		defer a.operationMu.Unlock()
		a.window.postBusy(true)
		defer a.window.postBusy(false)

		formattedTarget, err := identity.FormatDeviceID(targetID)
		if err != nil {
			a.window.postStatus("请输入正确的 16 位目标设备 ID")
			return
		}
		if formattedTarget == a.formattedDeviceID() {
			a.window.postStatus("不能连接本机自己的设备 ID")
			return
		}
		if targetPassword == "" {
			a.window.postStatus("请输入对方电脑的访问密码")
			return
		}

		a.stateMu.Lock()
		next := a.state
		next.LastTargetID = formattedTarget
		a.stateMu.Unlock()
		if err := a.store.Save(next); err != nil {
			a.window.postStatus("无法保存最近连接的设备 ID")
			a.window.postLog("保存配置失败：" + err.Error())
			return
		}
		a.stateMu.Lock()
		a.state = next
		a.stateMu.Unlock()

		a.window.postClearTargetPassword()
		a.window.postStatus("正在连接 " + formattedTarget + "…")
		a.restartWorker(formattedTarget, targetPassword)
	}()
}

func (a *guiApp) disconnectSession() {
	go func() {
		a.operationMu.Lock()
		defer a.operationMu.Unlock()
		a.window.postBusy(true)
		defer a.window.postBusy(false)
		a.window.postStatus("正在断开当前会话并返回待机…")
		a.restartWorker("", "")
	}()
}

func (a *guiApp) formattedDeviceID() string {
	formatted, _ := identity.FormatDeviceID(a.deviceID)
	return formatted
}

func (a *guiApp) restartWorker(targetID, password string) {
	a.stopWorker()
	a.startWorker(targetID, password)
}

func (a *guiApp) startWorker(targetID, password string) {
	executable, err := os.Executable()
	if err != nil {
		a.window.postStatus("无法找到客户端程序")
		a.window.postLog(err.Error())
		return
	}
	arguments := []string{"-worker"}
	if targetID != "" {
		arguments = append(arguments, "-connect", targetID)
	}
	command := exec.Command(executable, arguments...)
	// This executable is linked as a Windows GUI application, so the worker has
	// no console window. Setting STARTF_USESHOWWINDOW/SW_HIDE here would also
	// hide the worker's first top-level window: the remote desktop viewer.
	stdin, err := command.StdinPipe()
	if err != nil {
		a.window.postLog("创建后台输入通道失败：" + err.Error())
		return
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		stdin.Close()
		a.window.postLog("创建后台输出通道失败：" + err.Error())
		return
	}
	stderr, err := command.StderrPipe()
	if err != nil {
		stdin.Close()
		a.window.postLog("创建后台错误通道失败：" + err.Error())
		return
	}
	if err := command.Start(); err != nil {
		stdin.Close()
		a.window.postStatus("后台连接进程启动失败")
		a.window.postLog(err.Error())
		return
	}

	a.workerMu.Lock()
	a.nextWorker++
	worker := &guiWorker{id: a.nextWorker, command: command, stdin: stdin, done: make(chan struct{})}
	a.worker = worker
	a.workerMu.Unlock()

	if targetID == "" {
		a.window.postStatus("正在连接服务器…")
	} else {
		writer := bufio.NewWriter(stdin)
		for range 3 {
			_, _ = fmt.Fprintln(writer, password)
		}
		_ = writer.Flush()
	}
	go a.scanWorkerOutput(worker, stdout)
	go a.scanWorkerOutput(worker, stderr)
	go a.waitWorker(worker)
}

func (a *guiApp) stopWorker() {
	a.workerMu.Lock()
	worker := a.worker
	a.worker = nil
	a.workerMu.Unlock()
	if worker == nil {
		return
	}
	_ = worker.stdin.Close()
	if worker.command.Process != nil {
		_ = worker.command.Process.Kill()
	}
	<-worker.done
}

func (a *guiApp) scanWorkerOutput(worker *guiWorker, reader io.Reader) {
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !a.isCurrentWorker(worker) {
			continue
		}
		a.window.postLog(line)
		a.updateStatusFromWorkerLine(line)
	}
	if err := scanner.Err(); err != nil && a.isCurrentWorker(worker) {
		a.window.postLog("读取后台状态失败：" + err.Error())
	}
}

func (a *guiApp) waitWorker(worker *guiWorker) {
	err := worker.command.Wait()
	close(worker.done)
	if !a.isCurrentWorker(worker) {
		return
	}
	a.workerMu.Lock()
	if a.worker == worker {
		a.worker = nil
	}
	a.workerMu.Unlock()
	if err != nil {
		a.window.postStatus("未连接，请检查服务器地址或查看运行信息")
	} else {
		a.window.postStatus("后台连接已停止")
	}
}

func (a *guiApp) isCurrentWorker(worker *guiWorker) bool {
	a.workerMu.Lock()
	defer a.workerMu.Unlock()
	return a.worker == worker
}

func (a *guiApp) updateStatusFromWorkerLine(line string) {
	switch {
	case strings.Contains(line, "已连接服务器"):
		a.window.postStatus("在线，正在等待远程连接")
	case strings.Contains(line, "正在连接："):
		a.window.postStatus("正在建立 P2P 连接…")
	case strings.Contains(line, "P2P 状态：connected"):
		a.window.postStatus("P2P 已连接，正在验证密码…")
	case strings.Contains(line, "密码验证成功，P2P"):
		a.window.postStatus("已连接，远程画面即将打开")
	case strings.Contains(line, "对方密码验证成功"):
		a.window.postStatus("本机正在被远程控制")
	case strings.Contains(line, "远程会话已结束"):
		a.window.postStatus("在线，正在等待远程连接")
	case strings.Contains(line, "密码错误次数过多"):
		a.window.postStatus("连接失败：密码错误次数过多")
	case strings.Contains(line, "RemoteDesk 错误"):
		a.window.postStatus("连接失败，请检查服务器设置")
	}
}

func normalizeServerURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("服务器地址不能为空")
	}
	switch {
	case strings.HasPrefix(value, "https://"):
		value = "wss://" + strings.TrimPrefix(value, "https://")
	case strings.HasPrefix(value, "http://"):
		value = "ws://" + strings.TrimPrefix(value, "http://")
	case !strings.Contains(value, "://"):
		value = "wss://" + value
	}
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "ws" && parsed.Scheme != "wss") || parsed.Host == "" {
		return "", errors.New("请输入 wss://域名/v1/ws，或测试用的 ws://IP:端口/v1/ws")
	}
	if parsed.User != nil || parsed.Fragment != "" {
		return "", errors.New("服务器地址不能包含账号或片段")
	}
	if parsed.Path == "" || parsed.Path == "/" {
		parsed.Path = "/v1/ws"
	}
	return parsed.String(), nil
}

func newGUIWindow(deviceID string, state localstate.State, callbacks guiCallbacks) (*guiWindow, error) {
	if err := registerGUIWindowClass(); err != nil {
		return nil, err
	}
	instance, _, callErr := guiGetModuleHandleProc.Call(0)
	if instance == 0 {
		return nil, fmt.Errorf("GetModuleHandleW: %w", callErr)
	}
	title := guiUTF16(fmt.Sprintf("RemoteDesk 远程桌面 v%s", clientVersion))
	style := uint32(guiWSOverlapped | guiWSCaption | guiWSSysMenu | guiWSMinimizeBox | guiWSClipChild)
	hwnd, _, callErr := guiCreateWindowExProc.Call(
		0,
		uintptr(unsafe.Pointer(guiClassName)),
		uintptr(unsafe.Pointer(title)),
		uintptr(style),
		guiCWUseDefault,
		guiCWUseDefault,
		guiWindowWidth,
		guiWindowHeight,
		0,
		0,
		instance,
		0,
	)
	if hwnd == 0 {
		return nil, fmt.Errorf("CreateWindowExW: %w", callErr)
	}
	font, _, _ := guiGetStockObjectProc.Call(guiDefaultGUIFont)
	window := &guiWindow{
		hwnd:        hwnd,
		font:        font,
		deviceID:    deviceID,
		callbacks:   callbacks,
		updateQueue: make(chan func(), 256),
	}
	guiWindows.Store(hwnd, window)
	if err := window.createControls(state); err != nil {
		guiWindows.Delete(hwnd)
		guiDestroyWindowProc.Call(hwnd)
		return nil, err
	}
	guiShowWindowProc.Call(hwnd, guiSWShow)
	guiUpdateWindowProc.Call(hwnd)
	return window, nil
}

func (w *guiWindow) createControls(state localstate.State) error {
	if _, err := w.control("BUTTON", "本机远程访问", 16, 14, 716, 182, guiBSGroupBox, 0, 0); err != nil {
		return err
	}
	if _, err := w.control("STATIC", "本机设备 ID", 36, 45, 100, 24, 0, 0, 0); err != nil {
		return err
	}
	deviceIDEdit, err := w.control("EDIT", w.deviceID, 140, 41, 420, 28, guiESReadOnly|guiESAutoHScroll, guiWSExClientEdge, 0)
	if err != nil {
		return err
	}
	w.deviceIDEdit = deviceIDEdit
	if _, err := w.control("BUTTON", "复制 ID", 575, 40, 125, 30, guiBSPushButton|guiWSTabStop, 0, guiIDCopyDevice); err != nil {
		return err
	}
	accept, err := w.control("BUTTON", "允许别人通过 ID 和密码控制本机（仅在本软件打开时）", 36, 80, 630, 26, guiBSAutoCheckbox|guiWSTabStop, 0, guiIDAccept)
	if err != nil {
		return err
	}
	w.acceptCheck = accept
	if state.AcceptConnections {
		guiSendMessageProc.Call(accept, guiBMSetCheck, guiBSTChecked, 0)
	}
	if _, err := w.control("STATIC", "本机访问密码", 36, 119, 100, 24, 0, 0, 0); err != nil {
		return err
	}
	passwordEdit, err := w.control("EDIT", "", 140, 115, 210, 28, guiESPassword|guiESAutoHScroll|guiWSTabStop, guiWSExClientEdge, 0)
	if err != nil {
		return err
	}
	w.passwordEdit = passwordEdit
	if _, err := w.control("STATIC", "再次输入", 370, 119, 75, 24, 0, 0, 0); err != nil {
		return err
	}
	confirmEdit, err := w.control("EDIT", "", 450, 115, 250, 28, guiESPassword|guiESAutoHScroll|guiWSTabStop, guiWSExClientEdge, 0)
	if err != nil {
		return err
	}
	w.confirmEdit = confirmEdit
	if _, err := w.control("STATIC", "密码留空表示不修改；新密码至少 8 位。", 140, 151, 420, 22, 0, 0, 0); err != nil {
		return err
	}

	if _, err := w.control("BUTTON", "连接另一台电脑", 16, 205, 716, 156, guiBSGroupBox, 0, 0); err != nil {
		return err
	}
	if _, err := w.control("STATIC", "目标设备 ID", 36, 239, 100, 24, 0, 0, 0); err != nil {
		return err
	}
	targetEdit, err := w.control("EDIT", state.LastTargetID, 140, 235, 560, 28, guiESAutoHScroll|guiWSTabStop, guiWSExClientEdge, 0)
	if err != nil {
		return err
	}
	w.targetIDEdit = targetEdit
	guiSendMessageProc.Call(targetEdit, guiEMSetLimitText, 24, 0)
	if _, err := w.control("STATIC", "对方访问密码", 36, 278, 100, 24, 0, 0, 0); err != nil {
		return err
	}
	targetPass, err := w.control("EDIT", "", 140, 274, 300, 28, guiESPassword|guiESAutoHScroll|guiWSTabStop, guiWSExClientEdge, 0)
	if err != nil {
		return err
	}
	w.targetPassEdit = targetPass
	connectButton, err := w.control("BUTTON", "连接", 455, 272, 115, 32, guiBSDefaultButton|guiWSTabStop, 0, guiIDConnect)
	if err != nil {
		return err
	}
	w.connectButton = connectButton
	disconnectButton, err := w.control("BUTTON", "断开 / 待机", 585, 272, 115, 32, guiBSPushButton|guiWSTabStop, 0, guiIDDisconnect)
	if err != nil {
		return err
	}
	w.disconnectBtn = disconnectButton
	if _, err := w.control("STATIC", "连接成功后会自动打开独立的远程画面窗口；同一时间只允许一个控制者。", 140, 316, 560, 24, 0, 0, 0); err != nil {
		return err
	}

	if _, err := w.control("BUTTON", "服务器与画质", 16, 370, 716, 150, guiBSGroupBox, 0, 0); err != nil {
		return err
	}
	if _, err := w.control("STATIC", "服务器地址", 36, 404, 100, 24, 0, 0, 0); err != nil {
		return err
	}
	serverEdit, err := w.control("EDIT", state.ServerURL, 140, 400, 560, 28, guiESAutoHScroll|guiWSTabStop, guiWSExClientEdge, 0)
	if err != nil {
		return err
	}
	w.serverEdit = serverEdit
	if _, err := w.control("STATIC", "画质", 36, 443, 50, 24, 0, 0, 0); err != nil {
		return err
	}
	resolutionCombo, err := w.control("COMBOBOX", "", 90, 439, 135, 180, guiCBSDropDownList|guiWSTabStop|guiWSVScroll, guiWSExClientEdge, 0)
	if err != nil {
		return err
	}
	w.resolutionCombo = resolutionCombo
	w.addComboValues(resolutionCombo, []string{"480p", "720p", "1080p"}, string(state.Quality.Resolution))
	if _, err := w.control("STATIC", "帧率", 250, 443, 50, 24, 0, 0, 0); err != nil {
		return err
	}
	fpsCombo, err := w.control("COMBOBOX", "", 305, 439, 105, 120, guiCBSDropDownList|guiWSTabStop|guiWSVScroll, guiWSExClientEdge, 0)
	if err != nil {
		return err
	}
	w.fpsCombo = fpsCombo
	w.addComboValues(fpsCombo, []string{"15 FPS", "30 FPS"}, strconv.Itoa(state.Quality.FPS)+" FPS")
	saveButton, err := w.control("BUTTON", "保存设置并重连", 475, 437, 225, 33, guiBSPushButton|guiWSTabStop, 0, guiIDSave)
	if err != nil {
		return err
	}
	w.saveButton = saveButton
	if _, err := w.control("STATIC", "正式使用建议填写 wss://你的域名/v1/ws；公网 IP 测试可填写 ws://IP:8080/v1/ws。", 36, 480, 664, 24, 0, 0, 0); err != nil {
		return err
	}

	statusLabel, err := w.control("STATIC", "状态：正在启动…", 18, 535, 714, 27, 0, 0, 0)
	if err != nil {
		return err
	}
	w.statusLabel = statusLabel
	logEdit, err := w.control("EDIT", "", 18, 566, 714, 115, guiESReadOnly|guiESMultiline|guiESAutoVScroll|guiWSVScroll, guiWSExClientEdge, 0)
	if err != nil {
		return err
	}
	w.logEdit = logEdit
	if _, err := w.control("STATIC", "提示：关闭 RemoteDesk 后，本机就会离线；本版本不会开机自动启动。", 18, 694, 575, 24, 0, 0, 0); err != nil {
		return err
	}
	if _, err := w.control("STATIC", "版本 v"+clientVersion, 610, 694, 122, 24, 0, 0, 0); err != nil {
		return err
	}
	return nil
}

func (w *guiWindow) control(className, text string, x, y, width, height int, extraStyle uint32, extendedStyle uint32, id uintptr) (uintptr, error) {
	class := guiUTF16(className)
	caption := guiUTF16(text)
	style := uint32(guiWSChild | guiWSVisible | extraStyle)
	hwnd, _, callErr := guiCreateWindowExProc.Call(
		uintptr(extendedStyle),
		uintptr(unsafe.Pointer(class)),
		uintptr(unsafe.Pointer(caption)),
		uintptr(style),
		uintptr(x), uintptr(y), uintptr(width), uintptr(height),
		w.hwnd,
		id,
		0,
		0,
	)
	if hwnd == 0 {
		return 0, fmt.Errorf("创建 %s 控件失败：%w", className, callErr)
	}
	if w.font != 0 {
		guiSendMessageProc.Call(hwnd, guiWMSetFont, w.font, 1)
	}
	return hwnd, nil
}

func (w *guiWindow) addComboValues(combo uintptr, values []string, selected string) {
	selectedIndex := 0
	for index, value := range values {
		text := guiUTF16(value)
		guiSendMessageProc.Call(combo, guiCBAddString, 0, uintptr(unsafe.Pointer(text)))
		if value == selected {
			selectedIndex = index
		}
	}
	guiSendMessageProc.Call(combo, guiCBSetCurSel, uintptr(selectedIndex), 0)
}

func (w *guiWindow) run() error {
	var message guiMessage
	for {
		result, _, callErr := guiGetMessageProc.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(result) == -1 {
			return fmt.Errorf("GetMessageW: %w", callErr)
		}
		if result == 0 {
			return nil
		}
		guiTranslateMessageProc.Call(uintptr(unsafe.Pointer(&message)))
		guiDispatchMessageProc.Call(uintptr(unsafe.Pointer(&message)))
	}
}

func (w *guiWindow) handleCommand(wParam uintptr) {
	id := uint16(wParam & 0xffff)
	notification := uint16((wParam >> 16) & 0xffff)
	if notification != guiBNClicked {
		return
	}
	switch id {
	case guiIDCopyDevice:
		if err := setClipboardText(w.hwnd, w.deviceID); err != nil {
			w.postStatus("复制设备 ID 失败：" + err.Error())
		} else {
			w.postStatus("设备 ID 已复制到剪贴板")
		}
	case guiIDSave:
		if w.callbacks.Save != nil {
			w.callbacks.Save(w.collectSettings())
		}
	case guiIDConnect:
		if w.callbacks.Connect != nil {
			w.callbacks.Connect(guiControlText(w.targetIDEdit), guiControlText(w.targetPassEdit))
		}
	case guiIDDisconnect:
		if w.callbacks.Disconnect != nil {
			w.callbacks.Disconnect()
		}
	}
}

func (w *guiWindow) collectSettings() guiSettings {
	resolutionIndex, _, _ := guiSendMessageProc.Call(w.resolutionCombo, guiCBGetCurSel, 0, 0)
	fpsIndex, _, _ := guiSendMessageProc.Call(w.fpsCombo, guiCBGetCurSel, 0, 0)
	resolutions := []localstate.Resolution{localstate.Resolution480p, localstate.Resolution720p, localstate.Resolution1080p}
	resolution := localstate.Resolution720p
	if int(resolutionIndex) >= 0 && int(resolutionIndex) < len(resolutions) {
		resolution = resolutions[int(resolutionIndex)]
	}
	fps := 15
	if fpsIndex == 1 {
		fps = 30
	}
	checked, _, _ := guiSendMessageProc.Call(w.acceptCheck, guiBMGetCheck, 0, 0)
	return guiSettings{
		ServerURL:         guiControlText(w.serverEdit),
		Resolution:        resolution,
		FPS:               fps,
		AcceptConnections: checked == guiBSTChecked,
		Password:          guiControlText(w.passwordEdit),
		ConfirmPassword:   guiControlText(w.confirmEdit),
	}
}

func (w *guiWindow) enqueue(update func()) {
	select {
	case w.updateQueue <- update:
		guiPostMessageProc.Call(w.hwnd, guiWMApplyUpdates, 0, 0)
	default:
	}
}

func (w *guiWindow) applyUpdates() {
	for {
		select {
		case update := <-w.updateQueue:
			update()
		default:
			return
		}
	}
}

func (w *guiWindow) postStatus(value string) {
	w.enqueue(func() { guiSetControlText(w.statusLabel, "状态："+value) })
}

func (w *guiWindow) postLog(value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	w.enqueue(func() {
		w.logLines = append(w.logLines, value)
		if len(w.logLines) > 80 {
			w.logLines = append([]string(nil), w.logLines[len(w.logLines)-80:]...)
		}
		guiSetControlText(w.logEdit, strings.Join(w.logLines, "\r\n"))
		guiSendMessageProc.Call(w.logEdit, guiEMSetSel, ^uintptr(0), ^uintptr(0))
		guiSendMessageProc.Call(w.logEdit, guiEMScrollCaret, 0, 0)
	})
}

func (w *guiWindow) postBusy(busy bool) {
	w.enqueue(func() {
		enabled := uintptr(1)
		if busy {
			enabled = 0
		}
		guiEnableWindowProc.Call(w.saveButton, enabled)
		guiEnableWindowProc.Call(w.connectButton, enabled)
		guiEnableWindowProc.Call(w.disconnectBtn, enabled)
	})
}

func (w *guiWindow) postServerURL(value string) {
	w.enqueue(func() { guiSetControlText(w.serverEdit, value) })
}

func (w *guiWindow) postClearPasswords() {
	w.enqueue(func() {
		guiSetControlText(w.passwordEdit, "")
		guiSetControlText(w.confirmEdit, "")
	})
}

func (w *guiWindow) postClearTargetPassword() {
	w.enqueue(func() { guiSetControlText(w.targetPassEdit, "") })
}

func guiWindowProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	windowValue, found := guiWindows.Load(hwnd)
	if !found {
		result, _, _ := guiDefWindowProc.Call(hwnd, uintptr(message), wParam, lParam)
		return result
	}
	window := windowValue.(*guiWindow)
	switch message {
	case guiWMCommand:
		window.handleCommand(wParam)
		return 0
	case guiWMApplyUpdates:
		window.applyUpdates()
		return 0
	case guiWMClose:
		guiDestroyWindowProc.Call(hwnd)
		return 0
	case guiWMDestroy:
		guiWindows.Delete(hwnd)
		guiPostQuitMessageProc.Call(0)
		return 0
	}
	result, _, _ := guiDefWindowProc.Call(hwnd, uintptr(message), wParam, lParam)
	return result
}

func registerGUIWindowClass() error {
	guiRegisterOnce.Do(func() {
		instance, _, callErr := guiGetModuleHandleProc.Call(0)
		if instance == 0 {
			guiRegisterError = fmt.Errorf("GetModuleHandleW: %w", callErr)
			return
		}
		cursor, _, _ := guiLoadCursorProc.Call(0, guiIDCArrow)
		class := guiWindowClass{
			Size:       uint32(unsafe.Sizeof(guiWindowClass{})),
			WindowProc: guiWindowProcedure,
			Instance:   instance,
			Cursor:     cursor,
			Background: guiColorWindow + 1,
			ClassName:  guiClassName,
		}
		atom, _, registerErr := guiRegisterClassExProc.Call(uintptr(unsafe.Pointer(&class)))
		if atom == 0 && !errors.Is(registerErr, windows.ERROR_CLASS_ALREADY_EXISTS) {
			guiRegisterError = fmt.Errorf("RegisterClassExW: %w", registerErr)
		}
	})
	return guiRegisterError
}

func guiUTF16(value string) *uint16 {
	pointer, _ := windows.UTF16PtrFromString(value)
	return pointer
}

func guiControlText(hwnd uintptr) string {
	length, _, _ := guiGetWindowTextLengthProc.Call(hwnd)
	buffer := make([]uint16, int(length)+1)
	if len(buffer) == 0 {
		return ""
	}
	guiGetWindowTextProc.Call(hwnd, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	return windows.UTF16ToString(buffer)
}

func guiSetControlText(hwnd uintptr, value string) {
	text := guiUTF16(value)
	guiSetWindowTextProc.Call(hwnd, uintptr(unsafe.Pointer(text)))
}

func setClipboardText(owner uintptr, value string) error {
	opened, _, openErr := guiOpenClipboardProc.Call(owner)
	if opened == 0 {
		return openErr
	}
	defer guiCloseClipboardProc.Call()
	if emptied, _, emptyErr := guiEmptyClipboardProc.Call(); emptied == 0 {
		return emptyErr
	}
	encoded := windows.StringToUTF16(value)
	size := uintptr(len(encoded) * 2)
	memory, _, allocErr := guiGlobalAllocProc.Call(guiGMEMMoveable, size)
	if memory == 0 {
		return allocErr
	}
	locked, _, lockErr := guiGlobalLockProc.Call(memory)
	if locked == 0 {
		guiGlobalFreeProc.Call(memory)
		return lockErr
	}
	guiCopyMemoryProc.Call(locked, uintptr(unsafe.Pointer(&encoded[0])), size)
	guiGlobalUnlockProc.Call(memory)
	stored, _, storeErr := guiSetClipboardDataProc.Call(guiCFUnicodeText, memory)
	if stored == 0 {
		guiGlobalFreeProc.Call(memory)
		return storeErr
	}
	return nil
}
