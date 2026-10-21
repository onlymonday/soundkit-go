package audio

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"

	mp3 "github.com/hajimehoshi/go-mp3"
)

type mp3PCMReader struct {
	decoder *mp3.Decoder
	info    AudioInfo
	ctx     context.Context
	buffer  []byte
	failure error
}

type mp3FrameReader struct {
	ctx   context.Context
	src   *bufio.Reader
	frame []byte
	off   int
	done  bool
}

func (r *mp3FrameReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.off == len(r.frame) {
		if err := r.loadFrame(); err != nil {
			return 0, err
		}
	}
	n := copy(p, r.frame[r.off:])
	r.off += n
	return n, nil
}

func (r *mp3FrameReader) loadFrame() error {
	if r.done {
		return io.EOF
	}
	if err := r.ctx.Err(); err != nil {
		return err
	}
	header := make([]byte, 4)
	n, err := io.ReadFull(contextReader{ctx: r.ctx, r: r.src}, header)
	if err == io.EOF && n == 0 {
		r.done = true
		return io.EOF
	}
	if err != nil {
		return fmt.Errorf("%w: truncated MP3 frame header: %v", ErrMalformedAudio, err)
	}
	if string(header[:3]) == "TAG" {
		if _, err := io.CopyN(io.Discard, contextReader{ctx: r.ctx, r: r.src}, 124); err != nil {
			if ctxErr := r.ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return fmt.Errorf("%w: truncated ID3v1 tag: %v", ErrMalformedAudio, err)
		}
		if err := r.ctx.Err(); err != nil {
			return err
		}
		next, err := r.src.Peek(1)
		if len(next) == 0 && errors.Is(err, io.EOF) {
			r.done = true
			return io.EOF
		}
		if ctxErr := r.ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("%w: ID3v1 tag occurs before end of MP3 stream", ErrMalformedAudio)
	}
	frameLength, err := mp3FrameLength(header)
	if err != nil {
		return err
	}
	frame := make([]byte, frameLength)
	copy(frame, header)
	if _, err := io.ReadFull(contextReader{ctx: r.ctx, r: r.src}, frame[4:]); err != nil {
		if ctxErr := r.ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("%w: truncated MP3 frame: %v", ErrMalformedAudio, err)
	}
	r.frame = frame
	r.off = 0
	return nil
}

func mp3FrameLength(header []byte) (int, error) {
	h := binary.BigEndian.Uint32(header)
	version := (h >> 19) & 3
	layer := (h >> 17) & 3
	bitrateIndex := (h >> 12) & 15
	sampleRateIndex := (h >> 10) & 3
	padding := int((h >> 9) & 1)
	if h>>21 != 0x7ff || version == 1 || bitrateIndex == 15 || sampleRateIndex == 3 {
		return 0, fmt.Errorf("%w: invalid MP3 frame header", ErrMalformedAudio)
	}
	if version == 0 {
		return 0, fmt.Errorf("%w: MPEG 2.5 Layer III is unsupported", ErrUnsupportedFormat)
	}
	if layer != 1 {
		return 0, fmt.Errorf("%w: only MP3 Layer III is supported", ErrUnsupportedFormat)
	}
	if bitrateIndex == 0 {
		return 0, fmt.Errorf("%w: free-bitrate MP3 is unsupported", ErrUnsupportedFormat)
	}
	mpeg1Bitrates := [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	mpeg2Bitrates := [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
	sampleRates := [3]int{44100, 48000, 32000}
	sampleRate := sampleRates[sampleRateIndex]
	coefficient := 72
	bitrate := mpeg2Bitrates[bitrateIndex]
	if version == 3 {
		coefficient = 144
		bitrate = mpeg1Bitrates[bitrateIndex]
	} else {
		sampleRate /= 2
	}
	return coefficient*bitrate*1000/sampleRate + padding, nil
}

func newMP3Decoder(src io.Reader) (decoder *mp3.Decoder, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			decoder = nil
			err = fmt.Errorf("%w: MP3 decoder panic: %v", ErrMalformedAudio, recovered)
		}
	}()
	return mp3.NewDecoder(src)
}

