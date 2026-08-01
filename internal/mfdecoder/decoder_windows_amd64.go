//go:build windows && amd64

package mfdecoder

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	clsctxInprocServer = 0x1
	mfVersion          = 0x00020070
	mfStartupFull      = 0

	mftMessageCommandFlush         = 0x00000000
	mftMessageNotifyBeginStreaming = 0x10000000
	mftMessageNotifyEndStreaming   = 0x10000001
	mftMessageNotifyEndOfStream    = 0x10000002
	mftMessageNotifyStartOfStream  = 0x10000003
	mftOutputStreamProvidesSamples = 0x00000100
	mfVideoInterlaceProgressive    = 2
	mfTransformNeedMoreInput       = uint32(0xC00D6D72)
	mfTransformStreamChange        = uint32(0xC00D6D61)
)

var (
	mfplatDLL                       = windows.NewLazySystemDLL("mfplat.dll")
	ole32DLL                        = windows.NewLazySystemDLL("ole32.dll")
	mfStartupProc                   = mfplatDLL.NewProc("MFStartup")
	mfShutdownProc                  = mfplatDLL.NewProc("MFShutdown")
	mfCreateMediaTypeProc           = mfplatDLL.NewProc("MFCreateMediaType")
	mfCreateSampleProc              = mfplatDLL.NewProc("MFCreateSample")
	mfCreateMemoryBufferProc        = mfplatDLL.NewProc("MFCreateMemoryBuffer")
	mfCreateAlignedMemoryBufferProc = mfplatDLL.NewProc("MFCreateAlignedMemoryBuffer")
	coCreateInstanceProc            = ole32DLL.NewProc("CoCreateInstance")

	clsidCMSH264DecoderMFT = windows.GUID{Data1: 0x62CE7E72, Data2: 0x4C71, Data3: 0x4D20, Data4: [8]byte{0xB1, 0x5D, 0x45, 0x28, 0x31, 0xA8, 0x7D, 0x9D}}
	iidIMFTransform        = windows.GUID{Data1: 0xBF94C121, Data2: 0x5B05, Data3: 0x4E6F, Data4: [8]byte{0x80, 0x00, 0xBA, 0x59, 0x89, 0x61, 0x41, 0x4D}}
	mfMTMajorType          = windows.GUID{Data1: 0x48EBA18E, Data2: 0xF8C9, Data3: 0x4687, Data4: [8]byte{0xBF, 0x11, 0x0A, 0x74, 0xC9, 0xF9, 0x6A, 0x8F}}
	mfMediaTypeVideo       = windows.GUID{Data1: 0x73646976, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}}
	mfMTSubtype            = windows.GUID{Data1: 0xF7E34C9A, Data2: 0x42E8, Data3: 0x4714, Data4: [8]byte{0xB7, 0x4B, 0xCB, 0x29, 0xD7, 0x2C, 0x35, 0xE5}}
	mfVideoFormatH264      = windows.GUID{Data1: 0x34363248, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}}
	mfVideoFormatNV12      = windows.GUID{Data1: 0x3231564E, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}}
	mfMTFrameSize          = windows.GUID{Data1: 0x1652C33D, Data2: 0xD6B2, Data3: 0x4012, Data4: [8]byte{0xB8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xA3, 0x7D}}
	mfMTFrameRate          = windows.GUID{Data1: 0xC459A2E8, Data2: 0x3D2C, Data3: 0x4E44, Data4: [8]byte{0xB1, 0x32, 0xFE, 0xE5, 0x15, 0x6C, 0x7B, 0xB0}}
	mfMTPixelAspectRatio   = windows.GUID{Data1: 0xC6376A1E, Data2: 0x8D0A, Data3: 0x4027, Data4: [8]byte{0xBE, 0x45, 0x6D, 0x9A, 0x0A, 0xD3, 0x9B, 0xB6}}
	mfMTInterlaceMode      = windows.GUID{Data1: 0xE2724BB8, Data2: 0xE676, Data3: 0x4806, Data4: [8]byte{0xB4, 0xB2, 0xA8, 0xD6, 0xEF, 0xB4, 0x4C, 0xCD}}
	mfMTDefaultStride      = windows.GUID{Data1: 0x644B4E48, Data2: 0x1E02, Data3: 0x4516, Data4: [8]byte{0xB0, 0xEB, 0xC0, 0x1C, 0xA9, 0xD4, 0x9A, 0xC6}}
	mfMTFixedSizeSamples   = windows.GUID{Data1: 0xB8EBEFAF, Data2: 0xB718, Data3: 0x4E04, Data4: [8]byte{0xB0, 0xA9, 0x11, 0x67, 0x75, 0xE3, 0x32, 0x1B}}
	mfMTSampleSize         = windows.GUID{Data1: 0xDAD3AB78, Data2: 0x1990, Data3: 0x408B, Data4: [8]byte{0xBC, 0xE2, 0xEB, 0xA6, 0x73, 0xDA, 0xCC, 0x10}}
	mfLowLatency           = windows.GUID{Data1: 0x9C27891A, Data2: 0xED7A, Data3: 0x40E1, Data4: [8]byte{0x88, 0xE8, 0xB2, 0x27, 0x27, 0xA0, 0x24, 0xEE}}
)

