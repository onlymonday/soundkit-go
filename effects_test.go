package audio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"testing"
	"time"
)

func TestAdjustGainAndSaturates(t *testing.T) {
	input := makePCM16WAVFixture([]int16{1000, -1000, 4000, -4000}, 8000, 1)
	dst := &memoryWriteSeeker{}
	if err := AdjustGain(context.Background(), bytes.NewReader(input), dst, 20); err != nil {
		t.Fatal(err)
	}
	if got, want := samplesFromWAV(t, dst.data), []int16{10000, -10000, 32767, -32768}; !equalSamples(got, want) {
		t.Fatalf("gain-adjusted samples = %v, want %v", got, want)
	}
}

func TestGainRejectsNonFinite(t *testing.T) {
	input := readFixture(t, "testdata/input_pcm16.wav")
	for _, gainDB := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if err := AdjustGain(context.Background(), bytes.NewReader(input), &memoryWriteSeeker{}, gainDB); !errors.Is(err, ErrInvalidGain) {
			t.Fatalf("gain %v error = %v, want ErrInvalidGain", gainDB, err)
		}
	}
}

func TestFadeIn(t *testing.T) {
	input := makePCM16WAVFixture([]int16{1000, 2000, 3000, 4000}, 8000, 1)
	dst := &memoryWriteSeeker{}
	if err := FadeIn(context.Background(), bytes.NewReader(input), dst, 250*time.Microsecond); err != nil {
		t.Fatal(err)
	}
	if got, want := samplesFromWAV(t, dst.data), []int16{500, 2000, 3000, 4000}; !equalSamples(got, want) {
		t.Fatalf("faded-in samples = %v, want %v", got, want)
	}
}

func TestFadeOut(t *testing.T) {
	input := makePCM16WAVFixture([]int16{1000, 2000, 3000, 4000}, 8000, 1)
	dst := &memoryWriteSeeker{}
	if err := FadeOut(context.Background(), bytes.NewReader(input), dst, 250*time.Microsecond); err != nil {
		t.Fatal(err)
	}
	if got, want := samplesFromWAV(t, dst.data), []int16{1000, 2000, 1500, 0}; !equalSamples(got, want) {
		t.Fatalf("faded-out samples = %v, want %v", got, want)
	}
}

func TestFadeDurationClampsToInput(t *testing.T) {
	input := makePCM16WAVFixture([]int16{1000, 2000, 3000, 4000}, 8000, 1)
	fadeIn := &memoryWriteSeeker{}
	if err := FadeIn(context.Background(), bytes.NewReader(input), fadeIn, time.Second); err != nil {
		t.Fatal(err)
	}
	if got, want := samplesFromWAV(t, fadeIn.data), []int16{250, 1000, 2250, 4000}; !equalSamples(got, want) {
		t.Fatalf("clamped fade-in samples = %v, want %v", got, want)
	}
	fadeOut := &memoryWriteSeeker{}
	if err := FadeOut(context.Background(), bytes.NewReader(input), fadeOut, time.Second); err != nil {
		t.Fatal(err)
	}
	if got, want := samplesFromWAV(t, fadeOut.data), []int16{750, 1000, 750, 0}; !equalSamples(got, want) {
		t.Fatalf("clamped fade-out samples = %v, want %v", got, want)
	}
}

func TestFadesStreamWhenDurationExceedsInput(t *testing.T) {
	data := makeTenMinutePCM16WAV()
	for _, operation := range []struct {
		name string
		fade func(context.Context, io.Reader, io.WriteSeeker, time.Duration) error
	}{
		{name: "in", fade: FadeIn},
		{name: "out", fade: FadeOut},
	} {
		t.Run(operation.name, func(t *testing.T) {
			src := &observedReadSeeker{reader: bytes.NewReader(data)}
			firstDataReadAt := int64(-1)
			dst := &writeProbeSeeker{onPCMWrite: func() { firstDataReadAt = src.position }}
			if err := operation.fade(context.Background(), src, dst, 20*time.Minute); err != nil {
				t.Fatal(err)
			}
			if firstDataReadAt < 0 || firstDataReadAt >= int64(len(data))-44 {
				t.Fatalf("first output followed source position %d of %d bytes", firstDataReadAt, len(data))
			}
		})
	}
}

func TestFadeRejectsNegativeDuration(t *testing.T) {
	input := readFixture(t, "testdata/input_pcm16.wav")
	for _, fade := range []func(context.Context, io.Reader, io.WriteSeeker, time.Duration) error{FadeIn, FadeOut} {
		if err := fade(context.Background(), bytes.NewReader(input), &memoryWriteSeeker{}, -time.Nanosecond); !errors.Is(err, ErrInvalidDuration) {
			t.Fatalf("error = %v, want ErrInvalidDuration", err)
		}
	}
}

type observedReadSeeker struct {
	reader   *bytes.Reader
	position int64
}

func (r *observedReadSeeker) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.position += int64(n)
	return n, err
}

func (r *observedReadSeeker) Seek(offset int64, whence int) (int64, error) {
	position, err := r.reader.Seek(offset, whence)
	if err == nil {
		r.position = position
	}
	return position, err
}

type writeProbeSeeker struct {
	offset     int64
	size       int64
	onPCMWrite func()
}

func (w *writeProbeSeeker) Write(p []byte) (int, error) {
	if w.offset >= 44 && w.onPCMWrite != nil {
		w.onPCMWrite()
		w.onPCMWrite = nil
	}
	w.offset += int64(len(p))
	if w.offset > w.size {
		w.size = w.offset
	}
	return len(p), nil
}

func (w *writeProbeSeeker) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = w.offset + offset
	case io.SeekEnd:
		next = w.size + offset
	default:
		return 0, errors.New("invalid seek whence")
	}
	if next < 0 {
		return 0, errors.New("negative seek offset")
	}
	w.offset = next
	return next, nil
}
