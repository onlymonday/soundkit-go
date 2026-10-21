package audio

import (
	"context"
	"fmt"
	"io"
	"os"
)

type replayableAudio struct {
	reader io.Reader
	seeker io.Seeker
	start  int64
	owned  *os.File
}

func openReplayableAudio(ctx context.Context, src io.Reader) (*replayableAudio, error) {
	if src == nil {
		return nil, fmt.Errorf("%w: nil input", ErrMalformedAudio)
	}
	if seeker, ok := src.(io.Seeker); ok {
		if start, err := seeker.Seek(0, io.SeekCurrent); err == nil {
			return &replayableAudio{reader: src, seeker: seeker, start: start}, nil
		}
	}
	file, err := spoolReader(ctx, src)
	if err != nil {
		return nil, err
	}
	return &replayableAudio{reader: file, seeker: file, owned: file}, nil
}

func (r *replayableAudio) Rewind() error {
	_, err := r.seeker.Seek(r.start, io.SeekStart)
	return err
}

func (r *replayableAudio) Close() error {
	if r.owned == nil {
		return nil
	}
	return closeTempFile(r.owned)
}

func spoolReader(ctx context.Context, src io.Reader) (*os.File, error) {
	file, err := os.CreateTemp("", "soundkit-audio-*.tmp")
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(file, contextReader{ctx: ctx, r: src}); err != nil {
		_ = file.Close()
		_ = os.Remove(file.Name())
		return nil, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		_ = file.Close()
		_ = os.Remove(file.Name())
		return nil, err
	}
	return file, nil
}