type comObject struct{ vtbl *uintptr }

type mftOutputStreamInfo struct {
	Flags     uint32
	Size      uint32
	Alignment uint32
}

type mftOutputDataBuffer struct {
	StreamID uint32
	_        uint32
	Sample   *comObject
	Status   uint32
	_        uint32
	Events   *comObject
}

type decodeRequest struct {
	encoded  []byte
	duration time.Duration
	response chan decodeResponse
}

type decodeResponse struct {
	frames []Frame
	err    error
}

type Decoder struct {
	config    Config
	requests  chan decodeRequest
	close     chan struct{}
	done      chan struct{}
	init      chan error
	closeOnce sync.Once
}

type decoderCore struct {
	config         Config
	transform      *comObject
	outputInfo     mftOutputStreamInfo
	outputStride   int
	nextTimestamp  int64
	mediaStarted   bool
	comInitialized bool
	mfStarted      bool
}

func New(config Config) (*Decoder, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	decoder := &Decoder{
		config: config, requests: make(chan decodeRequest), close: make(chan struct{}),
		done: make(chan struct{}), init: make(chan error, 1),
	}
	go decoder.worker()
	if err := <-decoder.init; err != nil {
		<-decoder.done
		return nil, err
	}
	return decoder, nil
}

func (d *Decoder) Decode(ctx context.Context, annexB []byte, duration time.Duration) ([]Frame, error) {
	if ctx == nil {
		return nil, errors.New("decode context is required")
	}
	if len(annexB) == 0 || len(annexB) > 16<<20 {
		return nil, errors.New("H.264 access unit must be between 1 byte and 16 MiB")
	}
	if duration <= 0 || duration > time.Second {
		duration = time.Second / time.Duration(d.config.FPS)
	}
	request := decodeRequest{encoded: annexB, duration: duration, response: make(chan decodeResponse, 1)}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-d.done:
		return nil, errors.New("H.264 decoder is closed")
	case d.requests <- request:
	}
	response := <-request.response
	return response.frames, response.err
}

func (d *Decoder) Close() error {
	d.closeOnce.Do(func() { close(d.close) })
	<-d.done
	return nil
}

func (d *Decoder) worker() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(d.done)
	core := &decoderCore{config: d.config}
	if err := core.initialize(); err != nil {
		core.shutdown()
		d.init <- err
		return
	}
	d.init <- nil
	defer core.shutdown()
	for {
		select {
		case <-d.close:
			return
		case request := <-d.requests:
			frames, err := core.decode(request.encoded, request.duration)
			request.response <- decodeResponse{frames: frames, err: err}
		}
	}
}

