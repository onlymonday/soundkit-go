package audio

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"testing"
	"time"
)

func TestDetectFormatByContent(t *testing.T) {
	wavData := readFixture(t, "testdata/input_pcm16.wav")
	mp3WithID3 := readFixture(t, "testdata/input_id3.mp3")
	mp3FrameSync := stripID3v2(t, readFixture(t, "testdata/input_cbr.mp3"))

	for _, test := range []struct {
		name string
		data []byte
		want Format
	}{
		{name: "wav", data: wavData, want: FormatWAV},
		{name: "mp3 with ID3", data: mp3WithID3, want: FormatMP3},
		{name: "mp3 frame sync", data: mp3FrameSync, want: FormatMP3},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := detectFormat(bufio.NewReader(bytes.NewReader(test.data)))
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("format = %q, want %q", got, test.want)
			}
		})
	}
}

func TestOpenDecoderWAV(t *testing.T) {
	decoder, err := OpenDecoder(context.Background(), bytes.NewReader(readFixture(t, "testdata/input_pcm16.wav")))
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()

	info := decoder.Info()
	if info.Format != FormatWAV || info.SampleRate != 8000 || info.Channels != 1 || info.Frames != 4 || info.Duration != 500*time.Microsecond {
		t.Fatalf("unexpected WAV info: %+v", info)
	}

	got := readAllSamples(t, decoder, 2)
	want := []int16{1000, -1000, 2000, -2000}
	if !equalSamples(got, want) {
		t.Fatalf("samples = %v, want %v", got, want)
	}
}

