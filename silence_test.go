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

func TestDetectSilenceThresholdAndMinimumDuration(t *testing.T) {
	samples := append(repeatPCM16(2000, 10), repeatPCM16(327, 10)...)
	samples = append(samples, repeatPCM16(328, 10)...)
	samples = append(samples, repeatPCM16(0, 20)...)
	samples = append(samples, repeatPCM16(327, 10)...)
	samples = append(samples, repeatPCM16(2000, 10)...)
	input := makePCM16WAVFixture(samples, 1000, 1)
	intervals, err := DetectSilence(context.Background(), bytes.NewReader(input), SilenceOptions{
		ThresholdDBFS: -40,
		MinSilence:    20 * time.Millisecond,
		Window:        10 * time.Millisecond,
		KeepPadding:   10 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Interval{{Start: 30 * time.Millisecond, End: 60 * time.Millisecond}}
	if len(intervals) != len(want) || intervals[0] != want[0] {
		t.Fatalf("silence intervals = %v, want %v", intervals, want)
	}
}

func TestDetectSilenceStereoActivity(t *testing.T) {
	samples := make([]int16, 20*2)
	for frame := 0; frame < 10; frame++ {
		samples[frame*2] = 2000
	}
	input := makePCM16WAVFixture(samples, 1000, 2)
	intervals, err := DetectSilence(context.Background(), bytes.NewReader(input), SilenceOptions{
		ThresholdDBFS: -40,
		MinSilence:    10 * time.Millisecond,
		Window:        10 * time.Millisecond,
		KeepPadding:   0,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Interval{{Start: 10 * time.Millisecond, End: 20 * time.Millisecond}}
	if len(intervals) != len(want) || intervals[0] != want[0] {
		t.Fatalf("silence intervals = %v, want %v", intervals, want)
	}
}

func TestRemoveEdgeSilence(t *testing.T) {
	samples := append(repeatPCM16(0, 20), repeatPCM16(1000, 10)...)
	samples = append(samples, repeatPCM16(0, 10)...)
	input := makePCM16WAVFixture(samples, 1000, 1)
	dst := &memoryWriteSeeker{}
	err := RemoveEdgeSilence(context.Background(), readerOnly{Reader: bytes.NewReader(input)}, dst, SilenceOptions{
		ThresholdDBFS: -40,
		MinSilence:    10 * time.Millisecond,
		Window:        10 * time.Millisecond,
		KeepPadding:   0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := samplesFromWAV(t, dst.data), repeatPCM16(1000, 10); !equalSamples(got, want) {
		t.Fatalf("edge-trimmed samples = %v, want %v", got, want)
	}
}

func TestSplitOnSilenceKeepsPadding(t *testing.T) {
	samples := append(repeatPCM16(1000, 10), repeatPCM16(0, 30)...)
	samples = append(samples, repeatPCM16(2000, 10)...)
	input := makePCM16WAVFixture(samples, 1000, 1)
	var outputs []*memoryWriteSeeker
	factory := func(index int) (io.WriteSeeker, error) {
		writer := &memoryWriteSeeker{}
		outputs = append(outputs, writer)
		return writer, nil
	}
	err := SplitOnSilence(context.Background(), readerOnly{Reader: bytes.NewReader(input)}, factory, SilenceOptions{
		ThresholdDBFS: -40,
		MinSilence:    20 * time.Millisecond,
		Window:        10 * time.Millisecond,
		KeepPadding:   10 * time.Millisecond,
	})
	if err != nil {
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

func TestSplitOnSilenceSeekableInput(t *testing.T) {
	samples := append(repeatPCM16(1000, 10), repeatPCM16(0, 30)...)
	samples = append(samples, repeatPCM16(2000, 10)...)
	input := makePCM16WAVFixture(samples, 1000, 1)
	var outputs []*memoryWriteSeeker
	factory := func(index int) (io.WriteSeeker, error) {
		writer := &memoryWriteSeeker{}
		outputs = append(outputs, writer)
		return writer, nil
	}
	if err := SplitOnSilence(context.Background(), bytes.NewReader(input), factory, SilenceOptions{
		ThresholdDBFS: -40,
		MinSilence:    20 * time.Millisecond,
		Window:        10 * time.Millisecond,
		KeepPadding:   0,
	}); err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 2 {
		t.Fatalf("split outputs = %d, want 2", len(outputs))
	}
	if got, want := samplesFromWAV(t, outputs[0].data), repeatPCM16(1000, 10); !equalSamples(got, want) {
		t.Fatalf("first segment samples = %v, want %v", got, want)
	}
	if got, want := samplesFromWAV(t, outputs[1].data), repeatPCM16(2000, 10); !equalSamples(got, want) {
		t.Fatalf("second segment samples = %v, want %v", got, want)
	}
}

func TestSplitOnSilencePaddingClampsToShortGap(t *testing.T) {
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
		KeepPadding:   100 * time.Millisecond,
	}); err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 2 {
		t.Fatalf("split outputs = %d, want 2", len(outputs))
	}
	wantFirst := append(repeatPCM16(1000, 10), repeatPCM16(0, 15)...)
	wantSecond := append(repeatPCM16(0, 15), repeatPCM16(2000, 10)...)
	if got := samplesFromWAV(t, outputs[0].data); !equalSamples(got, wantFirst) {
		t.Fatalf("first segment samples = %v, want %v", got, wantFirst)
	}
	if got := samplesFromWAV(t, outputs[1].data); !equalSamples(got, wantSecond) {
		t.Fatalf("second segment samples = %v, want %v", got, wantSecond)
	}
}

func TestAllSilenceInputProducesNoSegments(t *testing.T) {
	input := makePCM16WAVFixture(repeatPCM16(0, 30), 1000, 1)
	options := SilenceOptions{
		ThresholdDBFS: -40,
		MinSilence:    20 * time.Millisecond,
		Window:        10 * time.Millisecond,
		KeepPadding:   10 * time.Millisecond,
	}
	intervals, err := DetectSilence(context.Background(), bytes.NewReader(input), options)
	if err != nil {
		t.Fatal(err)
	}
	if len(intervals) != 1 || intervals[0] != (Interval{Start: 0, End: 30 * time.Millisecond}) {
		t.Fatalf("silence intervals = %v, want one full-file interval", intervals)
	}

	empty := &memoryWriteSeeker{}
	if err := RemoveEdgeSilence(context.Background(), bytes.NewReader(input), empty, options); err != nil {
		t.Fatal(err)
	}
	info, err := Inspect(context.Background(), bytes.NewReader(empty.data))
	if err != nil {
		t.Fatal(err)
	}
	if info.Frames != 0 {
		t.Fatalf("edge-silence output frames = %d, want 0", info.Frames)
	}

	var outputs int
	factory := func(index int) (io.WriteSeeker, error) {
		outputs++
		return &memoryWriteSeeker{}, nil
	}
	if err := SplitOnSilence(context.Background(), bytes.NewReader(input), factory, options); err != nil {
		t.Fatal(err)
	}
	if outputs != 0 {
		t.Fatalf("split outputs = %d, want 0", outputs)
	}
}

func TestSilenceOptionsValidation(t *testing.T) {
	input := bytes.NewReader(readFixture(t, "testdata/input_pcm16.wav"))
	invalid := []SilenceOptions{
		{ThresholdDBFS: math.NaN(), MinSilence: time.Second, Window: 10 * time.Millisecond},
		{ThresholdDBFS: 1, MinSilence: time.Second, Window: 10 * time.Millisecond},
		{ThresholdDBFS: -40, MinSilence: 0, Window: 10 * time.Millisecond},
		{ThresholdDBFS: -40, MinSilence: time.Second, Window: 0},
		{ThresholdDBFS: -40, MinSilence: time.Second, Window: 10 * time.Millisecond, KeepPadding: -time.Nanosecond},
	}
	for _, options := range invalid {
		if _, err := DetectSilence(context.Background(), input, options); !errors.Is(err, ErrInvalidSilenceOptions) {
			t.Fatalf("options %+v error = %v, want ErrInvalidSilenceOptions", options, err)
		}
		input.Reset(readFixture(t, "testdata/input_pcm16.wav"))
	}
	defaults := DefaultSilenceOptions()
	if defaults.ThresholdDBFS != -40 || defaults.MinSilence != 500*time.Millisecond || defaults.Window != 10*time.Millisecond || defaults.KeepPadding != 100*time.Millisecond {
		t.Fatalf("unexpected silence defaults: %+v", defaults)
	}
}

func repeatPCM16(sample int16, frames int) []int16 {
	samples := make([]int16, frames)
	for i := range samples {
		samples[i] = sample
	}
	return samples
}
