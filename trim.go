package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

func Trim(ctx context.Context, src io.Reader, dst io.WriteSeeker, start, end time.Duration) (resultErr error) {
	if start < 0 || end <= start {
		return ErrInvalidTimeRange
	}
	decoder, err := OpenDecoder(ctx, src)
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, decoder.Close())
	}()

	info := decoder.Info()
	startFrame, err := durationToFrames(start, info.SampleRate)
	if err != nil {
		return err
	}
	endFrame, err := durationToFrames(end, info.SampleRate)
	if err != nil || endFrame <= startFrame {
		return ErrInvalidTimeRange
	}
	return trimPCMFrameRange(ctx, decoder, dst, startFrame, endFrame)
}

func trimPCMFrameRange(ctx context.Context, decoder PCMReader, dst io.WriteSeeker, startFrame, endFrame int64) error {
	info := decoder.Info()
	if startFrame < 0 || endFrame <= startFrame {
		return ErrInvalidTimeRange
	}
	if info.Format == FormatWAV && startFrame >= info.Frames {
		return ErrTrimStartOutOfRange
	}
	blockFrames := pcmBlockFrames(info.Channels)
	if blockFrames == 0 {
		return fmt.Errorf("%w: invalid decoded channel count", ErrMalformedAudio)
	}
	samples := make([]int16, blockFrames*info.Channels)
	var framesRead int64
	var framesWritten int64
	var writer *pcmWAVWriter
	for {
		n, readErr := decoder.ReadFrames(samples)
		if n < 0 || n > blockFrames {
			return fmt.Errorf("%w: decoder returned invalid frame count", ErrMalformedAudio)
		}
		blockStart := framesRead
		blockEnd := blockStart + int64(n)
		selectedStart := startFrame
		if selectedStart < blockStart {
			selectedStart = blockStart
		}
		selectedEnd := endFrame
		if selectedEnd > blockEnd {
			selectedEnd = blockEnd
		}
		if selectedStart < selectedEnd {
			if writer == nil {
				var err error
				writer, err = newPCM16WAVWriter(dst, info)
				if err != nil {
					return err
				}
			}
			firstSample := int(selectedStart-blockStart) * info.Channels
			lastSample := int(selectedEnd-blockStart) * info.Channels
			if err := writer.WriteFrames(samples[firstSample:lastSample]); err != nil {
				return err
			}
			framesWritten += selectedEnd - selectedStart
		}
		framesRead = blockEnd
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
		if n == 0 {
			return fmt.Errorf("%w: decoder returned no frames", ErrMalformedAudio)
		}
		if framesRead >= endFrame {
			break
		}
	}
	if framesWritten == 0 {
		return ErrTrimStartOutOfRange
	}
	return writer.Finalize()
}

func SplitByDuration(ctx context.Context, src io.Reader, output OutputFactory, segmentLength time.Duration) (resultErr error) {
	if segmentLength <= 0 {
		return ErrInvalidDuration
	}
	if output == nil {
		return errors.New("audio: nil output factory")
	}
	decoder, err := OpenDecoder(ctx, src)
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, decoder.Close())
	}()

	info := decoder.Info()
	segmentFrames, err := durationToFrames(segmentLength, info.SampleRate)
	if err != nil || segmentFrames <= 0 {
		return ErrInvalidDuration
	}
	blockFrames := pcmBlockFrames(info.Channels)
	if blockFrames == 0 {
		return fmt.Errorf("%w: invalid decoded channel count", ErrMalformedAudio)
	}
	samples := make([]int16, blockFrames*info.Channels)
	var writer *pcmWAVWriter
	var framesInSegment int64
	index := 0
	for {
		n, readErr := decoder.ReadFrames(samples)
		if n < 0 || n > blockFrames {
			return fmt.Errorf("%w: decoder returned invalid frame count", ErrMalformedAudio)
		}
		remaining := n
		frameOffset := 0
		for remaining > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			if writer == nil {
				dst, err := output(index)
				if err != nil {
					return fmt.Errorf("create output %d: %w", index, err)
				}
				if dst == nil {
					return fmt.Errorf("audio: output factory returned nil writer for segment %d", index)
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				writer, err = newPCM16WAVWriter(dst, info)
				if err != nil {
					return fmt.Errorf("create WAV output %d: %w", index, err)
				}
			}
			segmentRemaining := segmentFrames - framesInSegment
			frames := remaining
			if int64(frames) > segmentRemaining {
				frames = int(segmentRemaining)
			}
			firstSample := frameOffset * info.Channels
			lastSample := (frameOffset + frames) * info.Channels
			if err := writer.WriteFrames(samples[firstSample:lastSample]); err != nil {
				return fmt.Errorf("write segment %d: %w", index, err)
			}
			frameOffset += frames
			remaining -= frames
			framesInSegment += int64(frames)
			if framesInSegment == segmentFrames {
				if err := writer.Finalize(); err != nil {
					return fmt.Errorf("finalize segment %d: %w", index, err)
				}
				writer = nil
				framesInSegment = 0
				index++
			}
		}
		if readErr == io.EOF {
			if writer != nil {
				if err := writer.Finalize(); err != nil {
					return fmt.Errorf("finalize segment %d: %w", index, err)
				}
			}
			return nil
		}
		if readErr != nil {
			return readErr
		}
		if n == 0 {
			return fmt.Errorf("%w: decoder returned no frames", ErrMalformedAudio)
		}
	}
}

func durationToFrames(duration time.Duration, sampleRate int) (int64, error) {
	if duration < 0 || sampleRate <= 0 {
		return 0, ErrInvalidTimeRange
	}
	seconds := int64(duration / time.Second)
	nanos := int64(duration % time.Second)
	rate := int64(sampleRate)
	maxInt64 := int64(^uint64(0) >> 1)
	if seconds > maxInt64/rate {
		return 0, ErrInvalidTimeRange
	}
	frames := seconds * rate
	fractionalFrames := nanos * rate / int64(time.Second)
	if frames > maxInt64-fractionalFrames {
		return 0, ErrInvalidTimeRange
	}
	return frames + fractionalFrames, nil
}
