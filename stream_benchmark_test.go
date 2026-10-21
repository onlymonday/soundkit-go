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

func BenchmarkStreamTrim10Minutes(b *testing.B) {
	data := makeTenMinutePCM16WAV()
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		src := &benchmarkReadSeeker{reader: bytes.NewReader(data)}
		dst := &benchmarkWriteSeeker{}
		if err := Trim(context.Background(), src, dst, 599*time.Second, 599*time.Second+500*time.Millisecond); err != nil {
			b.Fatal(err)
		}
		if src.maxRead > pcmBlockSamples*2 {
			b.Fatalf("source read size = %d bytes, want at most %d", src.maxRead, pcmBlockSamples*2)
		}
	}
}

func BenchmarkSilenceSplit10Minutes(b *testing.B) {
	data := makeTenMinutePCM16WAV()
	options := SilenceOptions{
		ThresholdDBFS: -40,
		MinSilence:    500 * time.Millisecond,
		Window:        10 * time.Millisecond,
		KeepPadding:   100 * time.Millisecond,
	}
	factory := func(index int) (io.WriteSeeker, error) {
		return &benchmarkWriteSeeker{}, nil
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		src := &benchmarkReadSeeker{reader: bytes.NewReader(data)}
		if err := SplitOnSilence(context.Background(), src, factory, options); err != nil {
			b.Fatal(err)
		}
		if src.maxRead > pcmBlockSamples*2 {
			b.Fatalf("source read size = %d bytes, want at most %d", src.maxRead, pcmBlockSamples*2)
		}
	}
}

func makeTenMinutePCM16WAV() []byte {
	const sampleRate = 8000
	const frames = 10 * 60 * sampleRate
	dataBytes := frames * 2
	data := make([]byte, 44+dataBytes)
	copy(data[0:4], "RIFF")
	binary.LittleEndian.PutUint32(data[4:8], uint32(len(data)-8))
	copy(data[8:12], "WAVE")
	copy(data[12:16], "fmt ")
	binary.LittleEndian.PutUint32(data[16:20], 16)
	binary.LittleEndian.PutUint16(data[20:22], 1)
	binary.LittleEndian.PutUint16(data[22:24], 1)
	binary.LittleEndian.PutUint32(data[24:28], sampleRate)
	binary.LittleEndian.PutUint32(data[28:32], sampleRate*2)
	binary.LittleEndian.PutUint16(data[32:34], 2)
	binary.LittleEndian.PutUint16(data[34:36], 16)
	copy(data[36:40], "data")
	binary.LittleEndian.PutUint32(data[40:44], uint32(dataBytes))
	for frame := 0; frame < frames; frame++ {
		sample := int16(1000)
		if frame%(60*sampleRate) < sampleRate {
			sample = 0
		}
		binary.LittleEndian.PutUint16(data[44+frame*2:46+frame*2], uint16(sample))
	}
	return data
}

type benchmarkReadSeeker struct {
	reader  *bytes.Reader
	maxRead int
}

func (r *benchmarkReadSeeker) Read(p []byte) (int, error) {
	if len(p) > r.maxRead {
		r.maxRead = len(p)
	}
	return r.reader.Read(p)
}

func (r *benchmarkReadSeeker) Seek(offset int64, whence int) (int64, error) {
	return r.reader.Seek(offset, whence)
}

type benchmarkWriteSeeker struct {
	offset int64
	size   int64
}

func (w *benchmarkWriteSeeker) Write(p []byte) (int, error) {
	w.offset += int64(len(p))
	if w.offset > w.size {
		w.size = w.offset
	}
	return len(p), nil
}

func (w *benchmarkWriteSeeker) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = w.offset + offset
	case io.SeekEnd:
		next = w.size + offset
	default:
		return 0, errors.New("invalid seek whence")
	}
	if next < 0 {
		return 0, errors.New("negative seek offset")
	}
	w.offset = next
	return next, nil
}
