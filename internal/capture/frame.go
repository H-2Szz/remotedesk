package capture

import "time"

type Frame struct {
	Width      int
	Height     int
	Stride     int
	BGRA       []byte
	CapturedAt time.Time
}

func (f Frame) Valid() bool {
	return f.Width > 0 && f.Height > 0 && f.Stride >= f.Width*4 && len(f.BGRA) == f.Stride*f.Height
}
