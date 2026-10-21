package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"time"
)

func AdjustGain(ctx context.Context, src io.Reader, dst io.WriteSeeker, gainDB float64) (resultErr error) {
	if math.IsNaN(gainDB) || math.IsInf(gainDB, 0) {
		return ErrInvalidGain
	}
	decoder, err := OpenDecoder(ctx, src)
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, decoder.Close())
	}()

	info := decoder.Info()
	blockFrames := pcmBlockFrames(info.Channels)
	if blockFrames == 0 {
		return fmt.Errorf("%w: invalid decoded channel count", ErrMalformedAudio)
	}
	writer, err := newPCM16WAVWriter(dst, info)
	if err != nil {
		return err
	}
	gain := math.Pow(10, gainDB/20)
	samples := make([]int16, blockFrames*info.Channels)
	for {
		n, readErr := decoder.ReadFrames(samples)
		if n < 0 || n > blockFrames {
			return fmt.Errorf("%w: decoder returned invalid frame count", ErrMalformedAudio)
		}
		for i := 0; i < n*info.Channels; i++ {
			samples[i] = scalePCM16(samples[i], gain)
		}
		if n > 0 {
			if err := writer.WriteFrames(samples[:n*info.Channels]); err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
		if n == 0 {
			return fmt.Errorf("%w: decoder returned no frames", ErrMalformedAudio)
		}
	}
	return writer.Finalize()
}

func FadeIn(ctx context.Context, src io.Reader, dst io.WriteSeeker, duration time.Duration) (resultErr error) {
	if duration < 0 {
		return ErrInvalidDuration
	}
	if duration == 0 {
		return ConvertToWAV(ctx, src, dst)
	}
	replay, err := openReplayableAudio(ctx, src)
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, replay.Close())
	}()
	info, err := Inspect(ctx, replay.reader)
	if err != nil {
		return err
	}
	fadeFrames, err := durationToFrames(duration, info.SampleRate)
	if err != nil {
		return err
	}
	if fadeFrames == 0 {
		fadeFrames = 1
	}
	if fadeFrames > info.Frames {
		fadeFrames = info.Frames
	}
	if err := replay.Rewind(); err != nil {
		return err
	}
	decoder, err := OpenDecoder(ctx, replay.reader)
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, decoder.Close())
	}()

	blockFrames := pcmBlockFrames(info.Channels)
	if blockFrames == 0 {
		return fmt.Errorf("%w: invalid decoded channel count", ErrMalformedAudio)
	}
	writer, err := newPCM16WAVWriter(dst, info)
	if err != nil {
		return err
	}
	samples := make([]int16, blockFrames*info.Channels)
	var framesRead int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := decoder.ReadFrames(samples)
		if n < 0 || n > blockFrames {
			return fmt.Errorf("%w: decoder returned invalid frame count", ErrMalformedAudio)
		}
		for frame := 0; frame < n; frame++ {
			frameIndex := framesRead + int64(frame)
			if frameIndex >= fadeFrames {
				break
			}
			gain := float64(frameIndex+1) / float64(fadeFrames)
			for channel := 0; channel < info.Channels; channel++ {
				index := frame*info.Channels + channel
				samples[index] = scalePCM16(samples[index], gain)
			}
		}
		if n > 0 {
			if err := writer.WriteFrames(samples[:n*info.Channels]); err != nil {
				return err
			}
			framesRead += int64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
		if n == 0 {
			return fmt.Errorf("%w: decoder returned no frames", ErrMalformedAudio)
		}
	}
	if framesRead != info.Frames {
		return fmt.Errorf("%w: decoded frame count changed between passes", ErrMalformedAudio)
	}
	return writer.Finalize()
}

func FadeOut(ctx context.Context, src io.Reader, dst io.WriteSeeker, duration time.Duration) (resultErr error) {
	if duration < 0 {
		return ErrInvalidDuration
	}
	if duration == 0 {
		return ConvertToWAV(ctx, src, dst)
	}
	replay, err := openReplayableAudio(ctx, src)
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, replay.Close())
	}()
	info, err := Inspect(ctx, replay.reader)
	if err != nil {
		return err
	}
	fadeFrames, err := durationToFrames(duration, info.SampleRate)
	if err != nil {
		return err
	}
	if fadeFrames == 0 {
		fadeFrames = 1
	}
	if fadeFrames > info.Frames {
		fadeFrames = info.Frames
	}
	if err := replay.Rewind(); err != nil {
		return err
	}
	decoder, err := OpenDecoder(ctx, replay.reader)
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, decoder.Close())
	}()

	blockFrames := pcmBlockFrames(info.Channels)
	if blockFrames == 0 {
		return fmt.Errorf("%w: invalid decoded channel count", ErrMalformedAudio)
	}
	writer, err := newPCM16WAVWriter(dst, info)
	if err != nil {
		return err
	}
	fadeStart := info.Frames - fadeFrames
	samples := make([]int16, blockFrames*info.Channels)
	var framesRead int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := decoder.ReadFrames(samples)
		if n < 0 || n > blockFrames {
			return fmt.Errorf("%w: decoder returned invalid frame count", ErrMalformedAudio)
		}
		for frame := 0; frame < n; frame++ {
			frameIndex := framesRead + int64(frame)
			if frameIndex < fadeStart {
				continue
			}
			fadeIndex := frameIndex - fadeStart
			gain := float64(fadeFrames-fadeIndex-1) / float64(fadeFrames)
			for channel := 0; channel < info.Channels; channel++ {
				index := frame*info.Channels + channel
				samples[index] = scalePCM16(samples[index], gain)
			}
		}
		if n > 0 {
			if err := writer.WriteFrames(samples[:n*info.Channels]); err != nil {
				return err
			}
			framesRead += int64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
		if n == 0 {
			return fmt.Errorf("%w: decoder returned no frames", ErrMalformedAudio)
		}
	}
	if framesRead != info.Frames {
		return fmt.Errorf("%w: decoded frame count changed between passes", ErrMalformedAudio)
	}
	return writer.Finalize()
}

func scalePCM16(sample int16, gain float64) int16 {
	if sample == 0 || gain == 0 {
		return 0
	}
	if math.IsInf(gain, 1) {
		if sample < 0 {
			return -32768
		}
		return 32767
	}
	return quantizePCM16(float64(sample) * gain)
}
