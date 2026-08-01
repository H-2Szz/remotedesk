//go:build windows && amd64

package mfencoder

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

	mftSetTypeTestOnly = 0x00000001

	mftOutputStreamProvidesSamples          = 0x00000100
	mftOutputStreamCanProvideSamples        = 0x00000200
	mftOutputDataBufferIncomplete           = 0x01000000
	mftMessageCommandFlush                  = 0x00000000
	mftMessageNotifyBeginStreaming          = 0x10000000
	mftMessageNotifyEndStreaming            = 0x10000001
	mftMessageNotifyEndOfStream             = 0x10000002
	mftMessageNotifyStartOfStream           = 0x10000003
	mfVideoInterlaceProgressive             = 2
	h264ProfileBaseline                     = 66
	mfTransformNeedMoreInput         uint32 = 0xC00D6D72
)

var (
	mfplatDLL                = windows.NewLazySystemDLL("mfplat.dll")
	ole32DLL                 = windows.NewLazySystemDLL("ole32.dll")
	mfStartupProc            = mfplatDLL.NewProc("MFStartup")
	mfShutdownProc           = mfplatDLL.NewProc("MFShutdown")
	mfCreateMediaTypeProc    = mfplatDLL.NewProc("MFCreateMediaType")
	mfCreateSampleProc       = mfplatDLL.NewProc("MFCreateSample")
	mfCreateMemoryBufferProc = mfplatDLL.NewProc("MFCreateMemoryBuffer")
	coCreateInstanceProc     = ole32DLL.NewProc("CoCreateInstance")

	clsidCMSH264EncoderMFT = windows.GUID{Data1: 0x6CA50344, Data2: 0x051A, Data3: 0x4DED, Data4: [8]byte{0x97, 0x79, 0xA4, 0x33, 0x05, 0x16, 0x5E, 0x35}}
	iidIMFTransform        = windows.GUID{Data1: 0xBF94C121, Data2: 0x5B05, Data3: 0x4E6F, Data4: [8]byte{0x80, 0x00, 0xBA, 0x59, 0x89, 0x61, 0x41, 0x4D}}

	mfMTMajorType        = windows.GUID{Data1: 0x48EBA18E, Data2: 0xF8C9, Data3: 0x4687, Data4: [8]byte{0xBF, 0x11, 0x0A, 0x74, 0xC9, 0xF9, 0x6A, 0x8F}}
	mfMediaTypeVideo     = windows.GUID{Data1: 0x73646976, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}}
	mfMTSubtype          = windows.GUID{Data1: 0xF7E34C9A, Data2: 0x42E8, Data3: 0x4714, Data4: [8]byte{0xB7, 0x4B, 0xCB, 0x29, 0xD7, 0x2C, 0x35, 0xE5}}
	mfVideoFormatNV12    = windows.GUID{Data1: 0x3231564E, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}}
	mfVideoFormatH264    = windows.GUID{Data1: 0x34363248, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}}
	mfMTFrameSize        = windows.GUID{Data1: 0x1652C33D, Data2: 0xD6B2, Data3: 0x4012, Data4: [8]byte{0xB8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xA3, 0x7D}}
	mfMTFrameRate        = windows.GUID{Data1: 0xC459A2E8, Data2: 0x3D2C, Data3: 0x4E44, Data4: [8]byte{0xB1, 0x32, 0xFE, 0xE5, 0x15, 0x6C, 0x7B, 0xB0}}
	mfMTPixelAspectRatio = windows.GUID{Data1: 0xC6376A1E, Data2: 0x8D0A, Data3: 0x4027, Data4: [8]byte{0xBE, 0x45, 0x6D, 0x9A, 0x0A, 0xD3, 0x9B, 0xB6}}
	mfMTInterlaceMode    = windows.GUID{Data1: 0xE2724BB8, Data2: 0xE676, Data3: 0x4806, Data4: [8]byte{0xB4, 0xB2, 0xA8, 0xD6, 0xEF, 0xB4, 0x4C, 0xCD}}
	mfMTAvgBitrate       = windows.GUID{Data1: 0x20332624, Data2: 0xFB0D, Data3: 0x4D9E, Data4: [8]byte{0xBD, 0x0D, 0xCB, 0xF6, 0x78, 0x6C, 0x10, 0x2E}}
	mfMTMPEG2Profile     = windows.GUID{Data1: 0xAD76A80B, Data2: 0x2D5C, Data3: 0x4E0B, Data4: [8]byte{0xB3, 0x75, 0x64, 0xE5, 0x20, 0x13, 0x70, 0x36}}
	mfMTDefaultStride    = windows.GUID{Data1: 0x644B4E48, Data2: 0x1E02, Data3: 0x4516, Data4: [8]byte{0xB0, 0xEB, 0xC0, 0x1C, 0xA9, 0xD4, 0x9A, 0xC6}}
	mfMTFixedSizeSamples = windows.GUID{Data1: 0xB8EBEFAF, Data2: 0xB718, Data3: 0x4E04, Data4: [8]byte{0xB0, 0xA9, 0x11, 0x67, 0x75, 0xE3, 0x32, 0x1B}}
	mfMTSampleSize       = windows.GUID{Data1: 0xDAD3AB78, Data2: 0x1990, Data3: 0x408B, Data4: [8]byte{0xBC, 0xE2, 0xEB, 0xA6, 0x73, 0xDA, 0xCC, 0x10}}
	mfLowLatency         = windows.GUID{Data1: 0x9C27891A, Data2: 0xED7A, Data3: 0x40E1, Data4: [8]byte{0x88, 0xE8, 0xB2, 0x27, 0x27, 0xA0, 0x24, 0xEE}}
)

