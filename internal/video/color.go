package video

import "errors"

type ColorMatrix string

const (
	ColorMatrixBT601Limited ColorMatrix = "bt601-limited"
	ColorMatrixBT709Limited ColorMatrix = "bt709-limited"
)

type colorCoefficients struct {
	yR, yG, yB int
	uR, uG, uB int
	vR, vG, vB int
	bU         int
	gU, gV     int
	rV         int
}

func ColorMatrixForHeight(height int) ColorMatrix {
	if height > 576 {
		return ColorMatrixBT709Limited
	}
	return ColorMatrixBT601Limited
}

func (matrix ColorMatrix) Validate() error {
	if matrix != ColorMatrixBT601Limited && matrix != ColorMatrixBT709Limited {
		return errors.New("unsupported video color matrix")
	}
	return nil
}

func coefficientsForColorMatrix(matrix ColorMatrix) (colorCoefficients, error) {
	switch matrix {
	case ColorMatrixBT601Limited:
		return colorCoefficients{
			yR: 66, yG: 129, yB: 25,
			uR: -38, uG: -74, uB: 112,
			vR: 112, vG: -94, vB: -18,
			bU: 516, gU: -100, gV: -208, rV: 409,
		}, nil
	case ColorMatrixBT709Limited:
		return colorCoefficients{
			yR: 47, yG: 157, yB: 16,
			uR: -26, uG: -87, uB: 112,
			vR: 112, vG: -102, vB: -10,
			bU: 541, gU: -55, gV: -136, rV: 459,
		}, nil
	default:
		return colorCoefficients{}, errors.New("unsupported video color matrix")
	}
}
