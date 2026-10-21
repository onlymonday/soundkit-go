package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"

	gomaudio "github.com/go-audio/audio"
	wave "github.com/go-audio/wav"
)

type wavPCMReader struct {
	decoder    *wave.Decoder
	info       AudioInfo
	framesRead int64
	ctx        context.Context
	buffer     gomaudio.IntBuffer
	owned      *os.File
	closed     bool
}

func newWAVPCMReader(ctx context.Context, src io.ReadSeeker, owned *os.File) (PCMReader, error) {
	cleanup := func() {
		if owned != nil {
			_ = closeTempFile(owned)
		}
	}
	if err := ctx.Err(); err != nil {
		cleanup()
		return nil, err
	}

	start, err := src.Seek(0, io.SeekCurrent)
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("%w: read WAV input position: %v", ErrMalformedAudio, err)
	}
	decoder := wave.NewDecoder(src)
	decoder.ReadInfo()
	if err := decoder.Err(); err != nil {
		cleanup()
		return nil, fmt.Errorf("%w: read WAV header: %v", ErrMalformedAudio, err)
	}
	if decoder.WavAudioFormat == 0 || decoder.BitDepth == 0 || decoder.SampleRate == 0 || decoder.NumChans == 0 {
		cleanup()
		return nil, fmt.Errorf("%w: incomplete WAV format information", ErrMalformedAudio)
	}
	if decoder.WavAudioFormat != 1 || decoder.BitDepth != 16 {
		cleanup()
		return nil, fmt.Errorf("%w: WAV requires PCM 16-bit samples", ErrUnsupportedFormat)
	}
	if err := decoder.FwdToPCM(); err != nil {
		cleanup()
		return nil, fmt.Errorf("%w: locate WAV data: %v", ErrMalformedAudio, err)
	}
	if err := decoder.Err(); err != nil {
		cleanup()
		return nil, fmt.Errorf("%w: locate WAV data: %v", ErrMalformedAudio, err)
	}
	if decoder.PCMChunk == nil {
		cleanup()
		return nil, fmt.Errorf("%w: WAV data chunk is missing", ErrMalformedAudio)
	}

	channels := int(decoder.NumChans)
	frameBytes := channels * 2
	dataSize, err := wavPCMDataSize(src, start)
	if err != nil {
		cleanup()
		return nil, err
	}
	if int64(dataSize)%int64(frameBytes) != 0 {
		cleanup()
		return nil, fmt.Errorf("%w: WAV data does not contain whole PCM frames", ErrMalformedAudio)
	}
	frames := int64(dataSize) / int64(frameBytes)
	return &wavPCMReader{
		decoder: decoder,
		info: AudioInfo{
			Format:     FormatWAV,
			SampleRate: int(decoder.SampleRate),
			Channels:   channels,
			Frames:     frames,
			Duration:   durationForFrames(frames, int(decoder.SampleRate)),
		},
		ctx:   ctx,
		owned: owned,
	}, nil
}

func (r *wavPCMReader) Info() AudioInfo {
	return r.info
}

func (r *wavPCMReader) ReadFrames(dst []int16) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if err := validatePCMBuffer(dst, r.info.Channels); err != nil {
		return 0, err
	}
	if len(dst) == 0 {
		return 0, nil
	}
	remaining := r.info.Frames - r.framesRead
	if remaining <= 0 {
		return 0, io.EOF
	}
	sampleCount := len(dst)
	if maxSamples := int(remaining) * r.info.Channels; sampleCount > maxSamples {
		sampleCount = maxSamples
	}
	if cap(r.buffer.Data) < sampleCount {
		r.buffer.Data = make([]int, sampleCount)
	} else {
		r.buffer.Data = r.buffer.Data[:sampleCount]
	}

	n, err := r.decoder.PCMBuffer(&r.buffer)
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, fmt.Errorf("%w: decode WAV samples: %v", ErrMalformedAudio, err)
	}
	if n < 0 || n > sampleCount {
		return 0, fmt.Errorf("%w: invalid WAV sample count", ErrMalformedAudio)
	}
	if n == 0 {
		return 0, fmt.Errorf("%w: WAV data ended after %d of %d frames", ErrMalformedAudio, r.framesRead, r.info.Frames)
	}
	if n%r.info.Channels != 0 {
		return 0, fmt.Errorf("%w: WAV data ended within a sample frame", ErrMalformedAudio)
	}
	for i := 0; i < n; i++ {
		dst[i] = int16(r.buffer.Data[i])
	}
	frames := n / r.info.Channels
	r.framesRead += int64(frames)
	return frames, nil
}