type comObject struct {
	vtbl *uintptr
}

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

type encodeRequest struct {
	frame    []byte
	response chan encodeResponse
}

type encodeResponse struct {
	samples []Sample
	err     error
}

type Encoder struct {
	config    Config
	requests  chan encodeRequest
	close     chan struct{}
	done      chan struct{}
	init      chan error
	closeOnce sync.Once
}

type encoderCore struct {
	config          Config
	transform       *comObject
	outputInfo      mftOutputStreamInfo
	frameBytes      int
	frameDuration   time.Duration
	duration100NS   int64
	nextTimestampNS int64
	mediaStarted    bool
	comInitialized  bool
	mfStarted       bool
}

func New(config Config) (*Encoder, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	encoder := &Encoder{
		config:   config,
		requests: make(chan encodeRequest),
		close:    make(chan struct{}),
		done:     make(chan struct{}),
		init:     make(chan error, 1),
	}
	go encoder.worker()
	if err := <-encoder.init; err != nil {
		<-encoder.done
		return nil, err
	}
	return encoder, nil
}

func (e *Encoder) Encode(ctx context.Context, nv12 []byte) ([]Sample, error) {
	if ctx == nil {
		return nil, errors.New("encode context is required")
	}
	expected := e.config.Width * e.config.Height * 3 / 2
	if len(nv12) != expected {
		return nil, fmt.Errorf("NV12 frame has %d bytes; want %d", len(nv12), expected)
	}
	request := encodeRequest{frame: nv12, response: make(chan encodeResponse, 1)}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-e.done:
		return nil, errors.New("H.264 encoder is closed")
	case e.requests <- request:
	}
	// Once submitted, wait for the worker before returning so the caller can
	// safely reuse the NV12 backing array without a hidden data race.
	response := <-request.response
	return response.samples, response.err
}

func (e *Encoder) Close() error {
	e.closeOnce.Do(func() { close(e.close) })
	<-e.done
	return nil
}

func (e *Encoder) worker() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(e.done)

	core := &encoderCore{config: e.config}
	if err := core.initialize(); err != nil {
		core.shutdown()
		e.init <- err
		return
	}
	e.init <- nil
	defer core.shutdown()

	for {
		select {
		case <-e.close:
			return
		case request := <-e.requests:
			samples, err := core.encode(request.frame)
			request.response <- encodeResponse{samples: samples, err: err}
		}
	}
}

