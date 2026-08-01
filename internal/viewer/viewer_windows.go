//go:build windows

package viewer

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"remotedesk/internal/capture"
	"remotedesk/internal/inputproto"
	"remotedesk/internal/video"
)

const (
	csHRedraw          = 0x0002
	csVRedraw          = 0x0001
	wsOverlappedWindow = 0x00CF0000
	cwUseDefault       = 0x80000000
	swShow             = 5
	colorWindow        = 5
	idcArrow           = 32512

	wmDestroy      = 0x0002
	wmSize         = 0x0005
	wmKillFocus    = 0x0008
	wmPaint        = 0x000F
	wmClose        = 0x0010
	wmEraseBkgnd   = 0x0014
	wmKeyDown      = 0x0100
	wmKeyUp        = 0x0101
	wmSysKeyDown   = 0x0104
	wmSysKeyUp     = 0x0105
	wmMouseMove    = 0x0200
	wmLButtonDown  = 0x0201
	wmLButtonUp    = 0x0202
	wmRButtonDown  = 0x0204
	wmRButtonUp    = 0x0205
	wmMButtonDown  = 0x0207
	wmMButtonUp    = 0x0208
	wmMouseWheel   = 0x020A
	wmXButtonDown  = 0x020B
	wmXButtonUp    = 0x020C
	wmMouseHWheel  = 0x020E
	spiGetWorkArea = 0x0030

	dibRGBColors = 0
	srccopy      = 0x00CC0020
	blackness    = 0x00000042
	halfTone     = 4
	biRGB        = 0
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	gdi32                = windows.NewLazySystemDLL("gdi32.dll")
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	registerClassExProc  = user32.NewProc("RegisterClassExW")
	createWindowExProc   = user32.NewProc("CreateWindowExW")
	defWindowProc        = user32.NewProc("DefWindowProcW")
	showWindowProc       = user32.NewProc("ShowWindow")
	updateWindowProc     = user32.NewProc("UpdateWindow")
	getMessageProc       = user32.NewProc("GetMessageW")
	translateMessageProc = user32.NewProc("TranslateMessage")
	dispatchMessageProc  = user32.NewProc("DispatchMessageW")
	postMessageProc      = user32.NewProc("PostMessageW")
	postQuitMessageProc  = user32.NewProc("PostQuitMessage")
	destroyWindowProc    = user32.NewProc("DestroyWindow")
	beginPaintProc       = user32.NewProc("BeginPaint")
	endPaintProc         = user32.NewProc("EndPaint")
	invalidateRectProc   = user32.NewProc("InvalidateRect")
	getClientRectProc    = user32.NewProc("GetClientRect")
	adjustWindowRectProc = user32.NewProc("AdjustWindowRect")
	systemParametersProc = user32.NewProc("SystemParametersInfoW")
	loadCursorProc       = user32.NewProc("LoadCursorW")
	setFocusProc         = user32.NewProc("SetFocus")
	setCaptureProc       = user32.NewProc("SetCapture")
	releaseCaptureProc   = user32.NewProc("ReleaseCapture")
	getModuleHandleProc  = kernel32.NewProc("GetModuleHandleW")
	stretchDIBitsProc    = gdi32.NewProc("StretchDIBits")
	patBltProc           = gdi32.NewProc("PatBlt")
	setStretchModeProc   = gdi32.NewProc("SetStretchBltMode")

	viewerClassName, _ = windows.UTF16PtrFromString("RemoteDesk.Viewer.v1")
	viewerWindowProc   = syscall.NewCallback(windowProc)
	registerOnce       sync.Once
	registerErr        error
	windowViewers      sync.Map
)

type Config struct {
	Width       int
	Height      int
	Title       string
	ColorMatrix video.ColorMatrix
	OnInput     func([]byte) error
}

type Viewer struct {
	config         Config
	hwnd           atomic.Uintptr
	frameMu        sync.RWMutex
	frame          capture.Frame
	bufferPool     chan []byte
	inputQueue     chan []byte
	errors         chan error
	ready          chan error
	done           chan struct{}
	stopInput      chan struct{}
	closeOnce      sync.Once
	doneOnce       sync.Once
	pressedKeys    map[uint16]inputproto.Key
	pressedButtons map[inputproto.MouseButton]bool
}

type point struct{ X, Y int32 }
type rect struct{ Left, Top, Right, Bottom int32 }
type message struct {
	Window  uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Point   point
	Private uint32
}

