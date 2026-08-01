//go:build windows

package wincapture

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"remotedesk/internal/capture"
)

const (
	smCXScreen = 0
	smCYScreen = 1

	biRGB        = 0
	dibRGBColors = 0
	srccopy      = 0x00CC0020
	halfTone     = 4
	hgdiError    = ^uintptr(0)
)

var (
	user32             = windows.NewLazySystemDLL("user32.dll")
	gdi32              = windows.NewLazySystemDLL("gdi32.dll")
	getDCProc          = user32.NewProc("GetDC")
	releaseDCProc      = user32.NewProc("ReleaseDC")
	getSystemMetrics   = user32.NewProc("GetSystemMetrics")
	createCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	deleteDCProc       = gdi32.NewProc("DeleteDC")
	createDIBSection   = gdi32.NewProc("CreateDIBSection")
	selectObjectProc   = gdi32.NewProc("SelectObject")
	deleteObjectProc   = gdi32.NewProc("DeleteObject")
	stretchBltProc     = gdi32.NewProc("StretchBlt")
	setStretchModeProc = gdi32.NewProc("SetStretchBltMode")
	setBrushOriginProc = gdi32.NewProc("SetBrushOrgEx")
)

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

type bitmapInfo struct {
	Header bitmapInfoHeader
}

type Capturer struct {
	mu sync.Mutex

	screenDC     uintptr
	memoryDC     uintptr
	bitmap       uintptr
	oldObject    uintptr
	bits         unsafe.Pointer
	sourceWidth  int
	sourceHeight int
	width        int
	height       int
	stride       int
	closed       bool
}

func New(verticalPixels int) (*Capturer, error) {
	if verticalPixels != 480 && verticalPixels != 720 && verticalPixels != 1080 {
		return nil, errors.New("vertical resolution must be 480, 720, or 1080")
	}
	if unsafe.Sizeof(bitmapInfoHeader{}) != 40 {
		return nil, errors.New("unexpected BITMAPINFOHEADER layout")
	}

	sourceWidth, _, _ := getSystemMetrics.Call(smCXScreen)
	sourceHeight, _, _ := getSystemMetrics.Call(smCYScreen)
	if int32(sourceWidth) <= 0 || int32(sourceHeight) <= 0 {
		return nil, errors.New("could not determine primary display dimensions")
	}
	width, height, err := ScaledDimensions(int(int32(sourceWidth)), int(int32(sourceHeight)), verticalPixels)
	if err != nil {
		return nil, err
	}

	screenDC, _, callErr := getDCProc.Call(0)
	if screenDC == 0 {
		return nil, windowsCallError("GetDC", callErr)
	}
	memoryDC, _, callErr := createCompatibleDC.Call(screenDC)
	if memoryDC == 0 {
		releaseDCProc.Call(0, screenDC)
		return nil, windowsCallError("CreateCompatibleDC", callErr)
	}

	info := bitmapInfo{Header: bitmapInfoHeader{
		Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		Width:       int32(width),
		Height:      -int32(height),
		Planes:      1,
		BitCount:    32,
		Compression: biRGB,
		SizeImage:   uint32(width * height * 4),
	}}
	var bits unsafe.Pointer
	bitmap, _, callErr := createDIBSection.Call(
		screenDC,
		uintptr(unsafe.Pointer(&info)),
		dibRGBColors,
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	runtime.KeepAlive(info)
	if bitmap == 0 || bits == nil {
		deleteDCProc.Call(memoryDC)
		releaseDCProc.Call(0, screenDC)
		return nil, windowsCallError("CreateDIBSection", callErr)
	}
	oldObject, _, callErr := selectObjectProc.Call(memoryDC, bitmap)
	if oldObject == 0 || oldObject == hgdiError {
		deleteObjectProc.Call(bitmap)
		deleteDCProc.Call(memoryDC)
		releaseDCProc.Call(0, screenDC)
		return nil, windowsCallError("SelectObject", callErr)
	}
	setStretchModeProc.Call(memoryDC, halfTone)
	setBrushOriginProc.Call(memoryDC, 0, 0, 0)

	return &Capturer{
		screenDC:     screenDC,
		memoryDC:     memoryDC,
		bitmap:       bitmap,
		oldObject:    oldObject,
		bits:         bits,
		sourceWidth:  int(int32(sourceWidth)),
		sourceHeight: int(int32(sourceHeight)),
		width:        width,
		height:       height,
		stride:       width * 4,
	}, nil
}

func (c *Capturer) Dimensions() (int, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.width, c.height
}

func (c *Capturer) Capture() (capture.Frame, error) {
	return c.CaptureInto(nil)
}

// CaptureInto captures a frame into dst when it has enough capacity. The
// caller may reuse the returned BGRA slice on the next call.
func (c *Capturer) CaptureInto(dst []byte) (capture.Frame, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return capture.Frame{}, errors.New("screen capturer is closed")
	}
	succeeded, _, callErr := c.stretchBlt(srccopy)
	if succeeded == 0 {
		return capture.Frame{}, windowsCallError("StretchBlt", callErr)
	}
	size := c.stride * c.height
	if cap(dst) < size {
		dst = make([]byte, size)
	} else {
		dst = dst[:size]
	}
	pixels := dst
	copy(pixels, unsafe.Slice((*byte)(c.bits), size))
	runtime.KeepAlive(c)
	return capture.Frame{
		Width:      c.width,
		Height:     c.height,
		Stride:     c.stride,
		BGRA:       pixels,
		CapturedAt: time.Now(),
	}, nil
}