func (c *encoderCore) initialize() error {
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && hresultFromError(err) < 0 {
		return fmt.Errorf("CoInitializeEx: %w", err)
	}
	c.comInitialized = true
	if err := callNativeHRESULT(mfStartupProc, mfVersion, mfStartupFull); err != nil {
		return fmt.Errorf("MFStartup: %w", err)
	}
	c.mfStarted = true

	if err := coCreateInstance(&clsidCMSH264EncoderMFT, &iidIMFTransform, &c.transform); err != nil {
		return fmt.Errorf("create Microsoft H.264 encoder: %w", err)
	}
	if err := enableTransformLowLatency(c.transform); err != nil {
		return fmt.Errorf("enable H.264 encoder low-latency mode: %w", err)
	}
	if err := c.configureOutputType(); err != nil {
		return err
	}
	if err := c.configureInputType(); err != nil {
		return err
	}
	if err := comHRESULT(c.transform, 7, 0, uintptr(unsafe.Pointer(&c.outputInfo))); err != nil {
		return fmt.Errorf("IMFTransform.GetOutputStreamInfo: %w", err)
	}
	if c.outputInfo.Alignment != 0 {
		return fmt.Errorf("H.264 encoder requested unsupported output alignment %d", c.outputInfo.Alignment)
	}
	if err := comHRESULT(c.transform, 23, mftMessageNotifyBeginStreaming, 0); err != nil {
		return fmt.Errorf("begin H.264 streaming: %w", err)
	}
	if err := comHRESULT(c.transform, 23, mftMessageNotifyStartOfStream, 0); err != nil {
		return fmt.Errorf("start H.264 stream: %w", err)
	}
	c.mediaStarted = true
	c.frameBytes = c.config.Width * c.config.Height * 3 / 2
	c.frameDuration = time.Second / time.Duration(c.config.FPS)
	c.duration100NS = int64(time.Second/time.Duration(c.config.FPS)) / 100
	return nil
}