type wndClassEx struct {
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

type paintStruct struct {
	DC        uintptr
	Erase     int32
	Paint     rect
	Restore   int32
	IncUpdate int32
	Reserved  [32]byte
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type bitmapInfo struct{ Header bitmapInfoHeader }

func New(config Config) (*Viewer, error) {
	if config.Width <= 0 || config.Height <= 0 || config.OnInput == nil {
		return nil, errors.New("viewer dimensions and input callback are required")
	}
	if config.Title == "" {
		config.Title = "RemoteDesk"
	}
	if config.ColorMatrix == "" {
		config.ColorMatrix = video.ColorMatrixBT601Limited
	}
	if err := config.ColorMatrix.Validate(); err != nil {
		return nil, err
	}
	viewer := &Viewer{
		config:         config,
		bufferPool:     make(chan []byte, 3),
		inputQueue:     make(chan []byte, 256),
		errors:         make(chan error, 8),
		ready:          make(chan error, 1),
		done:           make(chan struct{}),
		stopInput:      make(chan struct{}),
		pressedKeys:    make(map[uint16]inputproto.Key),
		pressedButtons: make(map[inputproto.MouseButton]bool),
	}
	go viewer.inputWorker()
	go viewer.windowWorker()
	if err := <-viewer.ready; err != nil {
		viewer.finish()
		return nil, err
	}
	return viewer, nil
}

func (v *Viewer) Show(frame capture.Frame) error {
	if !frame.Valid() || frame.Width != v.config.Width || frame.Height != v.config.Height {
		return errors.New("viewer frame has unexpected dimensions")
	}
	select {
	case <-v.done:
		return errors.New("viewer is closed")
	default:
	}
	buffer := v.acquireBuffer(len(frame.BGRA))
	copy(buffer, frame.BGRA)
	copyFrame := capture.Frame{Width: frame.Width, Height: frame.Height, Stride: frame.Stride, BGRA: buffer, CapturedAt: frame.CapturedAt}
	return v.showOwned(copyFrame)
}

func (v *Viewer) ShowNV12(width, height, stride int, nv12 []byte) error {
	if width != v.config.Width || height != v.config.Height {
		return errors.New("viewer NV12 frame has unexpected dimensions")
	}
	buffer := v.acquireBuffer(width * height * 4)
	converted, err := video.NV12ToBGRAWithMatrix(buffer, width, height, stride, nv12, v.config.ColorMatrix)
	if err != nil {
		v.releaseBuffer(buffer)
		return err
	}
	return v.showOwned(converted)
}

func (v *Viewer) showOwned(frame capture.Frame) error {
	select {
	case <-v.done:
		v.releaseBuffer(frame.BGRA)
		return errors.New("viewer is closed")
	default:
	}
	v.frameMu.Lock()
	previous := v.frame
	v.frame = frame
	v.frameMu.Unlock()
	if len(previous.BGRA) > 0 {
		v.releaseBuffer(previous.BGRA)
	}
	if hwnd := v.hwnd.Load(); hwnd != 0 {
		invalidateRectProc.Call(hwnd, 0, 0)
	}
	return nil
}

func (v *Viewer) acquireBuffer(size int) []byte {
	select {
	case buffer := <-v.bufferPool:
		if cap(buffer) >= size {
			return buffer[:size]
		}
	default:
	}
	return make([]byte, size)
}

func (v *Viewer) releaseBuffer(buffer []byte) {
	select {
	case v.bufferPool <- buffer[:0]:
	default:
	}
}

func (v *Viewer) Done() <-chan struct{} { return v.done }
func (v *Viewer) Errors() <-chan error  { return v.errors }

func (v *Viewer) Close() error {
	v.closeOnce.Do(func() {
		if hwnd := v.hwnd.Load(); hwnd != 0 {
			postMessageProc.Call(hwnd, wmClose, 0, 0)
		} else {
			v.finish()
		}
	})
	<-v.done
	return nil
}

func (v *Viewer) inputWorker() {
	for {
		select {
		case <-v.stopInput:
			return
		case data := <-v.inputQueue:
			if err := v.config.OnInput(data); err != nil {
				v.reportError(err)
			}
		}
	}
}

func (v *Viewer) windowWorker() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := registerViewerClass(); err != nil {
		v.ready <- err
		return
	}
	title, err := windows.UTF16PtrFromString(v.config.Title)
	if err != nil {
		v.ready <- err
		return
	}
	instance, _, callErr := getModuleHandleProc.Call(0)
	if instance == 0 {
		v.ready <- windowsCallError("GetModuleHandleW", callErr)
		return
	}
	maxClientWidth, maxClientHeight := 1280, 800
	workArea, hasWorkArea := primaryWorkArea()
	if hasWorkArea {
		frameRect := rect{Right: 1, Bottom: 1}
		if ok, _, _ := adjustWindowRectProc.Call(uintptr(unsafe.Pointer(&frameRect)), wsOverlappedWindow, 0); ok != 0 {
			frameWidth := int(frameRect.Right-frameRect.Left) - 1
			frameHeight := int(frameRect.Bottom-frameRect.Top) - 1
			maxClientWidth = max(1, min(v.config.Width, int(workArea.Right-workArea.Left)-frameWidth))
			maxClientHeight = max(1, min(v.config.Height, int(workArea.Bottom-workArea.Top)-frameHeight))
		}
	}
	windowWidth, windowHeight := initialWindowSizeWithin(v.config.Width, v.config.Height, maxClientWidth, maxClientHeight)
	windowRect := rect{Right: int32(windowWidth), Bottom: int32(windowHeight)}
	if ok, _, callErr := adjustWindowRectProc.Call(uintptr(unsafe.Pointer(&windowRect)), wsOverlappedWindow, 0); ok == 0 {
		v.ready <- windowsCallError("AdjustWindowRect", callErr)
		return
	}
	windowX, windowY := uintptr(cwUseDefault), uintptr(cwUseDefault)
	if hasWorkArea {
		outerWidth := int(windowRect.Right - windowRect.Left)
		outerHeight := int(windowRect.Bottom - windowRect.Top)
		x := int(workArea.Left) + max(0, (int(workArea.Right-workArea.Left)-outerWidth)/2)
		y := int(workArea.Top) + max(0, (int(workArea.Bottom-workArea.Top)-outerHeight)/2)
		windowX, windowY = uintptr(x), uintptr(y)
	}
	hwnd, _, callErr := createWindowExProc.Call(0, uintptr(unsafe.Pointer(viewerClassName)), uintptr(unsafe.Pointer(title)), wsOverlappedWindow,
		windowX, windowY, uintptr(windowRect.Right-windowRect.Left), uintptr(windowRect.Bottom-windowRect.Top), 0, 0, instance, 0)
	runtime.KeepAlive(title)
	if hwnd == 0 {
		v.ready <- windowsCallError("CreateWindowExW", callErr)
		return
	}
	v.hwnd.Store(hwnd)
	windowViewers.Store(hwnd, v)
	showWindowProc.Call(hwnd, swShow)
	updateWindowProc.Call(hwnd)
	v.ready <- nil

	var msg message
	for {
		result, _, _ := getMessageProc.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(result) <= 0 {
			break
		}
		translateMessageProc.Call(uintptr(unsafe.Pointer(&msg)))
		dispatchMessageProc.Call(uintptr(unsafe.Pointer(&msg)))
	}
	windowViewers.Delete(hwnd)
	v.hwnd.Store(0)
	v.finish()
}

func registerViewerClass() error {
	registerOnce.Do(func() {
		instance, _, callErr := getModuleHandleProc.Call(0)
		if instance == 0 {
			registerErr = windowsCallError("GetModuleHandleW", callErr)
			return
		}
		cursor, _, _ := loadCursorProc.Call(0, idcArrow)
		class := wndClassEx{Size: uint32(unsafe.Sizeof(wndClassEx{})), Style: csHRedraw | csVRedraw, WindowProc: viewerWindowProc,
			Instance: instance, Cursor: cursor, Background: colorWindow + 1, ClassName: viewerClassName}
		atom, _, callErr := registerClassExProc.Call(uintptr(unsafe.Pointer(&class)))
		if atom == 0 {
			registerErr = windowsCallError("RegisterClassExW", callErr)
		}
	})
	return registerErr
}

func windowProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	value, exists := windowViewers.Load(hwnd)
	if !exists {
		result, _, _ := defWindowProc.Call(hwnd, uintptr(message), wParam, lParam)
		return result
	}
	v := value.(*Viewer)
	switch message {
	case wmPaint:
		v.paint(hwnd)
		return 0
	case wmEraseBkgnd:
		return 1
	case wmSize:
		invalidateRectProc.Call(hwnd, 0, 0)
		return 0
	case wmMouseMove:
		v.mouseMove(hwnd, lParam)
		return 0
	case wmLButtonDown, wmLButtonUp:
		v.mouseButton(hwnd, inputproto.MouseButtonLeft, message == wmLButtonDown)
		return 0
	case wmRButtonDown, wmRButtonUp:
		v.mouseButton(hwnd, inputproto.MouseButtonRight, message == wmRButtonDown)
		return 0
	case wmMButtonDown, wmMButtonUp:
		v.mouseButton(hwnd, inputproto.MouseButtonMiddle, message == wmMButtonDown)
		return 0
	case wmXButtonDown, wmXButtonUp:
		button := inputproto.MouseButtonX1
		if uint16(wParam>>16) == 2 {
			button = inputproto.MouseButtonX2
		}
		v.mouseButton(hwnd, button, message == wmXButtonDown)
		return 1
	case wmMouseWheel, wmMouseHWheel:
		delta := int32(int16(uint16(wParam >> 16)))
		v.enqueueInput(inputproto.EncodeMouseWheel(inputproto.MouseWheel{Delta: delta, Horizontal: message == wmMouseHWheel}))
		return 0
	case wmKeyDown, wmSysKeyDown, wmKeyUp, wmSysKeyUp:
		pressed := message == wmKeyDown || message == wmSysKeyDown
		if pressed && (lParam&(1<<30)) != 0 {
			return 0
		}
		scanCode := uint16((lParam >> 16) & 0xff)
		if scanCode != 0 {
			v.key(inputproto.Key{ScanCode: scanCode, Pressed: pressed, Extended: lParam&(1<<24) != 0})
		}
		return 0
	case wmKillFocus:
		v.releaseAllInputs()
		return 0
	case wmClose:
		v.releaseAllInputs()
		destroyWindowProc.Call(hwnd)
		return 0
	case wmDestroy:
		postQuitMessageProc.Call(0)
		return 0
	}
	result, _, _ := defWindowProc.Call(hwnd, uintptr(message), wParam, lParam)
	return result
}

