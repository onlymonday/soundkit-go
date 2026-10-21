package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"testing"
)

func TestConvertWAVToWAV(t *testing.T) {
	src := &trackedReader{Reader: bytes.NewReader(readFixture(t, "testdata/input_pcm16.wav"))}
	dst := &memoryWriteSeeker{}
	if err := ConvertToWAV(context.Background(), src, dst); err != nil {
		t.Fatal(err)
	}
	if src.closed || dst.closed || dst.offset != int64(len(dst.data)) {
		t.Fatal("conversion closed a caller-owned stream or left the output at the wrong position")
	}
	assertPCM16WAVHeader(t, dst.data, 8000, 1, 4)
	wantSamples := []byte{0xe8, 0x03, 0x18, 0xfc, 0xd0, 0x07, 0x30, 0xf8}
	if !bytes.Equal(dst.data[44:], wantSamples) {
		t.Fatalf("PCM payload = %v, want %v", dst.data[44:], wantSamples)
	}
}

func TestConvertMP3ToWAV(t *testing.T) {
	dst, err := os.CreateTemp(t.TempDir(), "converted-*.wav")
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()

	if err := ConvertToWAV(context.Background(), bytes.NewReader(readFixture(t, "testdata/input_stereo.mp3")), dst); err != nil {
		t.Fatal(err)
	}
	if _, err := dst.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(dst)
	if err != nil {
		t.Fatal(err)
	}
	assertPCM16WAVHeader(t, data, 44100, 2, 16*1152)
	nonzero := false
	for _, sample := range data[44:] {
		if sample != 0 {
			nonzero = true
			break
		}
	}
	if !nonzero {
		t.Fatal("converted PCM payload is silent")
	}
}

func assertPCM16WAVHeader(t *testing.T, data []byte, sampleRate, channels, frames int) {
	t.Helper()
	if len(data) < 44 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" || string(data[12:16]) != "fmt " || string(data[36:40]) != "data" {
		t.Fatalf("invalid WAV header: %x", data[:min(len(data), 44)])
	}
	dataSize := uint32(frames * channels * 2)
	if binary.LittleEndian.Uint32(data[4:8]) != uint32(len(data)-8) || binary.LittleEndian.Uint16(data[20:22]) != 1 || binary.LittleEndian.Uint16(data[22:24]) != uint16(channels) || binary.LittleEndian.Uint32(data[24:28]) != uint32(sampleRate) || binary.LittleEndian.Uint32(data[28:32]) != uint32(sampleRate*channels*2) || binary.LittleEndian.Uint16(data[32:34]) != uint16(channels*2) || binary.LittleEndian.Uint16(data[34:36]) != 16 || binary.LittleEndian.Uint32(data[40:44]) != dataSize {
		t.Fatalf("unexpected WAV header fields: %x", data[:44])
	}
	if len(data) != 44+int(dataSize) {
		t.Fatalf("WAV length = %d, want %d", len(data), 44+dataSize)
	}
}

type trackedReader struct {
	io.Reader
	closed bool
}

func (r *trackedReader) Close() error {
	r.closed = true
	return nil
}

type memoryWriteSeeker struct {
	data   []byte
	offset int64
	closed bool
}

func (w *memoryWriteSeeker) Write(p []byte) (int, error) {
	end := w.offset + int64(len(p))
	if end > int64(len(w.data)) {
		w.data = append(w.data, make([]byte, int(end)-len(w.data))...)
	}
	copy(w.data[int(w.offset):int(end)], p)
	w.offset = end
	return len(p), nil
}

func (w *memoryWriteSeeker) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = w.offset + offset
	case io.SeekEnd:
		next = int64(len(w.data)) + offset
	default:
		return 0, errors.New("invalid seek whence")
	}
	if next < 0 {
		return 0, errors.New("negative seek offset")
	}
	w.offset = next
	return next, nil
}

func (w *memoryWriteSeeker) Close() error {
	w.closed = true
	return nil
}