func (c *decoderCore) initialize() error {
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && hresultFromError(err) < 0 {
		return fmt.Errorf("CoInitializeEx: %w", err)
	}
	c.comInitialized = true
	if err := callNativeHRESULT(mfStartupProc, mfVersion, mfStartupFull); err != nil {
		return fmt.Errorf("MFStartup: %w", err)
	}
	c.mfStarted = true
	if err := coCreateInstance(&clsidCMSH264DecoderMFT, &iidIMFTransform, &c.transform); err != nil {
		return fmt.Errorf("create Microsoft H.264 decoder: %w", err)
	}
	if err := enableTransformLowLatency(c.transform); err != nil {
		return fmt.Errorf("enable H.264 decoder low-latency mode: %w", err)
	}
	if err := c.configureInputType(); err != nil {
		return err
	}
	if err := c.configureOutputType(); err != nil {
		return err
	}
	if err := c.refreshOutputInfo(); err != nil {
		return err
	}
	if err := comHRESULT(c.transform, 23, mftMessageNotifyBeginStreaming, 0); err != nil {
		return fmt.Errorf("begin H.264 decoding: %w", err)
	}
	if err := comHRESULT(c.transform, 23, mftMessageNotifyStartOfStream, 0); err != nil {
		return fmt.Errorf("start H.264 decoder stream: %w", err)
	}
	c.mediaStarted = true
	return nil
}

func (c *decoderCore) configureInputType() error {
	mediaType, err := createMediaType()
	if err != nil {
		return err
	}
	defer release(mediaType)
	if err := c.configureVideoType(mediaType, &mfVideoFormatH264, false); err != nil {
		return err
	}
	if err := comHRESULT(c.transform, 15, 0, uintptr(unsafe.Pointer(mediaType)), 0); err != nil {
		return fmt.Errorf("set H.264 decoder input type: %w", err)
	}
	return nil
}

func (c *decoderCore) configureOutputType() error {
	for index := uint32(0); index < 64; index++ {
		var mediaType *comObject
		hr := comCall(c.transform, 14, 0, uintptr(index), uintptr(unsafe.Pointer(&mediaType)))
		if err := hresultError(hr); err != nil {
			return fmt.Errorf("find decoder NV12 output type: %w", err)
		}
		var subtype windows.GUID
		err := getGUID(mediaType, &mfMTSubtype, &subtype)
		if err == nil && subtype == mfVideoFormatNV12 {
			setErr := comHRESULT(c.transform, 16, 0, uintptr(unsafe.Pointer(mediaType)), 0)
			release(mediaType)
			if setErr != nil {
				return fmt.Errorf("set advertised NV12 decoder output type: %w", setErr)
			}
			return nil
		}
		release(mediaType)
	}
	return errors.New("Microsoft H.264 decoder did not advertise NV12 output")
}

func (c *decoderCore) configureVideoType(mediaType *comObject, subtype *windows.GUID, output bool) error {
	if err := setGUID(mediaType, &mfMTMajorType, &mfMediaTypeVideo); err != nil {
		return err
	}
	if err := setGUID(mediaType, &mfMTSubtype, subtype); err != nil {
		return err
	}
	if err := setSize(mediaType, &mfMTFrameSize, uint32(c.config.Width), uint32(c.config.Height)); err != nil {
		return err
	}
	if err := setRatio(mediaType, &mfMTFrameRate, uint32(c.config.FPS), 1); err != nil {
		return err
	}
	if err := setRatio(mediaType, &mfMTPixelAspectRatio, 1, 1); err != nil {
		return err
	}
	if err := setUINT32(mediaType, &mfMTInterlaceMode, mfVideoInterlaceProgressive); err != nil {
		return err
	}
	if output {
		if err := setUINT32(mediaType, &mfMTDefaultStride, uint32(c.config.Width)); err != nil {
			return err
		}
		if err := setUINT32(mediaType, &mfMTFixedSizeSamples, 1); err != nil {
			return err
		}
		if err := setUINT32(mediaType, &mfMTSampleSize, uint32(c.config.Width*c.config.Height*3/2)); err != nil {
			return err
		}
	}
	return nil
}

