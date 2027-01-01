// Package wav reads durations from WAV files and writes simple PCM tones.
package wav

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
)

// ErrNotWAV is returned when the bytes are not a PCM RIFF/WAVE file.
var ErrNotWAV = errors.New("wav: not a RIFF/WAVE file")

// DurationMs returns the playing time of a WAV file in milliseconds.
func DurationMs(b []byte) (int, error) {
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return 0, ErrNotWAV
	}
	var byteRate uint32
	pos := 12
	for pos+8 <= len(b) {
		id := string(b[pos : pos+4])
		size := binary.LittleEndian.Uint32(b[pos+4 : pos+8])
		body := pos + 8
		switch id {
		case "fmt ":
			if body+12 > len(b) {
				return 0, ErrNotWAV
			}
			byteRate = binary.LittleEndian.Uint32(b[body+8 : body+12])
		case "data":
			if byteRate == 0 {
				return 0, ErrNotWAV
			}
			dataLen := int64(size)
			if rest := int64(len(b) - body); dataLen > rest || size == 0xFFFFFFFF {
				dataLen = rest // streamed WAVs may carry a placeholder size
			}
			return int(dataLen * 1000 / int64(byteRate)), nil
		}
		pos = body + int(size) + int(size%2)
	}
	return 0, ErrNotWAV
}

// Tone writes a mono 16-bit PCM WAV with a sequence of short beeps lasting about durationMs.
func Tone(durationMs int, sampleRate int) []byte {
	n := sampleRate * durationMs / 1000
	pcm := make([]int16, n)
	beep := sampleRate / 5 // 200 ms beep, 200 ms silence
	for i := 0; i < n; i++ {
		if (i/beep)%2 == 0 {
			freq := 660.0
			if (i/(beep*2))%2 == 1 {
				freq = 880.0
			}
			pcm[i] = int16(8000 * math.Sin(2*math.Pi*freq*float64(i)/float64(sampleRate)))
		}
	}
	var buf bytes.Buffer
	dataLen := uint32(n * 2)
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, 36+dataLen)
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // mono
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, dataLen)
	_ = binary.Write(&buf, binary.LittleEndian, pcm)
	return buf.Bytes()
}