func (c *Capturer) stretchBlt(rasterOperation uintptr) (uintptr, uintptr, error) {
	return stretchBltProc.Call(
		c.memoryDC,
		0,
		0,
		uintptr(c.width),
		uintptr(c.height),
		c.screenDC,
		0,
		0,
		uintptr(c.sourceWidth),
		uintptr(c.sourceHeight),
		rasterOperation,
	)
}

func (c *Capturer) Run(ctx context.Context, fps int, consume func(capture.Frame) error) error {
	if fps != 15 && fps != 30 {
		return errors.New("capture frame rate must be 15 or 30 FPS")
	}
	if consume == nil {
		return errors.New("frame consumer is required")
	}
	interval := time.Second / time.Duration(fps)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var pixels []byte
	for {
		frame, err := c.CaptureInto(pixels)
		if err != nil {
			return err
		}
		pixels = frame.BGRA
		if err := consume(frame); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (c *Capturer) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	if c.memoryDC != 0 && c.oldObject != 0 {
		selectObjectProc.Call(c.memoryDC, c.oldObject)
	}
	if c.bitmap != 0 {
		deleteObjectProc.Call(c.bitmap)
	}
	if c.memoryDC != 0 {
		deleteDCProc.Call(c.memoryDC)
	}
	if c.screenDC != 0 {
		releaseDCProc.Call(0, c.screenDC)
	}
	c.bits = nil
	return nil
}

func ScaledDimensions(sourceWidth, sourceHeight, verticalPixels int) (int, int, error) {
	if sourceWidth <= 0 || sourceHeight <= 0 {
		return 0, 0, errors.New("source dimensions must be positive")
	}
	if verticalPixels != 480 && verticalPixels != 720 && verticalPixels != 1080 {
		return 0, 0, errors.New("vertical resolution must be 480, 720, or 1080")
	}
	height := min(sourceHeight, verticalPixels)
	if height%2 != 0 {
		height--
	}
	if height < 2 {
		return 0, 0, errors.New("scaled height is outside supported range")
	}
	width := (sourceWidth*height + sourceHeight/2) / sourceHeight
	if width%2 != 0 {
		width++
	}
	if width < 2 || width > 7680 {
		return 0, 0, errors.New("scaled width is outside supported range")
	}
	return width, height, nil
}

func windowsCallError(name string, callErr error) error {
	if callErr != nil && callErr != windows.ERROR_SUCCESS {
		return fmt.Errorf("%s: %w", name, callErr)
	}
	return fmt.Errorf("%s failed", name)
}