func (v *Viewer) paint(hwnd uintptr) {
	var paint paintStruct
	dc, _, _ := beginPaintProc.Call(hwnd, uintptr(unsafe.Pointer(&paint)))
	if dc == 0 {
		return
	}
	defer endPaintProc.Call(hwnd, uintptr(unsafe.Pointer(&paint)))
	var client rect
	if ok, _, _ := getClientRectProc.Call(hwnd, uintptr(unsafe.Pointer(&client))); ok == 0 {
		return
	}
	clientWidth, clientHeight := int(client.Right-client.Left), int(client.Bottom-client.Top)
	if clientWidth <= 0 || clientHeight <= 0 {
		return
	}
	v.frameMu.RLock()
	defer v.frameMu.RUnlock()
	frame := v.frame
	if !frame.Valid() {
		fillBlack(dc, 0, 0, clientWidth, clientHeight)
		return
	}
	destX, destY, destWidth, destHeight := fitRect(clientWidth, clientHeight, frame.Width, frame.Height)
	if destWidth <= 0 || destHeight <= 0 {
		fillBlack(dc, 0, 0, clientWidth, clientHeight)
		return
	}
	fillLetterbox(dc, clientWidth, clientHeight, destX, destY, destWidth, destHeight)
	info := bitmapInfo{Header: bitmapInfoHeader{Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: int32(frame.Width), Height: -int32(frame.Height), Planes: 1, BitCount: 32, Compression: biRGB, SizeImage: uint32(len(frame.BGRA))}}
	setStretchModeProc.Call(dc, halfTone)
	stretchDIBitsProc.Call(dc, uintptr(destX), uintptr(destY), uintptr(destWidth), uintptr(destHeight), 0, 0, uintptr(frame.Width), uintptr(frame.Height),
		uintptr(unsafe.Pointer(&frame.BGRA[0])), uintptr(unsafe.Pointer(&info)), dibRGBColors, srccopy)
	runtime.KeepAlive(frame.BGRA)
}