func (c *encoderCore) configureOutputType() error {
	mediaType, err := createMediaType()
	if err != nil {
		return err
	}
	defer release(mediaType)
	if err := setGUID(mediaType, &mfMTMajorType, &mfMediaTypeVideo); err != nil {
		return err
	}
	if err := setGUID(mediaType, &mfMTSubtype, &mfVideoFormatH264); err != nil {
		return err
	}
	if err := setUINT32(mediaType, &mfMTAvgBitrate, uint32(c.config.Bitrate)); err != nil {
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
	if err := setUINT32(mediaType, &mfMTMPEG2Profile, h264ProfileBaseline); err != nil {
		return err
	}
	if err := comHRESULT(c.transform, 16, 0, uintptr(unsafe.Pointer(mediaType)), mftSetTypeTestOnly); err != nil {
		return fmt.Errorf("H.264 output type is unsupported: %w", err)
	}
	if err := comHRESULT(c.transform, 16, 0, uintptr(unsafe.Pointer(mediaType)), 0); err != nil {
		return fmt.Errorf("set H.264 output type: %w", err)
	}
	return nil
}

func (c *encoderCore) configureInputType() error {
	mediaType, err := createMediaType()
	if err != nil {
		return err
	}
	defer release(mediaType)
	if err := setGUID(mediaType, &mfMTMajorType, &mfMediaTypeVideo); err != nil {
		return err
	}
	if err := setGUID(mediaType, &mfMTSubtype, &mfVideoFormatNV12); err != nil {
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
	if err := setUINT32(mediaType, &mfMTDefaultStride, uint32(c.config.Width)); err != nil {
		return err
	}
	if err := setUINT32(mediaType, &mfMTFixedSizeSamples, 1); err != nil {
		return err
	}
	if err := setUINT32(mediaType, &mfMTSampleSize, uint32(c.config.Width*c.config.Height*3/2)); err != nil {
		return err
	}
	if err := comHRESULT(c.transform, 15, 0, uintptr(unsafe.Pointer(mediaType)), mftSetTypeTestOnly); err != nil {
		return fmt.Errorf("NV12 input type is unsupported: %w", err)
	}
	if err := comHRESULT(c.transform, 15, 0, uintptr(unsafe.Pointer(mediaType)), 0); err != nil {
		return fmt.Errorf("set NV12 input type: %w", err)
	}
	return nil
}

func (c *encoderCore) encode(nv12 []byte) ([]Sample, error) {
	sample, err := createInputSample(nv12, c.nextTimestampNS, c.duration100NS)
	if err != nil {
		return nil, err
	}
	c.nextTimestampNS += c.duration100NS
	err = comHRESULT(c.transform, 24, 0, uintptr(unsafe.Pointer(sample)), 0)
	release(sample)
	if err != nil {
		return nil, fmt.Errorf("H.264 ProcessInput: %w", err)
	}

	var samples []Sample
	for {
		data, status, err := c.processOutput()
		if errors.Is(err, errNeedMoreInput) {
			return samples, nil
		}
		if err != nil {
			return nil, err
		}
		if len(data) > 0 {
			normalized, err := normalizeAnnexB(data)
			if err != nil {
				return nil, err
			}
			samples = append(samples, Sample{Data: normalized, Duration: c.frameDuration})
		}
		if status&mftOutputDataBufferIncomplete == 0 {
			// Most synchronous encoders return NEED_MORE_INPUT on the next
			// call. Continue so delayed or multi-buffer output is also drained.
			continue
		}
	}
}

var errNeedMoreInput = errors.New("Media Foundation transform needs more input")

func (c *encoderCore) processOutput() ([]byte, uint32, error) {
	var output mftOutputDataBuffer
	var allocated *comObject
	if c.outputInfo.Flags&mftOutputStreamProvidesSamples == 0 {
		size := c.outputInfo.Size
		if size == 0 {
			size = uint32(c.frameBytes)
		}
		var err error
		allocated, err = createOutputSample(size)
		if err != nil {
			return nil, 0, err
		}
		output.Sample = allocated
	}
	var transformStatus uint32
	hr := comCall(c.transform, 25, 0, 1, uintptr(unsafe.Pointer(&output)), uintptr(unsafe.Pointer(&transformStatus)))
	if output.Events != nil {
		release(output.Events)
		output.Events = nil
	}
	if uint32(hr) == mfTransformNeedMoreInput {
		if output.Sample != nil {
			release(output.Sample)
		}
		return nil, 0, errNeedMoreInput
	}
	if err := hresultError(hr); err != nil {
		if output.Sample != nil {
			release(output.Sample)
		}
		return nil, 0, fmt.Errorf("H.264 ProcessOutput: %w", err)
	}
	if output.Sample == nil {
		if allocated != nil {
			release(allocated)
		}
		return nil, 0, errors.New("H.264 encoder returned no output sample")
	}
	data, err := copySampleData(output.Sample)
	release(output.Sample)
	if err != nil {
		return nil, 0, err
	}
	return data, output.Status, nil
}

func (c *encoderCore) shutdown() {
	if c.transform != nil {
		if c.mediaStarted {
			_ = comHRESULT(c.transform, 23, mftMessageNotifyEndOfStream, 0)
			_ = comHRESULT(c.transform, 23, mftMessageCommandFlush, 0)
			_ = comHRESULT(c.transform, 23, mftMessageNotifyEndStreaming, 0)
		}
		release(c.transform)
		c.transform = nil
	}
	if c.mfStarted {
		_, _, _ = mfShutdownProc.Call()
		c.mfStarted = false
	}
	if c.comInitialized {
		windows.CoUninitialize()
		c.comInitialized = false
	}
}

func createInputSample(data []byte, timestamp100NS, duration100NS int64) (*comObject, error) {
	sample, err := createSample()
	if err != nil {
		return nil, err
	}
	buffer, err := createMemoryBuffer(uint32(len(data)))
	if err != nil {
		release(sample)
		return nil, err
	}
	var destination unsafe.Pointer
	var maximumLength uint32
	if err := comHRESULT(buffer, 3, uintptr(unsafe.Pointer(&destination)), uintptr(unsafe.Pointer(&maximumLength)), 0); err != nil {
		release(buffer)
		release(sample)
		return nil, fmt.Errorf("IMFMediaBuffer.Lock: %w", err)
	}
	if int(maximumLength) < len(data) || destination == nil {
		_ = comHRESULT(buffer, 4)
		release(buffer)
		release(sample)
		return nil, errors.New("Media Foundation input buffer is smaller than requested")
	}
	copy(unsafe.Slice((*byte)(destination), len(data)), data)
	if err := comHRESULT(buffer, 4); err != nil {
		release(buffer)
		release(sample)
		return nil, fmt.Errorf("IMFMediaBuffer.Unlock: %w", err)
	}
	if err := comHRESULT(buffer, 6, uintptr(uint32(len(data)))); err != nil {
		release(buffer)
		release(sample)
		return nil, fmt.Errorf("IMFMediaBuffer.SetCurrentLength: %w", err)
	}
	if err := comHRESULT(sample, 42, uintptr(unsafe.Pointer(buffer))); err != nil {
		release(buffer)
		release(sample)
		return nil, fmt.Errorf("IMFSample.AddBuffer: %w", err)
	}
	release(buffer)
	if err := comHRESULT(sample, 36, uintptr(timestamp100NS)); err != nil {
		release(sample)
		return nil, fmt.Errorf("IMFSample.SetSampleTime: %w", err)
	}
	if err := comHRESULT(sample, 38, uintptr(duration100NS)); err != nil {
		release(sample)
		return nil, fmt.Errorf("IMFSample.SetSampleDuration: %w", err)
	}
	return sample, nil
}

func createOutputSample(size uint32) (*comObject, error) {
	sample, err := createSample()
	if err != nil {
		return nil, err
	}
	buffer, err := createMemoryBuffer(size)
	if err != nil {
		release(sample)
		return nil, err
	}
	if err := comHRESULT(sample, 42, uintptr(unsafe.Pointer(buffer))); err != nil {
		release(buffer)
		release(sample)
		return nil, fmt.Errorf("IMFSample.AddBuffer: %w", err)
	}
	release(buffer)
	return sample, nil
}

func copySampleData(sample *comObject) ([]byte, error) {
	var buffer *comObject
	if err := comHRESULT(sample, 41, uintptr(unsafe.Pointer(&buffer))); err != nil {
		return nil, fmt.Errorf("IMFSample.ConvertToContiguousBuffer: %w", err)
	}
	defer release(buffer)
	var source unsafe.Pointer
	var currentLength uint32
	if err := comHRESULT(buffer, 3, uintptr(unsafe.Pointer(&source)), 0, uintptr(unsafe.Pointer(&currentLength))); err != nil {
		return nil, fmt.Errorf("IMFMediaBuffer.Lock: %w", err)
	}
	if source == nil && currentLength != 0 {
		_ = comHRESULT(buffer, 4)
		return nil, errors.New("Media Foundation output buffer has no data pointer")
	}
	data := make([]byte, int(currentLength))
	if currentLength > 0 {
		copy(data, unsafe.Slice((*byte)(source), int(currentLength)))
	}
	if err := comHRESULT(buffer, 4); err != nil {
		return nil, fmt.Errorf("IMFMediaBuffer.Unlock: %w", err)
	}
	return data, nil
}

func createMediaType() (*comObject, error) {
	var mediaType *comObject
	if err := callNativeHRESULT(mfCreateMediaTypeProc, uintptr(unsafe.Pointer(&mediaType))); err != nil {
		return nil, fmt.Errorf("MFCreateMediaType: %w", err)
	}
	return mediaType, nil
}

func createSample() (*comObject, error) {
	var sample *comObject
	if err := callNativeHRESULT(mfCreateSampleProc, uintptr(unsafe.Pointer(&sample))); err != nil {
		return nil, fmt.Errorf("MFCreateSample: %w", err)
	}
	return sample, nil
}

func createMemoryBuffer(size uint32) (*comObject, error) {
	var buffer *comObject
	if err := callNativeHRESULT(mfCreateMemoryBufferProc, uintptr(size), uintptr(unsafe.Pointer(&buffer))); err != nil {
		return nil, fmt.Errorf("MFCreateMemoryBuffer: %w", err)
	}
	return buffer, nil
}

func setGUID(attributes *comObject, key, value *windows.GUID) error {
	if err := comHRESULT(attributes, 24, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(value))); err != nil {
		return fmt.Errorf("IMFAttributes.SetGUID: %w", err)
	}
	return nil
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
	if err := comHRESULT(attributes, 21, uintptr(unsafe.Pointer(key)), uintptr(value)); err != nil {
		return fmt.Errorf("IMFAttributes.SetUINT32: %w", err)
	}
	return nil
}

func setSize(attributes *comObject, key *windows.GUID, width, height uint32) error {
	if err := setUINT64(attributes, key, uint64(width)<<32|uint64(height)); err != nil {
		return fmt.Errorf("MFSetAttributeSize: %w", err)
	}
	return nil
}

func setRatio(attributes *comObject, key *windows.GUID, numerator, denominator uint32) error {
	if err := setUINT64(attributes, key, uint64(numerator)<<32|uint64(denominator)); err != nil {
		return fmt.Errorf("MFSetAttributeRatio: %w", err)
	}
	return nil
}

func setUINT64(attributes *comObject, key *windows.GUID, value uint64) error {
	if err := comHRESULT(attributes, 22, uintptr(unsafe.Pointer(key)), uintptr(value)); err != nil {
		return fmt.Errorf("IMFAttributes.SetUINT64: %w", err)
	}
	return nil
}

func coCreateInstance(classID, interfaceID *windows.GUID, destination **comObject) error {
	hr, _, _ := coCreateInstanceProc.Call(
		uintptr(unsafe.Pointer(classID)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(interfaceID)),
		uintptr(unsafe.Pointer(destination)),
	)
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
		return uintptr(uint32(0x80004003)) // E_POINTER
	}
	methodAddress := unsafe.Slice(object.vtbl, method+1)[method]
	callArgs := make([]uintptr, 1, len(args)+1)
	callArgs[0] = uintptr(unsafe.Pointer(object))
	callArgs = append(callArgs, args...)
	result, _, _ := syscall.SyscallN(methodAddress, callArgs...)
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
