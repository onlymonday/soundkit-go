package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"time"
)

type SilenceOptions struct {
	ThresholdDBFS float64
	MinSilence    time.Duration
	Window        time.Duration
	KeepPadding   time.Duration
}

type Interval struct {
	Start time.Duration
	End   time.Duration
}

type silenceFrameInterval struct {
	start int64
	end   int64
}

func DefaultSilenceOptions() SilenceOptions {
	return SilenceOptions{
		ThresholdDBFS: -40,
		MinSilence:    500 * time.Millisecond,
		Window:        10 * time.Millisecond,
		KeepPadding:   100 * time.Millisecond,
	}
}

func DetectSilence(ctx context.Context, src io.Reader, options SilenceOptions) (intervals []Interval, resultErr error) {
	if err := validateSilenceOptions(options); err != nil {
		return nil, err
	}
	decoder, err := OpenDecoder(ctx, src)
	if err != nil {
		return nil, err
	}
	defer func() {
		resultErr = errors.Join(resultErr, decoder.Close())
	}()
	info, frameIntervals, err := scanSilenceDecoder(ctx, decoder, options)
	if err != nil {
		return nil, err
	}
	intervals = make([]Interval, len(frameIntervals))
	for i, interval := range frameIntervals {
		intervals[i] = Interval{
			Start: durationForFrames(interval.start, info.SampleRate),
			End:   durationForFrames(interval.end, info.SampleRate),
		}
	}
	return intervals, nil
}

func RemoveEdgeSilence(ctx context.Context, src io.Reader, dst io.WriteSeeker, options SilenceOptions) (resultErr error) {
	if err := validateSilenceOptions(options); err != nil {
		return err
	}
	replay, err := openReplayableAudio(ctx, src)
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, replay.Close())
	}()
	decoder, err := OpenDecoder(ctx, replay.reader)
	if err != nil {
		return err
	}
	info, intervals, scanErr := scanSilenceDecoder(ctx, decoder, options)
	closeErr := decoder.Close()
	if err := errors.Join(scanErr, closeErr); err != nil {
		return err
	}

	startFrame := int64(0)
	endFrame := info.Frames
	if len(intervals) > 0 {
		if intervals[0].start == 0 {
			startFrame = intervals[0].end
		}
		if intervals[len(intervals)-1].end == info.Frames {
			endFrame = intervals[len(intervals)-1].start
		}
	}
	if startFrame >= endFrame {
		writer, err := newPCM16WAVWriter(dst, info)
		if err != nil {
			return err
		}
		return writer.Finalize()
	}
	if err := replay.Rewind(); err != nil {
		return err
	}
	decoder, err = OpenDecoder(ctx, replay.reader)
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, decoder.Close())
	}()
	return trimPCMFrameRange(ctx, decoder, dst, startFrame, endFrame)
}

func SplitOnSilence(ctx context.Context, src io.Reader, output OutputFactory, options SilenceOptions) (resultErr error) {
	if output == nil {
		return errors.New("audio: nil output factory")
	}
	if err := validateSilenceOptions(options); err != nil {
		return err
	}
	replay, err := openReplayableAudio(ctx, src)
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, replay.Close())
	}()
	decoder, err := OpenDecoder(ctx, replay.reader)
	if err != nil {
		return err
	}
	info, intervals, scanErr := scanSilenceDecoder(ctx, decoder, options)
	closeErr := decoder.Close()
	if err := errors.Join(scanErr, closeErr); err != nil {
		return err
	}
	paddingFrames, err := durationToFrames(options.KeepPadding, info.SampleRate)
	if err != nil {
		return ErrInvalidSilenceOptions
	}
	segments := buildSilenceSegments(info.Frames, intervals, paddingFrames)
	if len(segments) == 0 {
		return nil
	}
	if err := replay.Rewind(); err != nil {
		return err
	}
	decoder, err = OpenDecoder(ctx, replay.reader)
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, decoder.Close())
	}()
	return writeSilenceSegments(ctx, decoder, segments, output)
}

func validateSilenceOptions(options SilenceOptions) error {
	if math.IsNaN(options.ThresholdDBFS) || math.IsInf(options.ThresholdDBFS, 0) || options.ThresholdDBFS > 0 || options.MinSilence <= 0 || options.Window <= 0 || options.KeepPadding < 0 {
		return ErrInvalidSilenceOptions
	}
	return nil
}

