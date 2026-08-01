package video

import (
	"errors"

	"remotedesk/internal/capture"
)

// NV12Size returns the number of bytes required for one tightly packed NV12
// frame. NV12 requires even dimensions because its chroma plane is 4:2:0.
func NV12Size(width, height int) (int, error) {
	if width <= 0 || height <= 0 || width%2 != 0 || height%2 != 0 {
		return 0, errors.New("NV12 dimensions must be positive and even")
	}
	return width * height * 3 / 2, nil
}

// BGRAtoNV12 converts using limited-range BT.601 for compatibility with older
// callers. New video sessions should explicitly signal and use a color matrix.
func BGRAtoNV12(dst []byte, frame capture.Frame) ([]byte, error) {
	return BGRAtoNV12WithMatrix(dst, frame, ColorMatrixBT601Limited)
}

// BGRAtoNV12WithMatrix converts a top-down BGRA frame into a tightly packed
// NV12 frame. dst can be reused by the caller to avoid a per-frame allocation.
func BGRAtoNV12WithMatrix(dst []byte, frame capture.Frame, matrix ColorMatrix) ([]byte, error) {
	if !frame.Valid() {
		return nil, errors.New("invalid BGRA frame")
	}
	coefficients, err := coefficientsForColorMatrix(matrix)
	if err != nil {
		return nil, err
	}
	required, err := NV12Size(frame.Width, frame.Height)
	if err != nil {
		return nil, err
	}
	if cap(dst) < required {
		dst = make([]byte, required)
	} else {
		dst = dst[:required]
	}

	yPlane := dst[:frame.Width*frame.Height]
	uvPlane := dst[frame.Width*frame.Height:]
	for y := 0; y < frame.Height; y += 2 {
		row0 := frame.BGRA[y*frame.Stride:]
		row1 := frame.BGRA[(y+1)*frame.Stride:]
		y0 := yPlane[y*frame.Width:]
		y1 := yPlane[(y+1)*frame.Width:]
		uv := uvPlane[(y/2)*frame.Width:]
		for x := 0; x < frame.Width; x += 2 {
			b00, g00, r00 := int(row0[x*4]), int(row0[x*4+1]), int(row0[x*4+2])
			b01, g01, r01 := int(row0[(x+1)*4]), int(row0[(x+1)*4+1]), int(row0[(x+1)*4+2])
			b10, g10, r10 := int(row1[x*4]), int(row1[x*4+1]), int(row1[x*4+2])
			b11, g11, r11 := int(row1[(x+1)*4]), int(row1[(x+1)*4+1]), int(row1[(x+1)*4+2])

			y0[x] = rgbToY(coefficients, r00, g00, b00)
			y0[x+1] = rgbToY(coefficients, r01, g01, b01)
			y1[x] = rgbToY(coefficients, r10, g10, b10)
			y1[x+1] = rgbToY(coefficients, r11, g11, b11)

			// Average RGB before deriving chroma so each 2x2 block gets one
			// interleaved U/V pair, as required by NV12.
			r := (r00 + r01 + r10 + r11 + 2) / 4
			g := (g00 + g01 + g10 + g11 + 2) / 4
			b := (b00 + b01 + b10 + b11 + 2) / 4
			uv[x] = rgbToU(coefficients, r, g, b)
			uv[x+1] = rgbToV(coefficients, r, g, b)
		}
	}
	return dst, nil
}

func rgbToY(coefficients colorCoefficients, r, g, b int) byte {
	return clampByte(((coefficients.yR*r+coefficients.yG*g+coefficients.yB*b+128)>>8)+16, 16, 235)
}

func rgbToU(coefficients colorCoefficients, r, g, b int) byte {
	return clampByte(((coefficients.uR*r+coefficients.uG*g+coefficients.uB*b+128)>>8)+128, 16, 240)
}

func rgbToV(coefficients colorCoefficients, r, g, b int) byte {
	return clampByte(((coefficients.vR*r+coefficients.vG*g+coefficients.vB*b+128)>>8)+128, 16, 240)
}

func clampByte(value, minimum, maximum int) byte {
	if value < minimum {
		return byte(minimum)
	}
	if value > maximum {
		return byte(maximum)
	}
	return byte(value)
}
