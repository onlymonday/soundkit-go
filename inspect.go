package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
)

func Inspect(ctx context.Context, src io.Reader) (info AudioInfo, resultErr error) {
	decoder, err := OpenDecoder(ctx, src)
	if err != nil {
		return AudioInfo{}, err
	}
	defer func() {
		resultErr = errors.Join(resultErr, decoder.Close())
	}()

	info = decoder.Info()
	blockFrames := pcmBlockFrames(info.Channels)
	if info.SampleRate <= 0 || blockFrames == 0 {
		return AudioInfo{}, fmt.Errorf("%w: invalid decoded audio metadata", ErrMalformedAudio)
	}
	buffer := make([]int16, blockFrames*info.Channels)
	var frames int64
	for {
		n, readErr := decoder.ReadFrames(buffer)
		if n < 0 || n > blockFrames {
			return AudioInfo{}, fmt.Errorf("%w: decoder returned invalid frame count", ErrMalformedAudio)
		}
		frames += int64(n)
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return AudioInfo{}, readErr
		}
		if n == 0 {
			return AudioInfo{}, fmt.Errorf("%w: decoder returned no frames", ErrMalformedAudio)
		}
	}
	info.Frames = frames
	info.Duration = durationForFrames(frames, info.SampleRate)
	return info, nil
}