func TestOpenDecoderWAVSkipsOddChunkPadding(t *testing.T) {
	base := readFixture(t, "testdata/input_pcm16.wav")
	data := append([]byte(nil), base[:36]...)
	data = append(data, 'J', 'U', 'N', 'K', 1, 0, 0, 0, 0x7f, 0)
	data = append(data, base[36:]...)
	binary.LittleEndian.PutUint32(data[4:8], uint32(len(data)-8))

	decoder, err := OpenDecoder(context.Background(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()
	got := readAllSamples(t, decoder, 2)
	if want := []int16{1000, -1000, 2000, -2000}; !equalSamples(got, want) {
		t.Fatalf("samples = %v, want %v", got, want)
	}
}

func TestOpenDecoderWAVDataBeforeFormat(t *testing.T) {
	base := readFixture(t, "testdata/input_pcm16.wav")
	data := append([]byte(nil), base[:12]...)
	data = append(data, base[36:]...)
	data = append(data, base[12:36]...)
	binary.LittleEndian.PutUint32(data[4:8], uint32(len(data)-8))

	decoder, err := OpenDecoder(context.Background(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()
	if got, want := readAllSamples(t, decoder, 2), []int16{1000, -1000, 2000, -2000}; !equalSamples(got, want) {
		t.Fatalf("samples = %v, want %v", got, want)
	}
}

func TestOpenDecoderRejectsZeroRIFFSize(t *testing.T) {
	data := readFixture(t, "testdata/input_pcm16.wav")
	binary.LittleEndian.PutUint32(data[4:8], 0)
	_, err := OpenDecoder(context.Background(), bytes.NewReader(data))
	if !errors.Is(err, ErrMalformedAudio) {
		t.Fatalf("error = %v, want ErrMalformedAudio", err)
	}
}

func TestOpenDecoderRejectsUnaccountedWAVBytesAfterZeroDataSize(t *testing.T) {
	data := readFixture(t, "testdata/input_pcm16.wav")
	binary.LittleEndian.PutUint32(data[40:44], 0)
	_, err := OpenDecoder(context.Background(), bytes.NewReader(data))
	if !errors.Is(err, ErrMalformedAudio) {
		t.Fatalf("error = %v, want ErrMalformedAudio", err)
	}
}

func TestOpenDecoderAcceptsEmptyWAVWithTrailingChunk(t *testing.T) {
	base := readFixture(t, "testdata/input_pcm16.wav")
	data := append([]byte(nil), base[:44]...)
	data = append(data, 'J', 'U', 'N', 'K', 4, 0, 0, 0, 1, 2, 3, 4)
	binary.LittleEndian.PutUint32(data[4:8], uint32(len(data)-8))
	binary.LittleEndian.PutUint32(data[40:44], 0)

	decoder, err := OpenDecoder(context.Background(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()
	if info := decoder.Info(); info.Frames != 0 || info.Duration != 0 {
		t.Fatalf("empty WAV info = %+v", info)
	}
	if n, err := decoder.ReadFrames(make([]int16, 2)); n != 0 || err != io.EOF {
		t.Fatalf("ReadFrames = %d, %v; want 0, EOF", n, err)
	}
}

func TestOpenDecoderRejectsPlaceholderWAVSizes(t *testing.T) {
	for _, field := range []string{"RIFF", "data"} {
		t.Run(field, func(t *testing.T) {
			data := readFixture(t, "testdata/input_pcm16.wav")
			if field == "RIFF" {
				binary.LittleEndian.PutUint32(data[4:8], ^uint32(0))
			} else {
				binary.LittleEndian.PutUint32(data[40:44], ^uint32(0))
			}
			_, err := OpenDecoder(context.Background(), bytes.NewReader(data))
			if !errors.Is(err, ErrMalformedAudio) {
				t.Fatalf("error = %v, want ErrMalformedAudio", err)
			}
		})
	}
}

func TestOpenDecoderRejectsOddWAVDataSize(t *testing.T) {
	data := readFixture(t, "testdata/input_pcm16.wav")
	binary.LittleEndian.PutUint32(data[40:44], 7)
	_, err := OpenDecoder(context.Background(), bytes.NewReader(data))
	if !errors.Is(err, ErrMalformedAudio) {
		t.Fatalf("error = %v, want ErrMalformedAudio", err)
	}
}

func TestOpenDecoderRejectsUnsupportedWAVBitDepth(t *testing.T) {
	data := readFixture(t, "testdata/input_pcm16.wav")
	binary.LittleEndian.PutUint16(data[34:36], 24)
	_, err := OpenDecoder(context.Background(), bytes.NewReader(data))
	if !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("error = %v, want ErrUnsupportedFormat", err)
	}
}

func TestOpenDecoderWAVSpoolsNonSeekableReader(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	decoder, err := OpenDecoder(context.Background(), readerOnly{Reader: bytes.NewReader(readFixture(t, "testdata/input_pcm16.wav"))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })

	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("temporary files before close = %d, want 1", len(entries))
	}
	got := readAllSamples(t, decoder, 2)
	if want := []int16{1000, -1000, 2000, -2000}; !equalSamples(got, want) {
		t.Fatalf("samples = %v, want %v", got, want)
	}
	if err := decoder.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err = os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("temporary files after close = %d, want 0", len(entries))
	}
}

func TestOpenDecoderDoesNotCloseCallerInput(t *testing.T) {
	src := &trackedReadSeeker{Reader: bytes.NewReader(readFixture(t, "testdata/input_pcm16.wav"))}
	decoder, err := OpenDecoder(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if err := decoder.Close(); err != nil {
		t.Fatal(err)
	}
	if src.closed {
		t.Fatal("decoder closed caller-owned input")
	}
}

func TestOpenDecoderMP3WithID3(t *testing.T) {
	decoder, err := OpenDecoder(context.Background(), bytes.NewReader(readFixture(t, "testdata/input_id3.mp3")))
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()

	info := decoder.Info()
	if info.Format != FormatMP3 || info.SampleRate != 22050 || info.Channels != 2 {
		t.Fatalf("unexpected MP3 info: %+v", info)
	}
	got := make([]int16, 16*info.Channels)
	n, err := decoder.ReadFrames(got)
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if n == 0 || n > 16 {
		t.Fatalf("ReadFrames returned %d frames for a 16-frame request", n)
	}
}

func TestOpenDecoderMP3MonoReportsStereoPCM(t *testing.T) {
	decoder := openFixture(t, "testdata/input_cbr.mp3")
	defer decoder.Close()
	info := decoder.Info()
	if info.SampleRate != 22050 || info.Channels != 2 || info.Format != FormatMP3 {
		t.Fatalf("unexpected decoded mono MP3 info: %+v", info)
	}
}

func TestOpenDecoderMP3Stereo(t *testing.T) {
	decoder := openFixture(t, "testdata/input_stereo.mp3")
	defer decoder.Close()
	info := decoder.Info()
	if info.SampleRate != 44100 || info.Channels != 2 || info.Format != FormatMP3 {
		t.Fatalf("unexpected stereo MP3 info: %+v", info)
	}
	if got := readAllSamples(t, decoder, 64); len(got) == 0 {
		t.Fatal("stereo MP3 produced no samples")
	}
}

func TestOpenDecoderMP3FrameSync(t *testing.T) {
	data := stripID3v2(t, readFixture(t, "testdata/input_cbr.mp3"))
	decoder, err := OpenDecoder(context.Background(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()

	info := decoder.Info()
	if info.SampleRate != 22050 || info.Channels != 2 {
		t.Fatalf("unexpected MP3 info: %+v", info)
	}
	got := make([]int16, 8*info.Channels)
	n, err := decoder.ReadFrames(got)
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if n == 0 || n > 8 {
		t.Fatalf("ReadFrames returned %d frames for an 8-frame request", n)
	}
}

func TestOpenDecoderMP3VBR(t *testing.T) {
	cbr := openFixture(t, "testdata/input_cbr.mp3")
	defer cbr.Close()
	cbrSamples := readAllSamples(t, cbr, 257)

	vbr := openFixture(t, "testdata/input_vbr.mp3")
	defer vbr.Close()
	vbrSamples := readAllSamples(t, vbr, 257)
	if len(vbrSamples) != len(cbrSamples) {
		t.Fatalf("VBR decoded %d samples, CBR decoded %d", len(vbrSamples), len(cbrSamples))
	}
	info := vbr.Info()
	frames := int64(len(vbrSamples) / info.Channels)
	if info.Frames != frames {
		t.Fatalf("decoded frames = %d, want %d", info.Frames, frames)
	}
	wantDuration := time.Duration(frames) * time.Second / time.Duration(info.SampleRate)
	if info.Duration != wantDuration {
		t.Fatalf("duration = %s, want %s", info.Duration, wantDuration)
	}
}

func TestOpenDecoderRejectsMalformedInput(t *testing.T) {
	frameSync := stripID3v2(t, readFixture(t, "testdata/input_cbr.mp3"))[:4]
	truncatedMP3 := stripID3v2(t, readFixture(t, "testdata/input_cbr.mp3"))
	truncatedMP3 = truncatedMP3[:len(truncatedMP3)-100]
	truncatedWAV := []byte("RIFF\x04\x00\x00\x00WAVE")
	truncatedID3 := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, 16}

	for _, test := range []struct {
		name string
		data []byte
		want error
	}{
		{name: "unsupported data", data: []byte("not audio"), want: ErrUnsupportedFormat},
		{name: "truncated WAV", data: truncatedWAV, want: ErrMalformedAudio},
		{name: "truncated ID3", data: truncatedID3, want: ErrMalformedAudio},
		{name: "truncated MP3 frame", data: frameSync, want: ErrMalformedAudio},
		{name: "truncated final MP3 frame", data: truncatedMP3, want: ErrMalformedAudio},
	} {
		t.Run(test.name, func(t *testing.T) {
			decoder, err := OpenDecoder(context.Background(), bytes.NewReader(test.data))
			if err == nil {
				defer decoder.Close()
				err = drainDecoder(decoder)
			}
			if !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want errors.Is(_, %v)", err, test.want)
			}
		})
	}
}

func TestOpenDecoderRejectsTruncatedWAVPayload(t *testing.T) {
	data := readFixture(t, "testdata/input_pcm16.wav")
	data = data[:len(data)-2]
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

func TestOpenDecoderRejectsUnsupportedWAVSubformat(t *testing.T) {
	data := readFixture(t, "testdata/input_pcm16.wav")
	binary.LittleEndian.PutUint16(data[20:22], 3)
	_, err := OpenDecoder(context.Background(), bytes.NewReader(data))
	if !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("error = %v, want ErrUnsupportedFormat", err)
	}
}

func TestPCMReaderRejectsUnalignedBuffer(t *testing.T) {
	decoder := openFixture(t, "testdata/input_id3.mp3")
	defer decoder.Close()
	if _, err := decoder.ReadFrames(make([]int16, 3)); err == nil {
		t.Fatal("expected a buffer not divisible by channel count to be rejected")
	}
}

func TestOpenDecoderRejectsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := OpenDecoder(ctx, bytes.NewReader(readFixture(t, "testdata/input_pcm16.wav")))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

type readerOnly struct {
	io.Reader
}

type trackedReadSeeker struct {
	*bytes.Reader
	closed bool
}

func (r *trackedReadSeeker) Close() error {
	r.closed = true
	return nil
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func stripID3v2(t *testing.T, data []byte) []byte {
	t.Helper()
	if len(data) < 10 || string(data[:3]) != "ID3" {
		t.Fatal("fixture does not start with an ID3v2 tag")
	}
	size := int(data[6]&0x7f)<<21 | int(data[7]&0x7f)<<14 | int(data[8]&0x7f)<<7 | int(data[9]&0x7f)
	end := 10 + size
	if data[5]&0x10 != 0 {
		end += 10
	}
	if end >= len(data) {
		t.Fatal("ID3v2 tag exceeds fixture length")
	}
	return data[end:]
}

func openFixture(t *testing.T, name string) PCMReader {
	t.Helper()
	decoder, err := OpenDecoder(context.Background(), bytes.NewReader(readFixture(t, name)))
	if err != nil {
		t.Fatal(err)
	}
	return decoder
}

func readAllSamples(t *testing.T, decoder PCMReader, blockFrames int) []int16 {
	t.Helper()
	channels := decoder.Info().Channels
	buf := make([]int16, blockFrames*channels)
	var samples []int16
	for {
		n, err := decoder.ReadFrames(buf)
		if n < 0 || n > blockFrames {
			t.Fatalf("ReadFrames returned %d frames for a %d-frame request", n, blockFrames)
		}
		samples = append(samples, buf[:n*channels]...)
		if err == io.EOF {
			return samples
		}
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			t.Fatal("ReadFrames returned no frames without an error")
		}
	}
}

func drainDecoder(decoder PCMReader) error {
	buf := make([]int16, 512*decoder.Info().Channels)
	for {
		_, err := decoder.ReadFrames(buf)
		if err != nil {
			return err
		}
	}
}

func equalSamples(a, b []int16) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