func scanSilenceDecoder(ctx context.Context, decoder PCMReader, options SilenceOptions) (AudioInfo, []silenceFrameInterval, error) {
	info := decoder.Info()
	if info.SampleRate <= 0 || info.Channels <= 0 {
		return AudioInfo{}, nil, fmt.Errorf("%w: invalid decoded audio metadata", ErrMalformedAudio)
	}
	windowFrames, err := durationToFrames(options.Window, info.SampleRate)
	if err != nil {
		return AudioInfo{}, nil, ErrInvalidSilenceOptions
	}
	if windowFrames == 0 {
		windowFrames = 1
	}
	minSilenceFrames, err := durationToFramesCeil(options.MinSilence, info.SampleRate)
	if err != nil || minSilenceFrames <= 0 {
		return AudioInfo{}, nil, ErrInvalidSilenceOptions
	}
	maxInt := int64(int(^uint(0) >> 1))
	if windowFrames > maxInt/int64(info.Channels) {
		return AudioInfo{}, nil, ErrInvalidSilenceOptions
	}
	blockFrames := pcmBlockFrames(info.Channels)
	if blockFrames == 0 {
		return AudioInfo{}, nil, fmt.Errorf("%w: invalid decoded channel count", ErrMalformedAudio)
	}
	buffer := make([]int16, blockFrames*info.Channels)
	windowSamples := int(windowFrames) * info.Channels
	windowCapacity := windowSamples
	if windowCapacity > pcmBlockSamples {
		windowCapacity = pcmBlockSamples
	}
	window := make([]int16, 0, windowCapacity)
	threshold := math.Pow(10, options.ThresholdDBFS/20)
	var framesProcessed int64
	var silentStart int64
	var silentFrames int64
	intervals := make([]silenceFrameInterval, 0)
	processWindow := func(samples []int16) {
		frames := int64(len(samples) / info.Channels)
		silent := pcmWindowRMS(samples) <= threshold
		if silent {
			if silentFrames == 0 {
				silentStart = framesProcessed
			}
			silentFrames += frames
		} else {
			if silentFrames >= minSilenceFrames {
				intervals = append(intervals, silenceFrameInterval{start: silentStart, end: framesProcessed})
			}
			silentFrames = 0
		}
		framesProcessed += frames
	}
	for {
		if err := ctx.Err(); err != nil {
			return AudioInfo{}, nil, err
		}
		n, readErr := decoder.ReadFrames(buffer)
		if n < 0 || n > blockFrames {
			return AudioInfo{}, nil, fmt.Errorf("%w: decoder returned invalid frame count", ErrMalformedAudio)
		}
		frameOffset := 0
		for frameOffset < n {
			pendingFrames := int64(len(window) / info.Channels)
			framesToCopy := windowFrames - pendingFrames
			if remaining := int64(n - frameOffset); framesToCopy > remaining {
				framesToCopy = remaining
			}
			firstSample := frameOffset * info.Channels
			lastSample := (frameOffset + int(framesToCopy)) * info.Channels
			window = append(window, buffer[firstSample:lastSample]...)
			frameOffset += int(framesToCopy)
			if int64(len(window)/info.Channels) == windowFrames {
				processWindow(window)
				window = window[:0]
			}
		}
		if readErr == io.EOF {
			if len(window) > 0 {
				processWindow(window)
				window = window[:0]
			}
			break
		}
		if readErr != nil {
			return AudioInfo{}, nil, readErr
		}
		if n == 0 {
			return AudioInfo{}, nil, fmt.Errorf("%w: decoder returned no frames", ErrMalformedAudio)
		}
	}
	if silentFrames >= minSilenceFrames {
		intervals = append(intervals, silenceFrameInterval{start: silentStart, end: framesProcessed})
	}
	info = decoder.Info()
	if info.Format == FormatWAV && info.Frames != framesProcessed {
		return AudioInfo{}, nil, fmt.Errorf("%w: WAV frame count changed during silence scan", ErrMalformedAudio)
	}
	info.Frames = framesProcessed
	info.Duration = durationForFrames(framesProcessed, info.SampleRate)
	return info, intervals, nil
}