func (v *Viewer) mouseMove(hwnd, lParam uintptr) {
	x, y := int(int16(uint16(lParam))), int(int16(uint16(lParam>>16)))
	var client rect
	if ok, _, _ := getClientRectProc.Call(hwnd, uintptr(unsafe.Pointer(&client))); ok == 0 {
		return
	}
	clientWidth, clientHeight := int(client.Right-client.Left), int(client.Bottom-client.Top)
	destX, destY, destWidth, destHeight := fitRect(clientWidth, clientHeight, v.config.Width, v.config.Height)
	x = clamp(x-destX, 0, max(0, destWidth-1))
	y = clamp(y-destY, 0, max(0, destHeight-1))
	normalizedX, normalizedY := uint16(0), uint16(0)
	if destWidth > 1 {
		normalizedX = uint16(x * 65535 / (destWidth - 1))
	}
	if destHeight > 1 {
		normalizedY = uint16(y * 65535 / (destHeight - 1))
	}
	v.enqueueInput(inputproto.EncodeMouseMove(inputproto.MouseMove{X: normalizedX, Y: normalizedY}))
}

func (v *Viewer) mouseButton(hwnd uintptr, button inputproto.MouseButton, pressed bool) {
	if pressed {
		setFocusProc.Call(hwnd)
		setCaptureProc.Call(hwnd)
		v.pressedButtons[button] = true
	} else {
		delete(v.pressedButtons, button)
		releaseCaptureProc.Call()
	}
	v.enqueueInput(inputproto.EncodeMouseButton(inputproto.MouseButtonEvent{Button: button, Pressed: pressed}))
}

