package audio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
)

func TestOpenDecoderRejectsMPEG25MP3(t *testing.T) {
	data := []byte{0xff, 0xe3, 0x60, 0xc4}
	_, err := OpenDecoder(context.Background(), bytes.NewReader(data))
	if !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("error = %v, want ErrUnsupportedFormat", err)
	}
}

func TestOpenDecoderRejectsMidstreamID3v1Tag(t *testing.T) {
	frames := stripID3v2(t, readFixture(t, "testdata/input_cbr.mp3"))
	if len(frames) < 156 {
		t.Fatal("MP3 fixture has no complete first frame")
	}
	tag := make([]byte, 128)
	copy(tag, "TAG")
	data := append([]byte(nil), frames[:156]...)
	data = append(data, tag...)
	data = append(data, frames[156:]...)

	decoder, err := OpenDecoder(context.Background(), bytes.NewReader(data))
	if err != nil {
		if errors.Is(err, ErrMalformedAudio) {
			return
		}
		t.Fatal(err)
	}
	defer decoder.Close()
	if err := drainDecoder(decoder); !errors.Is(err, ErrMalformedAudio) {
		t.Fatalf("error = %v, want ErrMalformedAudio", err)
	}
}

func TestOpenDecoderAcceptsTrailingID3v1Tag(t *testing.T) {
	frames := stripID3v2(t, readFixture(t, "testdata/input_cbr.mp3"))
	tag := make([]byte, 128)
	copy(tag, "TAG")
	data := append(append([]byte(nil), frames...), tag...)
	decoder, err := OpenDecoder(context.Background(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()
	if got, want := countDecodedFrames(t, decoder), int64(1654272); got != want {
		t.Fatalf("decoded frames = %d, want %d", got, want)
	}
}

func countDecodedFrames(t *testing.T, decoder PCMReader) int64 {
	t.Helper()
	buffer := make([]int16, 1024*decoder.Info().Channels)
	var frames int64
	for {
		n, err := decoder.ReadFrames(buffer)
		frames += int64(n)
		if err == io.EOF {
			return frames
		}
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			t.Fatal("ReadFrames returned no frames without an error")
		}
	}
}