func (c *decoderCore) refreshOutputInfo() error {
	if err := comHRESULT(c.transform, 7, 0, uintptr(unsafe.Pointer(&c.outputInfo))); err != nil {
		return fmt.Errorf("IMFTransform.GetOutputStreamInfo: %w", err)
	}
	c.outputStride = c.config.Width
	var currentType *comObject
	if err := comHRESULT(c.transform, 18, 0, uintptr(unsafe.Pointer(&currentType))); err == nil && currentType != nil {
		defer release(currentType)
		if stride, err := getUINT32(currentType, &mfMTDefaultStride); err == nil && int32(stride) > 0 {
			c.outputStride = int(int32(stride))
		}
	}
	return nil
}

func (c *decoderCore) decode(encoded []byte, duration time.Duration) ([]Frame, error) {
	duration100NS := int64(duration / (100 * time.Nanosecond))
	if duration100NS <= 0 {
		duration100NS = int64(time.Second/time.Duration(c.config.FPS)) / 100
	}
	sample, err := createInputSample(encoded, c.nextTimestamp, duration100NS)
	if err != nil {
		return nil, err
	}
	c.nextTimestamp += duration100NS
	err = comHRESULT(c.transform, 24, 0, uintptr(unsafe.Pointer(sample)), 0)
	release(sample)
	if err != nil {
		return nil, fmt.Errorf("H.264 decoder ProcessInput: %w", err)
	}
	var frames []Frame
	for {
		data, status, err := c.processOutput()
		if errors.Is(err, errNeedMoreInput) {
			return frames, nil
		}
		if errors.Is(err, errStreamChange) {
			if err := c.configureOutputType(); err != nil {
				return nil, err
			}
			if err := c.refreshOutputInfo(); err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		stride := c.outputStride
		if inferred := inferNV12Stride(len(data), c.config.Height); inferred >= c.config.Width {
			stride = inferred
		}
		required := stride * c.config.Height * 3 / 2
		if len(data) < required {
			return nil, fmt.Errorf("decoded NV12 sample has %d bytes; need %d", len(data), required)
		}
		frames = append(frames, Frame{Width: c.config.Width, Height: c.config.Height, Stride: stride, NV12: data[:required], Duration: duration})
		_ = status
	}
}

var (
	errNeedMoreInput = errors.New("Media Foundation transform needs more input")
	errStreamChange  = errors.New("Media Foundation transform changed stream format")
)

func (c *decoderCore) processOutput() ([]byte, uint32, error) {
	var output mftOutputDataBuffer
	if c.outputInfo.Flags&mftOutputStreamProvidesSamples == 0 {
		size := c.outputInfo.Size
		if size < uint32(c.config.Width*c.config.Height*3/2) {
			size = uint32(c.config.Width * c.config.Height * 3 / 2)
		}
		sample, err := createOutputSample(size, c.outputInfo.Alignment)
		if err != nil {
			return nil, 0, err
		}
		output.Sample = sample
	}
	var transformStatus uint32
	hr := comCall(c.transform, 25, 0, 1, uintptr(unsafe.Pointer(&output)), uintptr(unsafe.Pointer(&transformStatus)))
	if output.Events != nil {
		release(output.Events)
	}
	if uint32(hr) == mfTransformNeedMoreInput {
		if output.Sample != nil {
			release(output.Sample)
		}
		return nil, 0, errNeedMoreInput
	}
	if uint32(hr) == mfTransformStreamChange {
		if output.Sample != nil {
			release(output.Sample)
		}
		return nil, 0, errStreamChange
	}
	if err := hresultError(hr); err != nil {
		if output.Sample != nil {
			release(output.Sample)
		}
		return nil, 0, fmt.Errorf("H.264 decoder ProcessOutput: %w", err)
	}
	if output.Sample == nil {
		return nil, 0, errors.New("H.264 decoder returned no output sample")
	}
	data, err := copySampleData(output.Sample)
	release(output.Sample)
	return data, output.Status, err
}

func (c *decoderCore) shutdown() {
	if c.transform != nil {
		if c.mediaStarted {
			_ = comHRESULT(c.transform, 23, mftMessageNotifyEndOfStream, 0)
			_ = comHRESULT(c.transform, 23, mftMessageCommandFlush, 0)
			_ = comHRESULT(c.transform, 23, mftMessageNotifyEndStreaming, 0)
		}
		release(c.transform)
	}
	if c.mfStarted {
		_, _, _ = mfShutdownProc.Call()
	}
	if c.comInitialized {
		windows.CoUninitialize()
	}
}

func createInputSample(data []byte, timestamp, duration int64) (*comObject, error) {
	sample, err := createSample()
	if err != nil {
		return nil, err
	}
	buffer, err := createMemoryBuffer(uint32(len(data)), 0)
	if err != nil {
		release(sample)
		return nil, err
	}
	var destination unsafe.Pointer
	var maximum uint32
	if err := comHRESULT(buffer, 3, uintptr(unsafe.Pointer(&destination)), uintptr(unsafe.Pointer(&maximum)), 0); err != nil {
		release(buffer)
		release(sample)
		return nil, err
	}
	if int(maximum) < len(data) || destination == nil {
		_ = comHRESULT(buffer, 4)
		release(buffer)
		release(sample)
		return nil, errors.New("decoder input buffer is too small")
	}
	copy(unsafe.Slice((*byte)(destination), len(data)), data)
	if err := comHRESULT(buffer, 4); err != nil {
		release(buffer)
		release(sample)
		return nil, err
	}
	if err := comHRESULT(buffer, 6, uintptr(uint32(len(data)))); err != nil {
		release(buffer)
		release(sample)
		return nil, err
	}
	if err := comHRESULT(sample, 42, uintptr(unsafe.Pointer(buffer))); err != nil {
		release(buffer)
		release(sample)
		return nil, err
	}
	release(buffer)
	if err := comHRESULT(sample, 36, uintptr(timestamp)); err != nil {
		release(sample)
		return nil, err
	}
	if err := comHRESULT(sample, 38, uintptr(duration)); err != nil {
		release(sample)
		return nil, err
	}
	return sample, nil
}

func createOutputSample(size, alignment uint32) (*comObject, error) {
	sample, err := createSample()
	if err != nil {
		return nil, err
	}
	buffer, err := createMemoryBuffer(size, alignment)
	if err != nil {
		release(sample)
		return nil, err
	}
	if err := comHRESULT(sample, 42, uintptr(unsafe.Pointer(buffer))); err != nil {
		release(buffer)
		release(sample)
		return nil, err
	}
	release(buffer)
	return sample, nil
}

func createMemoryBuffer(size, alignment uint32) (*comObject, error) {
	var buffer *comObject
	var err error
	if alignment > 1 {
		err = callNativeHRESULT(mfCreateAlignedMemoryBufferProc, uintptr(size), uintptr(alignment-1), uintptr(unsafe.Pointer(&buffer)))
	} else {
		err = callNativeHRESULT(mfCreateMemoryBufferProc, uintptr(size), uintptr(unsafe.Pointer(&buffer)))
	}
	if err != nil {
		return nil, fmt.Errorf("create Media Foundation memory buffer: %w", err)
	}
	return buffer, nil
}

func copySampleData(sample *comObject) ([]byte, error) {
	var buffer *comObject
	if err := comHRESULT(sample, 41, uintptr(unsafe.Pointer(&buffer))); err != nil {
		return nil, err
	}
	defer release(buffer)
	var source unsafe.Pointer
	var current uint32
	if err := comHRESULT(buffer, 3, uintptr(unsafe.Pointer(&source)), 0, uintptr(unsafe.Pointer(&current))); err != nil {
		return nil, err
	}
	data := make([]byte, int(current))
	if current > 0 && source != nil {
		copy(data, unsafe.Slice((*byte)(source), int(current)))
	}
	if err := comHRESULT(buffer, 4); err != nil {
		return nil, err
	}
	return data, nil
}

func createMediaType() (*comObject, error) {
	var value *comObject
	if err := callNativeHRESULT(mfCreateMediaTypeProc, uintptr(unsafe.Pointer(&value))); err != nil {
		return nil, err
	}
	return value, nil
}

func createSample() (*comObject, error) {
	var value *comObject
	if err := callNativeHRESULT(mfCreateSampleProc, uintptr(unsafe.Pointer(&value))); err != nil {
		return nil, err
	}
	return value, nil
}

func setGUID(attributes *comObject, key, value *windows.GUID) error {
	return comHRESULT(attributes, 24, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(value)))
}