func (v *Viewer) key(value inputproto.Key) {
	if value.Pressed {
		v.pressedKeys[value.ScanCode] = value
	} else {
		delete(v.pressedKeys, value.ScanCode)
	}
	v.enqueueInput(inputproto.EncodeKey(value))
}

func (v *Viewer) releaseAllInputs() {
	for _, key := range v.pressedKeys {
		key.Pressed = false
		v.enqueueInput(inputproto.EncodeKey(key))
	}
	clear(v.pressedKeys)
	for button := range v.pressedButtons {
		v.enqueueInput(inputproto.EncodeMouseButton(inputproto.MouseButtonEvent{Button: button, Pressed: false}))
	}
	clear(v.pressedButtons)
	releaseCaptureProc.Call()
}

func (v *Viewer) enqueueInput(data []byte, err error) {
	if err != nil {
		v.reportError(err)
		return
	}
	select {
	case v.inputQueue <- data:
	default:
		v.reportError(errors.New("remote input queue is full"))
	}
}

func (v *Viewer) reportError(err error) {
	select {
	case v.errors <- err:
	default:
	}
}

func (v *Viewer) finish() {
	v.doneOnce.Do(func() { close(v.stopInput); close(v.done) })
}

func primaryWorkArea() (rect, bool) {
	var area rect
	ok, _, _ := systemParametersProc.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&area)), 0)
	return area, ok != 0 && area.Right > area.Left && area.Bottom > area.Top
}

func initialWindowSize(sourceWidth, sourceHeight int) (int, int) {
	return initialWindowSizeWithin(sourceWidth, sourceHeight, 1280, 800)
}

func initialWindowSizeWithin(sourceWidth, sourceHeight, maxWidth, maxHeight int) (int, int) {
	if sourceWidth <= 0 || sourceHeight <= 0 || maxWidth <= 0 || maxHeight <= 0 {
		return 1, 1
	}
	if sourceWidth <= maxWidth && sourceHeight <= maxHeight {
		return sourceWidth, sourceHeight
	}
	width := maxWidth
	height := sourceHeight * width / sourceWidth
	if height > maxHeight {
		height = maxHeight
		width = sourceWidth * height / sourceHeight
	}
	return max(1, width), max(1, height)
}

func fillLetterbox(dc uintptr, clientWidth, clientHeight, x, y, width, height int) {
	fillBlack(dc, 0, 0, clientWidth, y)
	fillBlack(dc, 0, y+height, clientWidth, clientHeight-y-height)
	fillBlack(dc, 0, y, x, height)
	fillBlack(dc, x+width, y, clientWidth-x-width, height)
}

func fillBlack(dc uintptr, x, y, width, height int) {
	if width <= 0 || height <= 0 {
		return
	}
	patBltProc.Call(dc, uintptr(x), uintptr(y), uintptr(width), uintptr(height), blackness)
}

func fitRect(containerWidth, containerHeight, contentWidth, contentHeight int) (x, y, width, height int) {
	if containerWidth <= 0 || containerHeight <= 0 || contentWidth <= 0 || contentHeight <= 0 {
		return 0, 0, 0, 0
	}
	width = containerWidth
	height = contentHeight * width / contentWidth
	if height > containerHeight {
		height = containerHeight
		width = contentWidth * height / contentHeight
	}
	x = (containerWidth - width) / 2
	y = (containerHeight - height) / 2
	return
}

func clamp(value, minimum, maximum int) int {
	if value < minimum {
		return minimum
	}
	if value > maximum {
		return maximum
	}
	return value
}

func windowsCallError(name string, callErr error) error {
	if callErr != nil && callErr != windows.ERROR_SUCCESS {
		return fmt.Errorf("%s: %w", name, callErr)
	}
	return fmt.Errorf("%s failed", name)
}
