package audio

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestOpenDecoderReturnsErrorOnCorruptMP3(t *testing.T) {
	decoder, err := OpenDecoder(context.Background(), bytes.NewReader(mp3PanicFixture()))
	if err != nil {
		if !errors.Is(err, ErrMalformedAudio) {
			t.Fatalf("open error = %v, want ErrMalformedAudio", err)
		}
		return
	}
	defer decoder.Close()

	buffer := make([]int16, 256*decoder.Info().Channels)
	for {
		n, err := decoder.ReadFrames(buffer)
		if err != nil {
			if !errors.Is(err, ErrMalformedAudio) {
				t.Fatalf("read error = %v, want ErrMalformedAudio", err)
			}
			return
		}
		if n == 0 {
			t.Fatal("decoder returned no frames without an error")
		}
	}
}

func TestOpenDecoderReturnsErrorOnCorruptFirstMP3Frame(t *testing.T) {
	data := []byte("ID3\x00\x00\x00\x00\x00\x00\x00")
	data = append(data, 0xff, 0xf3, 0x62, 0x00)
	body := make([]byte, 152)
	body[6] = 0xd6
	data = append(data, body...)
	data = append(data, 0)

	decoder, err := OpenDecoder(context.Background(), bytes.NewReader(data))
	if err != nil {
		if !errors.Is(err, ErrMalformedAudio) {
			t.Fatalf("open error = %v, want ErrMalformedAudio", err)
		}
		return
	}
	defer decoder.Close()
	if err := drainDecoder(decoder); !errors.Is(err, ErrMalformedAudio) {
		t.Fatalf("decode error = %v, want ErrMalformedAudio", err)
	}
}

func FuzzOpenDecoderMalformedMP3DoesNotPanic(f *testing.F) {
	f.Add(mp3PanicFixture())
	f.Add([]byte("not audio"))
	f.Fuzz(func(t *testing.T, data []byte) {
		decoder, err := OpenDecoder(context.Background(), bytes.NewReader(data))
		if err != nil {
			return
		}
		defer decoder.Close()
		channels := decoder.Info().Channels
		if channels <= 0 {
			t.Fatalf("invalid channel count: %d", channels)
		}
		buffer := make([]int16, 256*channels)
		for i := 0; i < 1024; i++ {
			n, err := decoder.ReadFrames(buffer)
			if n < 0 || n > 256 {
				t.Fatalf("ReadFrames returned %d frames for a 256-frame request", n)
			}
			if err != nil || n == 0 {
				return
			}
		}
	})
}

func mp3PanicFixture() []byte {
	data := []byte("ID3\x00\x00\x00\x00\x00\x00\x00")
	data = append(data, []byte("ID3\x00\x00\x00\x00\x00\x00\x23")...)
	data = append(data, make([]byte, 35)...)
	for _, frame := range []struct {
		header []byte
		size   int
	}{
		{[]byte{0xff, 0xf3, 0x60, 0xc4}, 156},
		{[]byte{0xff, 0xf3, 0x62, 0xc4}, 157},
		{[]byte{0xff, 0xf3, 0x62, 0xc4}, 157},
		{[]byte{0xff, 0xf3, 0x62, 0xc4}, 157},
		{[]byte{0xff, 0xf3, 0x60, 0xc4}, 156},
		{[]byte{0xff, 0xf3, 0x62, 0xc4}, 157},
	} {
		data = append(data, frame.header...)
		data = append(data, make([]byte, frame.size-4)...)
	}
	data = append(data, 0xff, 0xf3, 0x62, 0x00)
	body := make([]byte, 152)
	body[6] = 0xd6
	data = append(data, body...)
	data = append(data, 0)
	return data
}
