package audio

import (
	"context"
	"fmt"
	"io"
	"math"
)

const pcmBlockSamples = 8192

func pcmBlockFrames(channels int) int {
	if channels <= 0 {
		return 0
	}
	frames := pcmBlockSamples / channels
	if frames == 0 {
		return 1
	}
	return frames
}

func validatePCMBuffer(dst []int16, channels int) error {
	if channels <= 0 || len(dst)%channels != 0 {
		return fmt.Errorf("%w: %d samples for %d channels", ErrInvalidPCMBuffer, len(dst), channels)
	}
	return nil
}

func quantizePCM16(value float64) int16 {
	if math.IsNaN(value) {
		return 0
	}
	rounded := math.Round(value)
	if rounded > 32767 {
		return 32767
	}
	if rounded < -32768 {
		return -32768
	}
	return int16(rounded)
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
