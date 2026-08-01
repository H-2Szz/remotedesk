package mfencoder

import (
	"encoding/binary"
	"errors"
)

var annexBStartCode = []byte{0, 0, 0, 1}

// normalizeAnnexB accepts the two formats normally returned by H.264 codecs:
// Annex-B byte streams and AVC streams with four-byte NAL lengths. The Pion
// H.264 payloader expects Annex-B when a sample contains multiple NAL units.
func normalizeAnnexB(encoded []byte) ([]byte, error) {
	if len(encoded) == 0 {
		return nil, nil
	}
	if hasAnnexBStartCode(encoded) {
		return encoded, nil
	}

	if converted, ok := convertAVCC(encoded); ok {
		return converted, nil
	}

	// A codec is also allowed to return one raw NAL unit. Reject obvious
	// non-H.264 data instead of sending malformed RTP packets.
	nalType := encoded[0] & 0x1f
	if nalType == 0 || nalType >= 24 {
		return nil, errors.New("H.264 sample is neither Annex-B, AVC, nor a raw NAL unit")
	}
	result := make([]byte, 4+len(encoded))
	copy(result, annexBStartCode)
	copy(result[4:], encoded)
	return result, nil
}

func hasAnnexBStartCode(value []byte) bool {
	return len(value) >= 4 && value[0] == 0 && value[1] == 0 &&
		(value[2] == 1 || (value[2] == 0 && value[3] == 1))
}

func convertAVCC(value []byte) ([]byte, bool) {
	if len(value) < 5 {
		return nil, false
	}
	result := make([]byte, 0, len(value))
	for offset := 0; offset < len(value); {
		if len(value)-offset < 4 {
			return nil, false
		}
		size := int(binary.BigEndian.Uint32(value[offset : offset+4]))
		offset += 4
		if size <= 0 || size > len(value)-offset {
			return nil, false
		}
		nalType := value[offset] & 0x1f
		if nalType == 0 || nalType >= 24 {
			return nil, false
		}
		result = append(result, annexBStartCode...)
		result = append(result, value[offset:offset+size]...)
		offset += size
	}
	return result, len(result) > 0
}