func pcmWindowRMS(samples []int16) float64 {
	var sumSquares float64
	for _, sample := range samples {
		value := float64(sample) / 32768
		sumSquares += value * value
	}
	return math.Sqrt(sumSquares / float64(len(samples)))
}

func durationToFramesCeil(duration time.Duration, sampleRate int) (int64, error) {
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
	fractionalNumerator := nanos * rate
	fractionalFrames := fractionalNumerator / int64(time.Second)
	if fractionalNumerator%int64(time.Second) != 0 {
		fractionalFrames++
	}
	if frames > maxInt64-fractionalFrames {
		return 0, ErrInvalidTimeRange
	}
	return frames + fractionalFrames, nil
}

func buildSilenceSegments(totalFrames int64, silences []silenceFrameInterval, keepPadding int64) []silenceFrameInterval {
	if totalFrames <= 0 {
		return nil
	}
	segments := make([]silenceFrameInterval, 0, len(silences)+1)
	segmentStart := int64(0)
	for _, silence := range silences {
		if silence.start == 0 {
			segmentStart = silence.end
			continue
		}
		if silence.end == totalFrames {
			if silence.start > segmentStart {
				segments = append(segments, silenceFrameInterval{start: segmentStart, end: silence.start})
			}
			return segments
		}
		gapFrames := silence.end - silence.start
		paddingFrames := keepPadding
		if paddingFrames > gapFrames {
			paddingFrames = gapFrames
		}
		leftPadding := paddingFrames / 2
		rightPadding := paddingFrames - leftPadding
		segmentEnd := silence.start + leftPadding
		if segmentEnd > segmentStart {
			segments = append(segments, silenceFrameInterval{start: segmentStart, end: segmentEnd})
		}
		segmentStart = silence.end - rightPadding
	}
	if segmentStart < totalFrames {
		segments = append(segments, silenceFrameInterval{start: segmentStart, end: totalFrames})
	}
	return segments
}

func writeSilenceSegments(ctx context.Context, decoder PCMReader, segments []silenceFrameInterval, output OutputFactory) error {
	info := decoder.Info()
	blockFrames := pcmBlockFrames(info.Channels)
	if blockFrames == 0 {
		return fmt.Errorf("%w: invalid decoded channel count", ErrMalformedAudio)
	}
	buffer := make([]int16, blockFrames*info.Channels)
	framesRead := int64(0)
	segmentIndex := 0
	var writer *pcmWAVWriter
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := decoder.ReadFrames(buffer)
		if n < 0 || n > blockFrames {
			return fmt.Errorf("%w: decoder returned invalid frame count", ErrMalformedAudio)
		}
		blockStart := framesRead
		blockEnd := blockStart + int64(n)
		for segmentIndex < len(segments) {
			segment := segments[segmentIndex]
			if segment.end <= blockStart {
				segmentIndex++
				continue
			}
			if segment.start >= blockEnd {
				break
			}
			firstFrame := segment.start
			if firstFrame < blockStart {
				firstFrame = blockStart
			}
			lastFrame := segment.end
			if lastFrame > blockEnd {
				lastFrame = blockEnd
			}
			if firstFrame < lastFrame {
				if writer == nil {
					dst, err := output(segmentIndex)
					if err != nil {
						return fmt.Errorf("create silence segment %d: %w", segmentIndex, err)
					}
					if dst == nil {
						return fmt.Errorf("audio: output factory returned nil writer for segment %d", segmentIndex)
					}
					if err := ctx.Err(); err != nil {
						return err
					}
					writer, err = newPCM16WAVWriter(dst, info)
					if err != nil {
						return err
					}
				}
				firstSample := int(firstFrame-blockStart) * info.Channels
				lastSample := int(lastFrame-blockStart) * info.Channels
				if err := writer.WriteFrames(buffer[firstSample:lastSample]); err != nil {
					return err
				}
			}
			if segment.end <= blockEnd {
				if writer != nil {
					if err := writer.Finalize(); err != nil {
						return err
					}
					writer = nil
				}
				segmentIndex++
				continue
			}
			break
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
	}
	if writer != nil {
		if err := writer.Finalize(); err != nil {
			return err
		}
	}
	if segmentIndex != len(segments) {
		return fmt.Errorf("%w: input ended before a silence split boundary", ErrMalformedAudio)
	}
	return nil
}