func enableTransformLowLatency(transform *comObject) error {
	var attributes *comObject
	if err := comHRESULT(transform, 8, uintptr(unsafe.Pointer(&attributes))); err != nil {
		return fmt.Errorf("IMFTransform.GetAttributes: %w", err)
	}
	if attributes == nil {
		return errors.New("IMFTransform.GetAttributes returned nil")
	}
	defer release(attributes)
	return setUINT32(attributes, &mfLowLatency, 1)
}

func setUINT32(attributes *comObject, key *windows.GUID, value uint32) error {
	return comHRESULT(attributes, 21, uintptr(unsafe.Pointer(key)), uintptr(value))
}

func getUINT32(attributes *comObject, key *windows.GUID) (uint32, error) {
	var value uint32
	err := comHRESULT(attributes, 7, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&value)))
	return value, err
}

func getGUID(attributes *comObject, key *windows.GUID, value *windows.GUID) error {
	return comHRESULT(attributes, 10, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(value)))
}

func setUINT64(attributes *comObject, key *windows.GUID, value uint64) error {
	return comHRESULT(attributes, 22, uintptr(unsafe.Pointer(key)), uintptr(value))
}

func setSize(attributes *comObject, key *windows.GUID, width, height uint32) error {
	return setUINT64(attributes, key, uint64(width)<<32|uint64(height))
}

