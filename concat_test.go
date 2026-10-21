package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"time"
)

func TestConcatPreservesOrder(t *testing.T) {
	first := readFixture(t, "testdata/input_pcm16.wav")
	second := makePCM16WAVFixture([]int16{3000, 4000}, 8000, 1)
	dst := &memoryWriteSeeker{}
	if err := Concat(context.Background(), []io.Reader{bytes.NewReader(first), bytes.NewReader(second)}, dst, 0); err != nil {
		t.Fatal(err)
	}
	if got, want := samplesFromWAV(t, dst.data), []int16{1000, -1000, 2000, -2000, 3000, 4000}; !equalSamples(got, want) {
		t.Fatalf("concatenated samples = %v, want %v", got, want)
	}
}

func TestConcatCrossfade(t *testing.T) {
	first := makePCM16WAVFixture([]int16{1000, 2000, 3000, 4000}, 8000, 1)
	second := makePCM16WAVFixture([]int16{5000, 6000, 7000, 8000}, 8000, 1)
	dst := &memoryWriteSeeker{}
	if err := Concat(context.Background(), []io.Reader{bytes.NewReader(first), bytes.NewReader(second)}, dst, 250*time.Microsecond); err != nil {
		t.Fatal(err)
	}
	if got, want := samplesFromWAV(t, dst.data), []int16{1000, 2000, 3667, 5333, 7000, 8000}; !equalSamples(got, want) {
		t.Fatalf("crossfaded samples = %v, want %v", got, want)
	}
}

func TestConcatCrossfadeEqualsShortestInput(t *testing.T) {
	first := makePCM16WAVFixture([]int16{1000, 2000}, 8000, 1)
	second := makePCM16WAVFixture([]int16{4000, 5000}, 8000, 1)
	dst := &memoryWriteSeeker{}
	if err := Concat(context.Background(), []io.Reader{bytes.NewReader(first), bytes.NewReader(second)}, dst, 250*time.Microsecond); err != nil {
		t.Fatal(err)
	}
	if got, want := samplesFromWAV(t, dst.data), []int16{2000, 4000}; !equalSamples(got, want) {
		t.Fatalf("crossfaded samples = %v, want %v", got, want)
	}
}

func TestConcatCrossfadeAcrossMultipleSources(t *testing.T) {
	first := makePCM16WAVFixture([]int16{1000, 2000, 3000, 4000}, 8000, 1)
	second := makePCM16WAVFixture([]int16{5000, 6000, 7000, 8000}, 8000, 1)
	third := makePCM16WAVFixture([]int16{9000, 10000, 11000, 12000}, 8000, 1)
	dst := &memoryWriteSeeker{}
	if err := Concat(context.Background(), []io.Reader{bytes.NewReader(first), bytes.NewReader(second), bytes.NewReader(third)}, dst, 250*time.Microsecond); err != nil {
		t.Fatal(err)
	}
	if got, want := samplesFromWAV(t, dst.data), []int16{1000, 2000, 3667, 5333, 7667, 9333, 11000, 12000}; !equalSamples(got, want) {
		t.Fatalf("crossfaded samples = %v, want %v", got, want)
	}
}

func TestConcatRejectsIncompatibleStreams(t *testing.T) {
	first := makePCM16WAVFixture([]int16{1000, 2000}, 8000, 1)
	for _, second := range [][]byte{
		makePCM16WAVFixture([]int16{3000, 4000}, 16000, 1),
		makePCM16WAVFixture([]int16{3000, 4000, 5000, 6000}, 8000, 2),
	} {
		dst := &memoryWriteSeeker{}
		err := Concat(context.Background(), []io.Reader{bytes.NewReader(first), bytes.NewReader(second)}, dst, 0)
		if !errors.Is(err, ErrIncompatibleAudio) {
			t.Fatalf("error = %v, want ErrIncompatibleAudio", err)
		}
		if len(dst.data) != 0 {
			t.Fatal("incompatible input wrote partial WAV output")
		}
	}
}

func TestConcatRejectsInvalidCrossfade(t *testing.T) {
	fixture := readFixture(t, "testdata/input_pcm16.wav")
	for _, crossfade := range []time.Duration{-time.Nanosecond, time.Nanosecond, 625 * time.Microsecond} {
		err := Concat(context.Background(), []io.Reader{bytes.NewReader(fixture)}, &memoryWriteSeeker{}, crossfade)
		if !errors.Is(err, ErrInvalidCrossfade) {
			t.Fatalf("crossfade %s error = %v, want ErrInvalidCrossfade", crossfade, err)
		}
	}
}

func makePCM16WAVFixture(samples []int16, sampleRate, channels int) []byte {
	dataSize := len(samples) * 2
	data := make([]byte, 44+dataSize)
	copy(data[0:4], "RIFF")
	binary.LittleEndian.PutUint32(data[4:8], uint32(len(data)-8))
	copy(data[8:12], "WAVE")
	copy(data[12:16], "fmt ")
	binary.LittleEndian.PutUint32(data[16:20], 16)
	binary.LittleEndian.PutUint16(data[20:22], 1)
	binary.LittleEndian.PutUint16(data[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(data[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(data[28:32], uint32(sampleRate*channels*2))
	binary.LittleEndian.PutUint16(data[32:34], uint16(channels*2))
	binary.LittleEndian.PutUint16(data[34:36], 16)
	copy(data[36:40], "data")
	binary.LittleEndian.PutUint32(data[40:44], uint32(dataSize))
	for i, sample := range samples {
		binary.LittleEndian.PutUint16(data[44+i*2:46+i*2], uint16(sample))
	}
	return data
}