func (r *wavPCMReader) Close() error {
	if r.closed {
		return nil
	}
	r.closed = true
	if r.owned == nil {
		return nil
	}
	return closeTempFile(r.owned)
}

func closeTempFile(file *os.File) error {
	name := file.Name()
	closeErr := file.Close()
	removeErr := os.Remove(name)
	if errors.Is(removeErr, os.ErrNotExist) {
		removeErr = nil
	}
	return errors.Join(closeErr, removeErr)
}

func wavPCMDataSize(src io.ReadSeeker, start int64) (size uint32, resultErr error) {
	position, err := src.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, fmt.Errorf("%w: read WAV input position: %v", ErrMalformedAudio, err)
	}
	defer func() {
		if _, err := src.Seek(position, io.SeekStart); err != nil && resultErr == nil {
			resultErr = fmt.Errorf("%w: restore WAV input position: %v", ErrMalformedAudio, err)
		}
	}()
	if _, err := src.Seek(start, io.SeekStart); err != nil {
		return 0, fmt.Errorf("%w: seek to WAV header: %v", ErrMalformedAudio, err)
	}
	header := make([]byte, 12)
	if _, err := io.ReadFull(src, header); err != nil {
		return 0, fmt.Errorf("%w: read RIFF header: %v", ErrMalformedAudio, err)
	}
	if string(header[:4]) != "RIFF" || string(header[8:12]) != "WAVE" {
		return 0, fmt.Errorf("%w: invalid RIFF/WAVE header", ErrMalformedAudio)
	}
	riffEnd := start + 8 + int64(binary.LittleEndian.Uint32(header[4:8]))
	offset := start + 12
	chunkHeader := make([]byte, 8)
	var dataSize uint32
	foundData := false
	for offset < riffEnd {
		if offset+8 > riffEnd {
			return 0, fmt.Errorf("%w: incomplete RIFF chunk header", ErrMalformedAudio)
		}
		if _, err := src.Seek(offset, io.SeekStart); err != nil {
			return 0, fmt.Errorf("%w: seek to RIFF chunk: %v", ErrMalformedAudio, err)
		}
		if _, err := io.ReadFull(src, chunkHeader); err != nil {
			return 0, fmt.Errorf("%w: read RIFF chunk header: %v", ErrMalformedAudio, err)
		}
		chunkSize := binary.LittleEndian.Uint32(chunkHeader[4:8])
		payloadEnd := offset + 8 + int64(chunkSize)
		if payloadEnd > riffEnd {
			return 0, fmt.Errorf("%w: RIFF chunk exceeds container size", ErrMalformedAudio)
		}
		if string(chunkHeader[:4]) == "data" && !foundData {
			dataSize = chunkSize
			foundData = true
		}
		offset = payloadEnd + int64(chunkSize&1)
		if offset > riffEnd {
			return 0, fmt.Errorf("%w: missing RIFF chunk padding", ErrMalformedAudio)
		}
	}
	if !foundData {
		return 0, fmt.Errorf("%w: WAV data chunk is missing", ErrMalformedAudio)
	}
	return dataSize, nil
}

func ConvertToWAV(ctx context.Context, src io.Reader, dst io.WriteSeeker) (resultErr error) {
	decoder, err := OpenDecoder(ctx, src)
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, decoder.Close())
	}()

	info := decoder.Info()
	blockFrames := pcmBlockFrames(info.Channels)
	if blockFrames == 0 {
		return fmt.Errorf("%w: invalid decoded channel count", ErrMalformedAudio)
	}
	writer, err := newPCM16WAVWriter(dst, info)
	if err != nil {
		return err
	}
	samples := make([]int16, blockFrames*info.Channels)
	for {
		n, readErr := decoder.ReadFrames(samples)
		if n < 0 || n > blockFrames {
			return fmt.Errorf("%w: decoder returned invalid frame count", ErrMalformedAudio)
		}
		if n > 0 {
			if err := writer.WriteFrames(samples[:n*info.Channels]); err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
		if n == 0 {
			return fmt.Errorf("%w: decoder returned no frames", ErrMalformedAudio)
		}
	}
	return writer.Finalize()
}