func setRatio(attributes *comObject, key *windows.GUID, numerator, denominator uint32) error {
	return setUINT64(attributes, key, uint64(numerator)<<32|uint64(denominator))
}

func coCreateInstance(classID, interfaceID *windows.GUID, destination **comObject) error {
	hr, _, _ := coCreateInstanceProc.Call(uintptr(unsafe.Pointer(classID)), 0, clsctxInprocServer, uintptr(unsafe.Pointer(interfaceID)), uintptr(unsafe.Pointer(destination)))
	runtime.KeepAlive(classID)
	runtime.KeepAlive(interfaceID)
	return hresultError(hr)
}

func callNativeHRESULT(proc *windows.LazyProc, args ...uintptr) error {
	hr, _, _ := proc.Call(args...)
	return hresultError(hr)
}

func comHRESULT(object *comObject, method int, args ...uintptr) error {
	return hresultError(comCall(object, method, args...))
}

func comCall(object *comObject, method int, args ...uintptr) uintptr {
	if object == nil || object.vtbl == nil {
		return uintptr(uint32(0x80004003))
	}
	address := unsafe.Slice(object.vtbl, method+1)[method]
	callArgs := make([]uintptr, 1, len(args)+1)
	callArgs[0] = uintptr(unsafe.Pointer(object))
	callArgs = append(callArgs, args...)
	result, _, _ := syscall.SyscallN(address, callArgs...)
	runtime.KeepAlive(object)
	return result
}

func release(object *comObject) {
	if object != nil {
		_ = comCall(object, 2)
	}
}

func hresultError(value uintptr) error {
	code := uint32(value)
	if int32(code) >= 0 {
		return nil
	}
	return fmt.Errorf("HRESULT 0x%08X", code)
}

func hresultFromError(err error) int32 {
	if value, ok := err.(syscall.Errno); ok {
		return int32(uint32(value))
	}
	return -1
}