func newMP3PCMReader(ctx context.Context, src *bufio.Reader) (PCMReader, error) {
	if err := skipID3v2Tags(ctx, src); err != nil {
		return nil, err
	}
	decoder, err := newMP3Decoder(&mp3FrameReader{ctx: ctx, src: src})
	if err != nil {
		if errors.Is(err, ErrUnsupportedFormat) || errors.Is(err, ErrMalformedAudio) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: open MP3 decoder: %v", ErrMalformedAudio, err)
	}
	sampleRate := decoder.SampleRate()
	if sampleRate <= 0 {
		return nil, fmt.Errorf("%w: invalid MP3 sample rate", ErrMalformedAudio)
	}
	return &mp3PCMReader{
		decoder: decoder,
		ctx:     ctx,
		info: AudioInfo{
			Format:     FormatMP3,
			SampleRate: sampleRate,
			Channels:   2,
		},
	}, nil
}

func skipID3v2Tags(ctx context.Context, src *bufio.Reader) error {
	for {
		prefix, _ := src.Peek(3)
		if len(prefix) < 3 || string(prefix) != "ID3" {
			return nil
		}
		header, _ := src.Peek(10)
		if len(header) < 10 {
			return fmt.Errorf("%w: truncated ID3v2 header", ErrMalformedAudio)
		}
		for _, b := range header[6:10] {
			if b&0x80 != 0 {
				return fmt.Errorf("%w: invalid ID3v2 tag size", ErrMalformedAudio)
			}
		}
		size := int64(header[6])<<21 | int64(header[7])<<14 | int64(header[8])<<7 | int64(header[9])
		if header[5]&0x10 != 0 {
			size += 10
		}
		if _, err := io.CopyN(io.Discard, contextReader{ctx: ctx, r: src}, size+10); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return fmt.Errorf("%w: truncated ID3v2 tag: %v", ErrMalformedAudio, err)
		}
	}
}

func (r *mp3PCMReader) Info() AudioInfo {
	return r.info
}

func (r *mp3PCMReader) ReadFrames(dst []int16) (int, error) {
	if r.failure != nil {
		return 0, r.failure
	}
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if err := validatePCMBuffer(dst, r.info.Channels); err != nil {
		return 0, err
	}
	if len(dst) == 0 {
		return 0, nil
	}
	byteCount := len(dst) * 2
	if cap(r.buffer) < byteCount {
		r.buffer = make([]byte, byteCount)
	} else {
		r.buffer = r.buffer[:byteCount]
	}
	n, err := readMP3Decoder(r.decoder, r.buffer)
	if n == 0 {
		if err == io.EOF {
			return 0, io.EOF
		}
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return 0, err
			}
			r.failure = malformedMP3Error(err)
			return 0, r.failure
		}
		r.failure = fmt.Errorf("%w: MP3 decoder returned no samples", ErrMalformedAudio)
		return 0, r.failure
	}
	if n%4 != 0 {
		return 0, fmt.Errorf("%w: MP3 decoder returned a partial stereo frame", ErrMalformedAudio)
	}
	sampleCount := n / 2
	for i := 0; i < sampleCount; i++ {
		dst[i] = int16(binary.LittleEndian.Uint16(r.buffer[i*2 : i*2+2]))
	}
	frames := sampleCount / r.info.Channels
	r.info.Frames += int64(frames)
	r.info.Duration = time.Duration(r.info.Frames) * time.Second / time.Duration(r.info.SampleRate)
	if err != nil && !errors.Is(err, io.EOF) {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return frames, err
		}
		r.failure = malformedMP3Error(err)
		return frames, r.failure
	}
	return frames, err
}

func readMP3Decoder(decoder *mp3.Decoder, dst []byte) (n int, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			n = 0
			err = fmt.Errorf("%w: MP3 decoder panic: %v", ErrMalformedAudio, recovered)
		}
	}()
	return decoder.Read(dst)
}

func malformedMP3Error(err error) error {
	if errors.Is(err, ErrMalformedAudio) {
		return err
	}
	return fmt.Errorf("%w: decode MP3 samples: %v", ErrMalformedAudio, err)
}

func (r *mp3PCMReader) Close() error {
	return nil
}
