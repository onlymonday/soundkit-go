package audio

import (
	"errors"
	"io"
	"time"
)

type Format string

const (
	FormatWAV Format = "wav"
	FormatMP3 Format = "mp3"
)

var (
	ErrUnsupportedFormat     = errors.New("audio: unsupported format")
	ErrMalformedAudio        = errors.New("audio: malformed audio")
	ErrInvalidPCMBuffer      = errors.New("audio: PCM buffer length must align to channel count")
	ErrInvalidTimeRange      = errors.New("audio: invalid time range")
	ErrTrimStartOutOfRange   = errors.New("audio: trim start is at or beyond EOF")
	ErrInvalidDuration       = errors.New("audio: duration must include at least one frame")
	ErrIncompatibleAudio     = errors.New("audio: incompatible sample rate or channel count")
	ErrInvalidCrossfade      = errors.New("audio: invalid crossfade duration")
	ErrInvalidGain           = errors.New("audio: gain must be finite")
	ErrInvalidSilenceOptions = errors.New("audio: invalid silence options")
)

type AudioInfo struct {
	Format     Format
	SampleRate int
	Channels   int
	Frames     int64
	Duration   time.Duration
}

type PCMReader interface {
	Info() AudioInfo
	ReadFrames(dst []int16) (int, error)
	Close() error
}

type OutputFactory func(index int) (io.WriteSeeker, error)

func durationForFrames(frames int64, sampleRate int) time.Duration {
	if frames <= 0 || sampleRate <= 0 {
		return 0
	}
	return time.Duration(frames) * time.Second / time.Duration(sampleRate)
}
