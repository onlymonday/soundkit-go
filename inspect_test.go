package audio

import (
	"bytes"
	"context"
	"testing"
	"time"
)

func TestInspectWAV(t *testing.T) {
	src := &trackedReader{Reader: bytes.NewReader(readFixture(t, "testdata/input_pcm16.wav"))}
	info, err := Inspect(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if info.Format != FormatWAV || info.SampleRate != 8000 || info.Channels != 1 || info.Frames != 4 || info.Duration != 500*time.Microsecond {
		t.Fatalf("unexpected WAV info: %+v", info)
	}
	if src.closed {
		t.Fatal("inspection closed caller-owned input")
	}
}

func TestInspectMP3(t *testing.T) {
	info, err := Inspect(context.Background(), bytes.NewReader(readFixture(t, "testdata/input_id3.mp3")))
	if err != nil {
		t.Fatal(err)
	}
	if info.Format != FormatMP3 || info.SampleRate != 22050 || info.Channels != 2 || info.Frames != 1654272 {
		t.Fatalf("unexpected MP3 info: %+v", info)
	}
	wantDuration := time.Duration(info.Frames) * time.Second / time.Duration(info.SampleRate)
	if info.Duration != wantDuration {
		t.Fatalf("duration = %s, want %s", info.Duration, wantDuration)
	}
}
