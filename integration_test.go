package audio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestMP3TrimToWAV(t *testing.T) {
	dst := &memoryWriteSeeker{}
	err := Trim(context.Background(), bytes.NewReader(readFixture(t, "testdata/input_stereo.mp3")), dst, 10*time.Millisecond, 30*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	info, err := Inspect(context.Background(), bytes.NewReader(dst.data))
	if err != nil {
		t.Fatal(err)
	}
	if info.Format != FormatWAV || info.SampleRate != 44100 || info.Channels != 2 || info.Frames != 882 || info.Duration != 20*time.Millisecond {
		t.Fatalf("unexpected trimmed WAV info: %+v", info)
	}
}

func TestWAVSplitOnSilence(t *testing.T) {
	samples := append(repeatPCM16(1000, 10), repeatPCM16(0, 30)...)
	samples = append(samples, repeatPCM16(2000, 10)...)
	input := makePCM16WAVFixture(samples, 1000, 1)
	var outputs []*memoryWriteSeeker
	factory := func(index int) (io.WriteSeeker, error) {
		writer := &memoryWriteSeeker{}
		outputs = append(outputs, writer)
		return writer, nil
	}
	if err := SplitOnSilence(context.Background(), readerOnly{Reader: bytes.NewReader(input)}, factory, SilenceOptions{
		ThresholdDBFS: -40,
		MinSilence:    20 * time.Millisecond,
		Window:        10 * time.Millisecond,
		KeepPadding:   10 * time.Millisecond,
	}); err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 2 {
		t.Fatalf("split outputs = %d, want 2", len(outputs))
	}
	wantFirst := append(repeatPCM16(1000, 10), repeatPCM16(0, 5)...)
	wantSecond := append(repeatPCM16(0, 5), repeatPCM16(2000, 10)...)
	if got := samplesFromWAV(t, outputs[0].data); !equalSamples(got, wantFirst) {
		t.Fatalf("first segment samples = %v, want %v", got, wantFirst)
	}
	if got := samplesFromWAV(t, outputs[1].data); !equalSamples(got, wantSecond) {
		t.Fatalf("second segment samples = %v, want %v", got, wantSecond)
	}
}

func TestConcatIncompatibleFormats(t *testing.T) {
	dst := &memoryWriteSeeker{}
	err := Concat(context.Background(), []io.Reader{
		bytes.NewReader(readFixture(t, "testdata/input_pcm16.wav")),
		bytes.NewReader(readFixture(t, "testdata/input_stereo.mp3")),
	}, dst, 0)
	if !errors.Is(err, ErrIncompatibleAudio) {
		t.Fatalf("error = %v, want ErrIncompatibleAudio", err)
	}
	if len(dst.data) != 0 {
		t.Fatal("incompatible input wrote partial WAV output")
	}
}
