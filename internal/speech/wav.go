package speech

import (
	"encoding/binary"
	"fmt"
	"math"
	"time"
)

// Audio is decoded mono PCM in the range [-1, 1].
type Audio struct {
	SampleRate int
	Channels   int
	Samples    []float32
}

// Duration is the audio length.
func (a Audio) Duration() time.Duration {
	if a.SampleRate <= 0 {
		return 0
	}
	return time.Duration(float64(len(a.Samples)) / float64(a.SampleRate) * float64(time.Second))
}

// ParseWAV decodes a PCM WAV file (8, 16, 24 or 32 bit) and mixes it to mono.
func ParseWAV(data []byte) (Audio, error) {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return Audio{}, fmt.Errorf("not a RIFF/WAVE file")
	}
	var (
		audio      Audio
		bits       int
		format     uint16
		dataChunk  []byte
		sawFmt     bool
		offset     = 12
	)
	for offset+8 <= len(data) {
		id := string(data[offset : offset+4])
		size := int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		offset += 8
		if size < 0 || offset+size > len(data) {
			break
		}
		chunk := data[offset : offset+size]
		switch id {
		case "fmt ":
			if len(chunk) < 16 {
				return Audio{}, fmt.Errorf("truncated fmt chunk")
			}
			format = binary.LittleEndian.Uint16(chunk[0:2])
			audio.Channels = int(binary.LittleEndian.Uint16(chunk[2:4]))
			audio.SampleRate = int(binary.LittleEndian.Uint32(chunk[4:8]))
			bits = int(binary.LittleEndian.Uint16(chunk[14:16]))
			sawFmt = true
		case "data":
			dataChunk = chunk
		}
		offset += size
		if size%2 == 1 {
			offset++
		}
	}
	if !sawFmt || audio.SampleRate <= 0 || audio.Channels <= 0 {
		return Audio{}, fmt.Errorf("missing or invalid fmt chunk")
	}
	if len(dataChunk) == 0 {
		return Audio{}, fmt.Errorf("missing data chunk")
	}
	// 0xFFFE is WAVE_FORMAT_EXTENSIBLE; accept it when the bit depth is known.
	if format != 1 && format != 3 && format != 0xFFFE {
		return Audio{}, fmt.Errorf("unsupported WAV format %d", format)
	}

	mono := make([]float32, 0, len(dataChunk)/max(1, audio.Channels*(bits/8)))
	switch bits {
	case 8:
		for i := 0; i+audio.Channels <= len(dataChunk); i += audio.Channels {
			sum := 0.0
			for c := 0; c < audio.Channels; c++ {
				sum += (float64(dataChunk[i+c]) - 128) / 128
			}
			mono = append(mono, float32(sum/float64(audio.Channels)))
		}
	case 16:
		for i := 0; i+audio.Channels*2 <= len(dataChunk); i += audio.Channels * 2 {
			sum := 0.0
			for c := 0; c < audio.Channels; c++ {
				v := int16(binary.LittleEndian.Uint16(dataChunk[i+c*2 : i+c*2+2]))
				sum += float64(v) / 32768
			}
			mono = append(mono, float32(sum/float64(audio.Channels)))
		}
	case 24:
		for i := 0; i+audio.Channels*3 <= len(dataChunk); i += audio.Channels * 3 {
			sum := 0.0
			for c := 0; c < audio.Channels; c++ {
				b := dataChunk[i+c*3 : i+c*3+3]
				v := int32(b[0]) | int32(b[1])<<8 | int32(b[2])<<16
				if v&0x800000 != 0 {
					v |= ^0xFFFFFF
				}
				sum += float64(v) / 8388608
			}
			mono = append(mono, float32(sum/float64(audio.Channels)))
		}
	case 32:
		for i := 0; i+audio.Channels*4 <= len(dataChunk); i += audio.Channels * 4 {
			sum := 0.0
			for c := 0; c < audio.Channels; c++ {
				v := int32(binary.LittleEndian.Uint32(dataChunk[i+c*4 : i+c*4+4]))
				sum += float64(v) / 2147483648
			}
			mono = append(mono, float32(sum/float64(audio.Channels)))
		}
	default:
		return Audio{}, fmt.Errorf("unsupported bit depth %d", bits)
	}
	audio.Samples = mono
	if len(mono) == 0 {
		return Audio{}, fmt.Errorf("no audio samples decoded")
	}
	return audio, nil
}

// Resample linearly converts mono audio to the target sample rate.
func Resample(in Audio, targetRate int) Audio {
	if targetRate <= 0 || in.SampleRate <= 0 || in.SampleRate == targetRate {
		return in
	}
	ratio := float64(in.SampleRate) / float64(targetRate)
	outLen := int(math.Round(float64(len(in.Samples)) / ratio))
	if outLen <= 0 {
		return Audio{SampleRate: targetRate, Channels: 1}
	}
	out := make([]float32, outLen)
	for i := 0; i < outLen; i++ {
		pos := float64(i) * ratio
		idx := int(pos)
		frac := float32(pos - float64(idx))
		a := in.Samples[min(idx, len(in.Samples)-1)]
		b := in.Samples[min(idx+1, len(in.Samples)-1)]
		out[i] = a + (b-a)*frac
	}
	return Audio{SampleRate: targetRate, Channels: 1, Samples: out}
}
