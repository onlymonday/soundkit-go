package audio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestTrimFrameBoundaries(t *testing.T) {
	dst := &memoryWriteSeeker{}
	err := Trim(context.Background(), bytes.NewReader(readFixture(t, "testdata/input_pcm16.wav")), dst, 125*time.Microsecond, 375*time.Microsecond)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := samplesFromWAV(t, dst.data), []int16{-1000, 2000}; !equalSamples(got, want) {
		t.Fatalf("trimmed samples = %v, want %v", got, want)
	}
}

func TestTrimClampsEndToEOF(t *testing.T) {
	dst := &memoryWriteSeeker{}
	err := Trim(context.Background(), bytes.NewReader(readFixture(t, "testdata/input_pcm16.wav")), dst, 250*time.Microsecond, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := samplesFromWAV(t, dst.data), []int16{2000, -2000}; !equalSamples(got, want) {
		t.Fatalf("trimmed samples = %v, want %v", got, want)
	}
}

func TestTrimFloorsEndBetweenFrames(t *testing.T) {
	dst := &memoryWriteSeeker{}
	if err := Trim(context.Background(), bytes.NewReader(readFixture(t, "testdata/input_pcm16.wav")), dst, 0, 200*time.Microsecond); err != nil {
		t.Fatal(err)
	}
	if got, want := samplesFromWAV(t, dst.data), []int16{1000}; !equalSamples(got, want) {
		t.Fatalf("trimmed samples = %v, want %v", got, want)
	}
}

func TestTrimRejectsInvalidRange(t *testing.T) {
	for _, test := range []struct {
		name       string
		start, end time.Duration
	}{
		{name: "negative start", start: -time.Nanosecond, end: time.Second},
		{name: "empty range", start: 125 * time.Microsecond, end: 125 * time.Microsecond},
		{name: "reversed range", start: 250 * time.Microsecond, end: 125 * time.Microsecond},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := Trim(context.Background(), bytes.NewReader(readFixture(t, "testdata/input_pcm16.wav")), &memoryWriteSeeker{}, test.start, test.end); err == nil {
				t.Fatal("expected invalid range to be rejected")
			}
		})
	}
}

func TestTrimRejectsStartAtOrAfterEOF(t *testing.T) {
	for _, start := range []time.Duration{500 * time.Microsecond, 625 * time.Microsecond} {
		err := Trim(context.Background(), bytes.NewReader(readFixture(t, "testdata/input_pcm16.wav")), &memoryWriteSeeker{}, start, start+125*time.Microsecond)
		if !errors.Is(err, ErrTrimStartOutOfRange) {
			t.Fatalf("start %s error = %v, want ErrTrimStartOutOfRange", start, err)
		}
	}
}

func TestSplitByDurationFullAndPartialSegments(t *testing.T) {
	var outputs []*memoryWriteSeeker
	var indices []int
	factory := func(index int) (io.WriteSeeker, error) {
		indices = append(indices, index)
		writer := &memoryWriteSeeker{}
		outputs = append(outputs, writer)
		return writer, nil
	}

	err := SplitByDuration(context.Background(), bytes.NewReader(readFixture(t, "testdata/input_pcm16.wav")), factory, 375*time.Microsecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 2 || indices[0] != 0 || indices[1] != 1 {
		t.Fatalf("output indices = %v, want [0 1]", indices)
	}
	for i, want := range [][]int16{{1000, -1000, 2000}, {-2000}} {
		if got := samplesFromWAV(t, outputs[i].data); !equalSamples(got, want) {
			t.Fatalf("segment %d samples = %v, want %v", i, got, want)
		}
	}
}

func TestSplitByDurationCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var outputs int
	factory := func(index int) (io.WriteSeeker, error) {
		outputs++
		cancel()
		return &memoryWriteSeeker{}, nil
	}

	err := SplitByDuration(ctx, bytes.NewReader(readFixture(t, "testdata/input_pcm16.wav")), factory, 125*time.Microsecond)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if outputs != 1 {
		t.Fatalf("output factory calls = %d, want 1", outputs)
	}
}

func samplesFromWAV(t *testing.T, data []byte) []int16 {
	t.Helper()
	decoder, err := OpenDecoder(context.Background(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()
	return readAllSamples(t, decoder, 2)
}
