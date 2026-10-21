package audio

import (
	"bytes"
	"io"
	"os"
	"testing"

	pcm "github.com/go-audio/audio"
	"github.com/go-audio/wav"
	"github.com/hajimehoshi/go-mp3"
)

func TestWAVDependencyDecodesPCM16Fixture(t *testing.T) {
	f, err := os.Open("testdata/input_pcm16.wav")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	decoder := wav.NewDecoder(f)
	decoder.ReadInfo()
	if err := decoder.Err(); err != nil {
		t.Fatal(err)
	}
	if decoder.WavAudioFormat != 1 || decoder.SampleRate != 8000 || decoder.NumChans != 1 || decoder.BitDepth != 16 {
		t.Fatalf("unexpected WAV format: type=%d rate=%d channels=%d bits=%d", decoder.WavAudioFormat, decoder.SampleRate, decoder.NumChans, decoder.BitDepth)
	}

	buf := &pcm.IntBuffer{Data: make([]int, 4)}
	n, err := decoder.PCMBuffer(buf)
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Fatalf("got %d samples, want 4", n)
	}
	want := []int{1000, -1000, 2000, -2000}
	for i, got := range buf.Data {
		if got != want[i] {
			t.Fatalf("sample %d = %d, want %d", i, got, want[i])
		}
	}
}

func TestMP3DependencyDecodesFixtureAsPCM(t *testing.T) {
	f, err := os.Open("testdata/input_cbr.mp3")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	decoder, err := mp3.NewDecoder(f)
	if err != nil {
		t.Fatal(err)
	}
	if decoder.SampleRate() <= 0 {
		t.Fatalf("invalid sample rate: %d", decoder.SampleRate())
	}
	buf := make([]byte, 4096)
	n, err := decoder.Read(buf)
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if n == 0 || n%4 != 0 {
		t.Fatalf("decoded bytes = %d, want a non-zero stereo PCM block", n)
	}
}

func TestMP3DependencySkipsID3Tag(t *testing.T) {
	f, err := os.Open("testdata/input_id3.mp3")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	decoder, err := mp3.NewDecoder(f)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1024)
	n, err := decoder.Read(buf)
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if n == 0 || n%4 != 0 {
		t.Fatalf("decoded bytes = %d, want a non-zero stereo PCM block", n)
	}
}

func TestMP3DecoderRejectsEmptyInput(t *testing.T) {
	if _, err := mp3.NewDecoder(bytes.NewReader(nil)); err == nil {
		t.Fatal("expected empty MP3 input to be rejected")
	}
}
