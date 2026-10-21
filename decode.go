package audio

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
)

func OpenDecoder(ctx context.Context, src io.Reader) (PCMReader, error) {
	if src == nil {
		return nil, fmt.Errorf("%w: nil input", ErrMalformedAudio)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var seeker io.ReadSeeker
	var start int64
	if s, ok := src.(io.ReadSeeker); ok {
		if pos, err := s.Seek(0, io.SeekCurrent); err == nil {
			seeker = s
			start = pos
		}
	}

	buffered := bufio.NewReader(src)
	format, err := detectFormat(buffered)
	if err != nil {
		return nil, err
	}

	switch format {
	case FormatWAV:
		if seeker != nil {
			if _, err := seeker.Seek(start, io.SeekStart); err != nil {
				return nil, fmt.Errorf("%w: restore WAV input position: %v", ErrMalformedAudio, err)
			}
			return newWAVPCMReader(ctx, seeker, nil)
		}
		spool, err := spoolReader(ctx, buffered)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			return nil, fmt.Errorf("%w: spool WAV input: %v", ErrMalformedAudio, err)
		}
		return newWAVPCMReader(ctx, spool, spool)
	case FormatMP3:
		return newMP3PCMReader(ctx, buffered)
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedFormat, format)
	}
}

func detectFormat(r *bufio.Reader) (Format, error) {
	prefix, _ := r.Peek(12)
	if len(prefix) >= 4 && string(prefix[:4]) == "RIFF" {
		if len(prefix) < 12 {
			return "", fmt.Errorf("%w: truncated RIFF header", ErrMalformedAudio)
		}
		if string(prefix[8:12]) == "WAVE" {
			return FormatWAV, nil
		}
		return "", fmt.Errorf("%w: RIFF container is not WAVE", ErrUnsupportedFormat)
	}
	if len(prefix) >= 3 && string(prefix[:3]) == "ID3" {
		return FormatMP3, nil
	}
	if len(prefix) >= 2 && prefix[0] == 0xff && prefix[1]&0xe0 == 0xe0 {
		return FormatMP3, nil
	}
	return "", fmt.Errorf("%w: no WAV or MP3 signature", ErrUnsupportedFormat)
}