type pcmWAVWriter struct {
	dst          io.WriteSeeker
	info         AudioInfo
	headerOffset int64
	dataBytes    uint64
	buffer       []byte
	finalized    bool
}

func newPCM16WAVWriter(dst io.WriteSeeker, info AudioInfo) (*pcmWAVWriter, error) {
	if dst == nil {
		return nil, errors.New("audio: nil WAV output")
	}
	header, err := pcm16WAVHeader(info, 0)
	if err != nil {
		return nil, err
	}
	headerOffset, err := dst.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, fmt.Errorf("seek WAV output: %w", err)
	}
	if err := writeFull(dst, header[:]); err != nil {
		return nil, fmt.Errorf("write WAV header: %w", err)
	}
	return &pcmWAVWriter{dst: dst, info: info, headerOffset: headerOffset}, nil
}

func (w *pcmWAVWriter) WriteFrames(samples []int16) error {
	if w.finalized {
		return errors.New("audio: WAV writer is finalized")
	}
	if err := validatePCMBuffer(samples, w.info.Channels); err != nil {
		return err
	}
	blockBytes := len(samples) * 2
	if w.dataBytes+uint64(blockBytes) > uint64(^uint32(0))-36 {
		return errors.New("audio: PCM WAV output exceeds RIFF size limit")
	}
	if cap(w.buffer) < blockBytes {
		w.buffer = make([]byte, blockBytes)
	} else {
		w.buffer = w.buffer[:blockBytes]
	}
	for i, sample := range samples {
		binary.LittleEndian.PutUint16(w.buffer[i*2:i*2+2], uint16(sample))
	}
	if err := writeFull(w.dst, w.buffer); err != nil {
		return fmt.Errorf("write WAV samples: %w", err)
	}
	w.dataBytes += uint64(blockBytes)
	return nil
}

func (w *pcmWAVWriter) Finalize() error {
	if w.finalized {
		return nil
	}
	end, err := w.dst.Seek(0, io.SeekCurrent)
	if err != nil {
		return fmt.Errorf("seek WAV output end: %w", err)
	}
	header, err := pcm16WAVHeader(w.info, uint32(w.dataBytes))
	if err != nil {
		return err
	}
	if _, err := w.dst.Seek(w.headerOffset, io.SeekStart); err != nil {
		return fmt.Errorf("seek WAV output header: %w", err)
	}
	writeErr := writeFull(w.dst, header[:])
	_, restoreErr := w.dst.Seek(end, io.SeekStart)
	if writeErr != nil || restoreErr != nil {
		return errors.Join(writeErr, restoreErr)
	}
	w.finalized = true
	return nil
}

func pcm16WAVHeader(info AudioInfo, dataBytes uint32) ([44]byte, error) {
	var header [44]byte
	maxUint32 := uint64(^uint32(0))
	maxUint16 := int(^uint16(0))
	if info.Channels <= 0 || info.Channels > maxUint16/2 || info.SampleRate <= 0 || uint64(info.SampleRate) > maxUint32 {
		return header, errors.New("audio: decoded format cannot be represented as PCM WAV")
	}
	blockAlign := info.Channels * 2
	byteRate := uint64(info.SampleRate) * uint64(blockAlign)
	if byteRate > maxUint32 || uint64(dataBytes)+36 > maxUint32 {
		return header, errors.New("audio: decoded format exceeds PCM WAV limits")
	}
	copy(header[0:4], "RIFF")
	binary.LittleEndian.PutUint32(header[4:8], uint32(36+dataBytes))
	copy(header[8:12], "WAVE")
	copy(header[12:16], "fmt ")
	binary.LittleEndian.PutUint32(header[16:20], 16)
	binary.LittleEndian.PutUint16(header[20:22], 1)
	binary.LittleEndian.PutUint16(header[22:24], uint16(info.Channels))
	binary.LittleEndian.PutUint32(header[24:28], uint32(info.SampleRate))
	binary.LittleEndian.PutUint32(header[28:32], uint32(byteRate))
	binary.LittleEndian.PutUint16(header[32:34], uint16(blockAlign))
	binary.LittleEndian.PutUint16(header[34:36], 16)
	copy(header[36:40], "data")
	binary.LittleEndian.PutUint32(header[40:44], dataBytes)
	return header, nil
}

func writeFull(dst io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := dst.Write(data)
		if n < 0 || n > len(data) {
			return errors.New("audio: invalid write count")
		}
		data = data[n:]
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}
