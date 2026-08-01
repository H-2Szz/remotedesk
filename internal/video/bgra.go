package video

import (
	"errors"

	"remotedesk/internal/capture"
)

// NV12ToBGRA converts one contiguous NV12 frame to a tightly packed, top-down
// BGRA frame. stride is the byte stride of both the Y plane and UV rows.
func NV12ToBGRA(dst []byte, width, height, stride int, nv12 []byte) (capture.Frame, error) {
	return NV12ToBGRAWithMatrix(dst, width, height, stride, nv12, ColorMatrixBT601Limited)
}

// NV12ToBGRAWithMatrix converts using the color matrix signaled by the sender.
func NV12ToBGRAWithMatrix(dst []byte, width, height, stride int, nv12 []byte, matrix ColorMatrix) (capture.Frame, error) {
	if width <= 0 || height <= 0 || width%2 != 0 || height%2 != 0 || stride < width || stride%2 != 0 {
		return capture.Frame{}, errors.New("invalid NV12 dimensions or stride")
	}
	coefficients, err := coefficientsForColorMatrix(matrix)
	if err != nil {
		return capture.Frame{}, err
	}
	requiredNV12 := stride * height * 3 / 2
	if len(nv12) < requiredNV12 {
		return capture.Frame{}, errors.New("NV12 buffer is too small")
	}
	requiredBGRA := width * height * 4
	if cap(dst) < requiredBGRA {
		dst = make([]byte, requiredBGRA)
	} else {
		dst = dst[:requiredBGRA]
	}
	yPlane := nv12[:stride*height]
	uvPlane := nv12[stride*height:]
	for y := 0; y < height; y += 2 {
		yRow0 := yPlane[y*stride:]
		yRow1 := yPlane[(y+1)*stride:]
		uvRow := uvPlane[(y/2)*stride:]
		bgraRow0 := dst[y*width*4:]
		bgraRow1 := dst[(y+1)*width*4:]
		for x := 0; x < width; x += 2 {
			u := int(uvRow[x]) - 128
			v := int(uvRow[x+1]) - 128
			writeBGRA(bgraRow0[x*4:], coefficients, int(yRow0[x])-16, u, v)
			writeBGRA(bgraRow0[(x+1)*4:], coefficients, int(yRow0[x+1])-16, u, v)
			writeBGRA(bgraRow1[x*4:], coefficients, int(yRow1[x])-16, u, v)
			writeBGRA(bgraRow1[(x+1)*4:], coefficients, int(yRow1[x+1])-16, u, v)
		}
	}
	return capture.Frame{Width: width, Height: height, Stride: width * 4, BGRA: dst}, nil
}

func writeBGRA(destination []byte, coefficients colorCoefficients, y, u, v int) {
	if y < 0 {
		y = 0
	}
	destination[0] = clampByte((298*y+coefficients.bU*u+128)>>8, 0, 255)
	destination[1] = clampByte((298*y+coefficients.gU*u+coefficients.gV*v+128)>>8, 0, 255)
	destination[2] = clampByte((298*y+coefficients.rV*v+128)>>8, 0, 255)
	destination[3] = 255
}
