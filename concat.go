package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

func Concat(ctx context.Context, sources []io.Reader, dst io.WriteSeeker, crossfade time.Duration) (resultErr error) {
	if len(sources) == 0 {
		return errors.New("audio: concat requires at least one source")
	}
	if crossfade < 0 {
		return ErrInvalidCrossfade
	}
	if dst == nil {
		return errors.New("audio: nil WAV output")
	}

	decoders := make([]PCMReader, 0, len(sources))
	defer func() {
		for _, decoder := range decoders {
			resultErr = errors.Join(resultErr, decoder.Close())
		}
	}()
	var info AudioInfo
	for i, src := range sources {
		decoder, err := OpenDecoder(ctx, src)
		if err != nil {
			return fmt.Errorf("open concat source %d: %w", i, err)
		}
		decoders = append(decoders, decoder)
		current := decoder.Info()
		if i == 0 {
			info = current
			continue
		}
		if current.SampleRate != info.SampleRate || current.Channels != info.Channels {
			return fmt.Errorf("%w: source %d uses %d Hz and %d channels", ErrIncompatibleAudio, i, current.SampleRate, current.Channels)
		}
	}

	blockFrames := pcmBlockFrames(info.Channels)
	if blockFrames == 0 {
		return fmt.Errorf("%w: invalid decoded channel count", ErrMalformedAudio)
	}
	samples := make([]int16, blockFrames*info.Channels)
	var crossfadeFrames int64
	if crossfade > 0 {
		var err error
		crossfadeFrames, err = durationToFrames(crossfade, info.SampleRate)
		if err != nil || crossfadeFrames <= 0 || crossfadeFrames > int64(int(^uint(0)>>1)/info.Channels) {
			return ErrInvalidCrossfade
		}
		for _, decoder := range decoders {
			current := decoder.Info()
			if current.Format == FormatWAV && current.Frames < crossfadeFrames {
				return ErrInvalidCrossfade
			}
		}
	}

	var writer *pcmWAVWriter
	writeFrames := func(frames []int16) error {
		if len(frames) == 0 {
			return nil
		}
		if writer == nil {
			var err error
			writer, err = newPCM16WAVWriter(dst, info)
			if err != nil {
				return err
			}
		}
		return writer.WriteFrames(frames)
	}
	if crossfadeFrames == 0 {
		var err error
		writer, err = newPCM16WAVWriter(dst, info)
		if err != nil {
			return err
		}
		for i, decoder := range decoders {
			for {
				if err := ctx.Err(); err != nil {
					return err
				}
				n, readErr := decoder.ReadFrames(samples)
				if n < 0 || n > blockFrames {
					return fmt.Errorf("%w: decoder returned invalid frame count", ErrMalformedAudio)
				}
				if n > 0 {
					if err := writeFrames(samples[:n*info.Channels]); err != nil {
						return fmt.Errorf("write concat source %d: %w", i, err)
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
		}
		return writer.Finalize()
	}

	var tail []int16
	tailHead := 0

	for sourceIndex, decoder := range decoders {
		blendRemaining := int64(0)
		if sourceIndex > 0 {
			blendRemaining = crossfadeFrames
			if int64((len(tail)-tailHead)/info.Channels) != crossfadeFrames {
				return ErrInvalidCrossfade
			}
		}
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			n, readErr := decoder.ReadFrames(samples)
			if n < 0 || n > blockFrames {
				return fmt.Errorf("%w: decoder returned invalid frame count", ErrMalformedAudio)
			}
			frameOffset := 0
			if blendRemaining > 0 && n > 0 {
				blendCount := int64(n)
				if blendCount > blendRemaining {
					blendCount = blendRemaining
				}
				progress := crossfadeFrames - blendRemaining
				for frame := int64(0); frame < blendCount; frame++ {
					if err := ctx.Err(); err != nil {
						return err
					}
					tailStart := tailHead + int(progress+frame)*info.Channels
					sourceStart := int(frame) * info.Channels
					for channel := 0; channel < info.Channels; channel++ {
						tail[tailStart+channel] = blendPCM16(tail[tailStart+channel], samples[sourceStart+channel], progress+frame, crossfadeFrames)
					}
				}
				frameOffset = int(blendCount)
				blendRemaining -= blendCount
			}
			if frameOffset < n {
				if readErr == io.EOF && n > 0 && blendRemaining > 0 {
					return ErrInvalidCrossfade
				}
				if err := feedFramesToTail(samples[frameOffset*info.Channels:n*info.Channels], info.Channels, crossfadeFrames, &tail, &tailHead, writeFrames); err != nil {
					return fmt.Errorf("write concat source %d: %w", sourceIndex, err)
				}
			}
			if readErr == io.EOF {
				if blendRemaining > 0 {
					return ErrInvalidCrossfade
				}
				break
			}
			if readErr != nil {
				return readErr
			}
			if n == 0 {
				return fmt.Errorf("%w: decoder returned no frames", ErrMalformedAudio)
			}
		}
		if int64((len(tail)-tailHead)/info.Channels) < crossfadeFrames {
			return ErrInvalidCrossfade
		}
	}
	if tailHead < len(tail) {
		if err := writeFrames(tail[tailHead:]); err != nil {
			return err
		}
	}
	if writer == nil {
		var err error
		writer, err = newPCM16WAVWriter(dst, info)
		if err != nil {
			return err
		}
	}
	return writer.Finalize()
}

func feedFramesToTail(samples []int16, channels int, capacity int64, tail *[]int16, head *int, writeFrame func([]int16) error) error {
	for offset := 0; offset < len(samples); offset += channels {
		bufferedFrames := int64((len(*tail) - *head) / channels)
		if bufferedFrames == capacity {
			if err := writeFrame((*tail)[*head : *head+channels]); err != nil {
				return err
			}
			*head += channels
		}
		*tail = append(*tail, samples[offset:offset+channels]...)
		if *head > 0 && *head >= len(*tail)/2 {
			remaining := copy(*tail, (*tail)[*head:])
			*tail = (*tail)[:remaining]
			*head = 0
		}
	}
	return nil
}

func blendPCM16(first, second int16, progress, total int64) int16 {
	alpha := float64(progress+1) / float64(total+1)
	return quantizePCM16(float64(first)*(1-alpha) + float64(second)*alpha)
}
