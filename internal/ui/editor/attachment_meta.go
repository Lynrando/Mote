package editor

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

// AttachmentKind classifies an attachment block for rich inline preview cards.
type AttachmentKind uint8

const (
	AttachmentKindGeneric AttachmentKind = iota
	AttachmentKindPDF
	AttachmentKindAudio

	// AttachmentWaveformBars is the number of normalized vertical waveform bars rendered on audio cards.
	AttachmentWaveformBars = 28

	minWaveformBarHeight              = 0.18
	maxWaveformBarHeight              = 1.0
	maxInspectBlobBytes               = 256 * 1024
	minCompressedWaveformPayloadBytes = 256
)

// AttachmentMeta holds pure-Go metadata extracted from the leading bytes of a PDF or audio attachment.
type AttachmentMeta struct {
	Kind          AttachmentKind
	PageCount     int
	PDFTitle      string
	DurationSec   float64
	DurationLabel string
	Waveform      [AttachmentWaveformBars]float32
	HasWaveform   bool
	cbrBitrateBps int
	audioDataOff  int
}

type attachmentMetaCacheKey struct {
	sha256    string
	mimeType  string
	filename  string
	sizeBytes int64
}

func hasNonZeroAudioPayload(payload []byte, minBytes int) bool {
	if len(payload) < minBytes {
		return false
	}
	for _, b := range payload {
		if b != 0 {
			return true
		}
	}
	return false
}

// InspectAttachmentBytes inspects leading file bytes in pure Go (`CGO_ENABLED=0`) to extract
// PDF page counts / titles and audio duration (`MM:SS`) + 28 normalized waveform bars in `[0.18, 1.0]`.
func InspectAttachmentBytes(mimeType, filename string, head []byte) AttachmentMeta {
	kind := classifyAttachmentKind(mimeType, filename, head)
	switch kind {
	case AttachmentKindPDF:
		meta := AttachmentMeta{Kind: AttachmentKindPDF}
		if len(head) > 0 {
			meta.PageCount = extractPDFPageCount(head)
			meta.PDFTitle = extractPDFTitle(head)
		}
		return meta
	case AttachmentKindAudio:
		return inspectAudioBytes(filename, head)
	default:
		return AttachmentMeta{Kind: AttachmentKindGeneric}
	}
}

func classifyAttachmentKind(mimeType, filename string, head []byte) AttachmentKind {
	m := strings.ToLower(strings.TrimSpace(mimeType))
	if semi := strings.IndexByte(m, ';'); semi >= 0 {
		m = strings.TrimSpace(m[:semi])
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))

	if m == "application/pdf" || ext == ".pdf" {
		return AttachmentKindPDF
	}
	if len(head) >= 5 {
		trimmed := bytes.TrimLeft(head[:min(len(head), 64)], " \t\r\n\x00")
		if bytes.HasPrefix(trimmed, []byte("%PDF-")) {
			return AttachmentKindPDF
		}
	}

	if strings.HasPrefix(m, "audio/") {
		return AttachmentKindAudio
	}
	switch ext {
	case ".wav", ".mp3", ".flac", ".m4a", ".ogg", ".aac", ".opus":
		return AttachmentKindAudio
	}
	if len(head) >= 12 && string(head[0:4]) == "RIFF" && string(head[8:12]) == "WAVE" {
		return AttachmentKindAudio
	}
	if len(head) >= 4 && (string(head[0:4]) == "fLaC" || string(head[0:4]) == "OggS") {
		return AttachmentKindAudio
	}
	return AttachmentKindGeneric
}

// FormatAudioDuration formats a positive duration in seconds as `MM:SS` (or `H:MM:SS` for >= 1 hour).
func FormatAudioDuration(sec float64) string {
	if math.IsNaN(sec) || math.IsInf(sec, 0) || sec <= 0 {
		return ""
	}
	return FormatAudioClock(sec)
}

// FormatAudioClock formats a non-negative playback timestamp in seconds as `MM:SS` (or `H:MM:SS` for >= 1 hour).
func FormatAudioClock(sec float64) string {
	if math.IsNaN(sec) || math.IsInf(sec, 0) || sec <= 0 {
		return "00:00"
	}
	total := int(math.Round(sec))
	if total <= 0 {
		return "00:00"
	}
	hrs := total / 3600
	mins := (total % 3600) / 60
	secs := total % 60
	if hrs > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hrs, mins, secs)
	}
	return fmt.Sprintf("%02d:%02d", mins, secs)
}

// --- Pure-Go PDF Page Count & Title Extraction ---

func isPDFDelimiter(b byte) bool {
	switch b {
	case ' ', '\t', '\r', '\n', '\f', 0, '/', '<', '>', '(', ')', '[', ']', '{', '}', '%':
		return true
	default:
		return false
	}
}

func extractPDFPageCount(data []byte) int {
	maxPagesCount := 0
	individualPages := 0

	// Walk every `/Type` token in data and inspect its dictionary context.
	idx := 0
	for idx < len(data) {
		rel := bytes.Index(data[idx:], []byte("/Type"))
		if rel < 0 {
			break
		}
		pos := idx + rel
		afterType := pos + len("/Type")
		if afterType >= len(data) || !isPDFDelimiter(data[afterType]) {
			idx = afterType
			continue
		}
		// Skip whitespace to read the type name `/Pages` or `/Page`.
		k := afterType
		for k < len(data) && (data[k] == ' ' || data[k] == '\t' || data[k] == '\r' || data[k] == '\n' || data[k] == 0) {
			k++
		}
		if bytes.HasPrefix(data[k:], []byte("/Pages")) && (k+6 == len(data) || isPDFDelimiter(data[k+6])) {
			dictSlice := enclosingPDFDictSlice(data, pos)
			if cnt := findPDFDictCount(dictSlice); cnt > maxPagesCount {
				maxPagesCount = cnt
			}
			idx = k + 6
			continue
		}
		if bytes.HasPrefix(data[k:], []byte("/Page")) && (k+5 == len(data) || isPDFDelimiter(data[k+5])) {
			individualPages++
			idx = k + 5
			continue
		}
		idx = afterType
	}
	if maxPagesCount > 0 {
		return maxPagesCount
	}
	return individualPages
}

func enclosingPDFDictSlice(data []byte, pos int) []byte {
	// Search backwards up to 1024 bytes for the enclosing `<<`
	startLimit := max(0, pos-1024)
	start := startLimit
	depth := 0
	for i := pos - 1; i >= startLimit+1; i-- {
		if data[i] == '>' && data[i-1] == '>' {
			depth++
			i--
			continue
		}
		if data[i] == '<' && data[i-1] == '<' {
			if depth == 0 {
				start = i - 1
				break
			}
			depth--
			i--
		}
	}
	// Search forward up to 2048 bytes for the matching `>>`
	endLimit := min(len(data), pos+2048)
	end := endLimit
	depth = 0
	for i := start; i+1 < endLimit; i++ {
		if data[i] == '<' && data[i+1] == '<' {
			depth++
			i++
			continue
		}
		if data[i] == '>' && data[i+1] == '>' {
			depth--
			i++
			if depth <= 0 {
				end = i + 1
				break
			}
		}
	}
	return data[start:end]
}

func findPDFDictCount(dict []byte) int {
	idx := 0
	best := 0
	for idx < len(dict) {
		rel := bytes.Index(dict[idx:], []byte("/Count"))
		if rel < 0 {
			break
		}
		after := idx + rel + len("/Count")
		if after >= len(dict) || !isPDFDelimiter(dict[after]) {
			idx = after
			continue
		}
		k := after
		for k < len(dict) && (dict[k] == ' ' || dict[k] == '\t' || dict[k] == '\r' || dict[k] == '\n') {
			k++
		}
		// Ensure it's a direct integer `/Count 12` (not an indirect reference `/Count 12 0 R`).
		numStart := k
		for k < len(dict) && dict[k] >= '0' && dict[k] <= '9' {
			k++
		}
		if k > numStart {
			if n, err := strconv.Atoi(string(dict[numStart:k])); err == nil && n > 0 {
				// Peek ahead to reject indirect object reference `N 0 R`.
				m := k
				for m < len(dict) && (dict[m] == ' ' || dict[m] == '\t') {
					m++
				}
				mNum := m
				for m < len(dict) && dict[m] >= '0' && dict[m] <= '9' {
					m++
				}
				isIndirectRef := false
				if m > mNum {
					for m < len(dict) && (dict[m] == ' ' || dict[m] == '\t') {
						m++
					}
					if m < len(dict) && dict[m] == 'R' && (m+1 == len(dict) || isPDFDelimiter(dict[m+1])) {
						isIndirectRef = true
					}
				}
				if !isIndirectRef && n > best {
					best = n
				}
			}
		}
		idx = k
	}
	return best
}

func extractPDFTitle(data []byte) string {
	idx := 0
	for idx < len(data) {
		rel := bytes.Index(data[idx:], []byte("/Title"))
		if rel < 0 {
			break
		}
		after := idx + rel + len("/Title")
		if after >= len(data) || !isPDFDelimiter(data[after]) {
			idx = after
			continue
		}
		k := after
		for k < len(data) && (data[k] == ' ' || data[k] == '\t' || data[k] == '\r' || data[k] == '\n') {
			k++
		}
		if k >= len(data) {
			break
		}
		if data[k] == '(' {
			raw, nextPos := parsePDFLiteralString(data, k+1)
			if title := cleanPDFString(raw); title != "" {
				return title
			}
			idx = nextPos
			continue
		}
		if data[k] == '<' && (k+1 >= len(data) || data[k+1] != '<') {
			end := bytes.IndexByte(data[k+1:], '>')
			if end > 0 {
				hexStr := filterHexBytes(data[k+1 : k+1+end])
				if decoded, err := hex.DecodeString(hexStr); err == nil {
					if title := cleanPDFString(decoded); title != "" {
						return title
					}
				}
				idx = k + 1 + end + 1
				continue
			}
		}
		idx = after
	}
	return ""
}

func parsePDFLiteralString(data []byte, start int) ([]byte, int) {
	var out []byte
	depth := 1
	i := start
	limit := min(len(data), start+512)
	for i < limit {
		b := data[i]
		if b == '\\' && i+1 < limit {
			i++
			esc := data[i]
			switch esc {
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case 'b':
				out = append(out, '\b')
			case 'f':
				out = append(out, '\f')
			case '(', ')', '\\':
				out = append(out, esc)
			case '\r':
				if i+1 < limit && data[i+1] == '\n' {
					i++
				}
			case '\n':
			default:
				if esc >= '0' && esc <= '7' {
					val := int(esc - '0')
					for oct := 0; oct < 2 && i+1 < limit && data[i+1] >= '0' && data[i+1] <= '7'; oct++ {
						i++
						val = val*8 + int(data[i]-'0')
					}
					out = append(out, byte(val))
				} else {
					out = append(out, esc)
				}
			}
			i++
			continue
		}
		if b == '(' {
			depth++
			out = append(out, b)
		} else if b == ')' {
			depth--
			if depth == 0 {
				return out, i + 1
			}
			out = append(out, b)
		} else {
			out = append(out, b)
		}
		i++
	}
	return out, i
}

func filterHexBytes(b []byte) string {
	var sb strings.Builder
	sb.Grow(len(b))
	for _, ch := range b {
		if (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F') {
			sb.WriteByte(ch)
		}
	}
	if sb.Len()%2 == 1 {
		sb.WriteByte('0')
	}
	return sb.String()
}

func cleanPDFString(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		u16 := make([]uint16, 0, (len(raw)-2)/2)
		for i := 2; i+1 < len(raw); i += 2 {
			u16 = append(u16, binary.BigEndian.Uint16(raw[i:i+2]))
		}
		s = string(utf16.Decode(u16))
	} else if len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE {
		u16 := make([]uint16, 0, (len(raw)-2)/2)
		for i := 2; i+1 < len(raw); i += 2 {
			u16 = append(u16, binary.LittleEndian.Uint16(raw[i:i+2]))
		}
		s = string(utf16.Decode(u16))
	} else {
		s = string(raw)
	}
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(strings.Join(strings.Fields(s), " "))
	if len([]rune(s)) > 120 {
		rs := []rune(s)
		s = string(rs[:120]) + "…"
	}
	return s
}

// --- Pure-Go Audio Header Duration & 28-Bar Waveform Extraction ---

func inspectAudioBytes(filename string, head []byte) AttachmentMeta {
	meta := AttachmentMeta{Kind: AttachmentKindAudio}
	if len(head) == 0 {
		return meta
	}

	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	switch {
	case len(head) >= 12 && string(head[0:4]) == "RIFF" && string(head[8:12]) == "WAVE":
		return inspectWAVBytes(head)
	case len(head) >= 4 && string(head[0:4]) == "fLaC":
		return inspectFLACBytes(head)
	case len(head) >= 4 && string(head[0:4]) == "OggS":
		return inspectOGGBytes(head)
	case ext == ".m4a" || (len(head) >= 12 && string(head[4:8]) == "ftyp"):
		return inspectMP4AudioBytes(head)
	default:
		return inspectMP3OrGenericAudioBytes(head)
	}
}

func inspectWAVBytes(head []byte) AttachmentMeta {
	meta := AttachmentMeta{Kind: AttachmentKindAudio}
	var (
		audioFormat   uint16
		numChannels   uint16
		sampleRate    uint32
		byteRate      uint32
		bitsPerSample uint16
		pcmSampleData []byte
	)

	pos := 12
	for pos+8 <= len(head) {
		chunkID := string(head[pos : pos+4])
		chunkSize := binary.LittleEndian.Uint32(head[pos+4 : pos+8])
		dataStart := pos + 8
		switch chunkID {
		case "fmt ":
			if dataStart+16 <= len(head) && chunkSize >= 16 {
				audioFormat = binary.LittleEndian.Uint16(head[dataStart : dataStart+2])
				numChannels = binary.LittleEndian.Uint16(head[dataStart+2 : dataStart+4])
				sampleRate = binary.LittleEndian.Uint32(head[dataStart+4 : dataStart+8])
				byteRate = binary.LittleEndian.Uint32(head[dataStart+8 : dataStart+12])
				bitsPerSample = binary.LittleEndian.Uint16(head[dataStart+14 : dataStart+16])
			}
		case "data":
			if byteRate == 0 && sampleRate > 0 && numChannels > 0 && bitsPerSample > 0 {
				byteRate = sampleRate * uint32(numChannels) * uint32(bitsPerSample) / 8
			}
			if byteRate > 0 && chunkSize > 0 {
				meta.DurationSec = float64(chunkSize) / float64(byteRate)
				meta.DurationLabel = FormatAudioDuration(meta.DurationSec)
			}
			availEnd := len(head)
			if uint64(dataStart)+uint64(chunkSize) < uint64(availEnd) {
				availEnd = dataStart + int(chunkSize)
			}
			if dataStart < availEnd {
				pcmSampleData = head[dataStart:availEnd]
			}
		}
		if pcmSampleData != nil {
			break
		}
		step := int(chunkSize)
		if step < 0 {
			break
		}
		if step%2 == 1 {
			step++
		}
		if dataStart+step <= pos {
			break
		}
		pos = dataStart + step
	}

	validPCMDepth := bitsPerSample == 8 || bitsPerSample == 16 || bitsPerSample == 24 || bitsPerSample == 32 || bitsPerSample == 64
	frameStride := max(1, (int(bitsPerSample)/8)*max(1, int(numChannels)))
	if (audioFormat == 1 || audioFormat == 3) && validPCMDepth && len(pcmSampleData) >= frameStride {
		meta.Waveform = computePCMWaveformBars(pcmSampleData, audioFormat, int(bitsPerSample), max(1, int(numChannels)))
		meta.HasWaveform = true
	}
	return meta
}

func computePCMWaveformBars(pcm []byte, audioFormat uint16, bitsPerSample, channels int) [AttachmentWaveformBars]float32 {
	bytesPerSample := max(1, bitsPerSample/8)
	frameStride := max(1, bytesPerSample*channels)
	totalFrames := len(pcm) / frameStride
	if totalFrames <= 0 {
		return computeByteEnergyWaveformBars(pcm)
	}

	var raw [AttachmentWaveformBars]float64
	for bar := 0; bar < AttachmentWaveformBars; bar++ {
		fStart := bar * totalFrames / AttachmentWaveformBars
		fEnd := (bar + 1) * totalFrames / AttachmentWaveformBars
		if fEnd <= fStart {
			fEnd = min(totalFrames, fStart+1)
		}
		if fStart >= totalFrames {
			fStart = totalFrames - 1
			fEnd = totalFrames
		}
		count := fEnd - fStart
		// Subsample large buckets cleanly so cost stays O(1) even on 256 KiB slices.
		step := max(1, count/128)
		var sumSq float64
		var peak float64
		var n int
		for f := fStart; f < fEnd; f += step {
			off := f * frameStride
			amp := readNormalizedPCMAmplitude(pcm[off:], audioFormat, bytesPerSample, channels)
			sumSq += amp * amp
			if amp > peak {
				peak = amp
			}
			n++
		}
		if n > 0 {
			rms := math.Sqrt(sumSq / float64(n))
			raw[bar] = 0.65*rms + 0.35*peak
		}
	}
	return normalizeWaveformAmplitudes(raw)
}

func readNormalizedPCMAmplitude(frame []byte, audioFormat uint16, bytesPerSample, channels int) float64 {
	var sum float64
	var chCount int
	for ch := 0; ch < channels; ch++ {
		off := ch * bytesPerSample
		if off+bytesPerSample > len(frame) {
			break
		}
		var v float64
		switch {
		case audioFormat == 3 && bytesPerSample == 4:
			bits := binary.LittleEndian.Uint32(frame[off : off+4])
			f := float64(math.Float32frombits(bits))
			if !math.IsNaN(f) && !math.IsInf(f, 0) {
				v = math.Abs(f)
			}
		case bytesPerSample == 1:
			v = math.Abs(float64(int(frame[off])-128)) / 128.0
		case bytesPerSample == 2:
			s := int16(binary.LittleEndian.Uint16(frame[off : off+2]))
			v = math.Abs(float64(s)) / 32768.0
		case bytesPerSample == 3:
			u := int32(frame[off]) | int32(frame[off+1])<<8 | int32(frame[off+2])<<16
			if u&0x800000 != 0 {
				u |= ^int32(0xFFFFFF)
			}
			v = math.Abs(float64(u)) / 8388608.0
		case bytesPerSample >= 4:
			s := int32(binary.LittleEndian.Uint32(frame[off : off+4]))
			v = math.Abs(float64(s)) / 2147483648.0
		}
		if v > 1.0 {
			v = 1.0
		}
		sum += v
		chCount++
	}
	if chCount == 0 {
		return 0
	}
	return sum / float64(chCount)
}

func inspectFLACBytes(head []byte) AttachmentMeta {
	meta := AttachmentMeta{Kind: AttachmentKindAudio}
	pos := 4
	reachedAudioFrames := false
	for pos+4 <= len(head) {
		hdr := head[pos]
		isLast := (hdr & 0x80) != 0
		blkType := hdr & 0x7F
		blkLen := int(head[pos+1])<<16 | int(head[pos+2])<<8 | int(head[pos+3])
		dataStart := pos + 4
		if blkType == 0 && blkLen >= 34 && dataStart+34 <= len(head) {
			sb := head[dataStart : dataStart+34]
			sampleRate := int(sb[10])<<12 | int(sb[11])<<4 | int(sb[12])>>4
			totalSamples := int64(sb[13]&0x0F)<<32 | int64(sb[14])<<24 | int64(sb[15])<<16 | int64(sb[16])<<8 | int64(sb[17])
			if sampleRate > 0 && totalSamples > 0 {
				meta.DurationSec = float64(totalSamples) / float64(sampleRate)
				meta.DurationLabel = FormatAudioDuration(meta.DurationSec)
			}
		}
		pos = dataStart + blkLen
		if isLast {
			reachedAudioFrames = true
			break
		}
	}
	if reachedAudioFrames && pos < len(head) {
		audioPayload := head[pos:]
		if hasNonZeroAudioPayload(audioPayload, minCompressedWaveformPayloadBytes) {
			meta.Waveform = computeByteEnergyWaveformBars(audioPayload)
			meta.HasWaveform = true
		}
	}
	return meta
}

func isOggMetadataPacket(pkt []byte) bool {
	if len(pkt) >= 7 && (pkt[0] == 0x01 || pkt[0] == 0x03 || pkt[0] == 0x05) && string(pkt[1:7]) == "vorbis" {
		return true
	}
	if len(pkt) >= 8 && (string(pkt[:8]) == "OpusHead" || string(pkt[:8]) == "OpusTags") {
		return true
	}
	return false
}

func inspectOGGBytes(head []byte) AttachmentMeta {
	meta := AttachmentMeta{Kind: AttachmentKindAudio}
	var sampleRate int
	if idx := bytes.Index(head, []byte("\x01vorbis")); idx >= 0 && idx+16 <= len(head) {
		sampleRate = int(binary.LittleEndian.Uint32(head[idx+12 : idx+16]))
	} else if bytes.Contains(head, []byte("OpusHead")) {
		sampleRate = 48000
	}

	var (
		maxGranule   int64
		audioPayload []byte
	)
	pos := 0
	for pos+27 <= len(head) {
		if string(head[pos:pos+4]) != "OggS" {
			rel := bytes.Index(head[pos+1:], []byte("OggS"))
			if rel < 0 {
				break
			}
			pos += 1 + rel
			continue
		}
		granule := int64(binary.LittleEndian.Uint64(head[pos+6 : pos+14]))
		if granule > maxGranule {
			maxGranule = granule
		}
		segCount := int(head[pos+26])
		bodyStart := pos + 27 + segCount
		if bodyStart > len(head) {
			break
		}
		bodyLen := 0
		for _, seg := range head[pos+27 : bodyStart] {
			bodyLen += int(seg)
		}
		availEnd := min(len(head), bodyStart+bodyLen)
		pageBody := head[bodyStart:availEnd]
		if len(pageBody) > 0 && !isOggMetadataPacket(pageBody) {
			audioPayload = append(audioPayload, pageBody...)
		}
		if bodyStart+bodyLen > len(head) {
			break
		}
		pos = bodyStart + bodyLen
	}

	if sampleRate > 0 && maxGranule > 0 {
		meta.DurationSec = float64(maxGranule) / float64(sampleRate)
		meta.DurationLabel = FormatAudioDuration(meta.DurationSec)
	}
	if hasNonZeroAudioPayload(audioPayload, minCompressedWaveformPayloadBytes) {
		meta.Waveform = computeByteEnergyWaveformBars(audioPayload)
		meta.HasWaveform = true
	}
	return meta
}

func extractMP4MdatPayload(head []byte) []byte {
	// Walk top-level ISO BMFF atoms cleanly first; fall back to direct "mdat" box header check
	// if a preceding box was larger than the 256 KiB head slice.
	pos := 0
	for pos+8 <= len(head) {
		boxSize := uint64(binary.BigEndian.Uint32(head[pos : pos+4]))
		boxType := string(head[pos+4 : pos+8])
		hdrLen := 8
		if boxSize == 1 {
			if pos+16 > len(head) {
				break
			}
			boxSize = binary.BigEndian.Uint64(head[pos+8 : pos+16])
			hdrLen = 16
		} else if boxSize == 0 {
			boxSize = uint64(len(head) - pos)
		}
		if boxSize < uint64(hdrLen) {
			break
		}
		dataStart := pos + hdrLen
		if boxType == "mdat" && dataStart < len(head) {
			end := len(head)
			if uint64(pos)+boxSize < uint64(end) {
				end = pos + int(boxSize)
			}
			if dataStart < end {
				return head[dataStart:end]
			}
		}
		next := uint64(pos) + boxSize
		if next > uint64(len(head)) || next <= uint64(pos) {
			break
		}
		pos = int(next)
	}
	if mdat := bytes.Index(head, []byte("mdat")); mdat >= 4 && mdat+4 < len(head) {
		boxSize := binary.BigEndian.Uint32(head[mdat-4 : mdat])
		dataStart := mdat + 4
		if boxSize == 1 && mdat+12 <= len(head) {
			dataStart = mdat + 12
		}
		if dataStart < len(head) {
			return head[dataStart:]
		}
	}
	return nil
}

func inspectMP4AudioBytes(head []byte) AttachmentMeta {
	meta := AttachmentMeta{Kind: AttachmentKindAudio}
	if idx := bytes.Index(head, []byte("mvhd")); idx >= 4 {
		dataStart := idx + 4
		if dataStart+20 <= len(head) {
			version := head[dataStart]
			if version == 0 && dataStart+20 <= len(head) {
				timescale := binary.BigEndian.Uint32(head[dataStart+12 : dataStart+16])
				duration := binary.BigEndian.Uint32(head[dataStart+16 : dataStart+20])
				if timescale > 0 && duration > 0 {
					meta.DurationSec = float64(duration) / float64(timescale)
					meta.DurationLabel = FormatAudioDuration(meta.DurationSec)
				}
			} else if version == 1 && dataStart+32 <= len(head) {
				timescale := binary.BigEndian.Uint32(head[dataStart+20 : dataStart+24])
				duration := binary.BigEndian.Uint64(head[dataStart+24 : dataStart+32])
				if timescale > 0 && duration > 0 {
					meta.DurationSec = float64(duration) / float64(timescale)
					meta.DurationLabel = FormatAudioDuration(meta.DurationSec)
				}
			}
		}
	}
	audioPayload := extractMP4MdatPayload(head)
	if hasNonZeroAudioPayload(audioPayload, minCompressedWaveformPayloadBytes) {
		meta.Waveform = computeByteEnergyWaveformBars(audioPayload)
		meta.HasWaveform = true
	}
	return meta
}

var (
	mpeg1Layer3Bitrates  = [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	mpeg2Layer3Bitrates  = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
	mpeg1Layer2Bitrates  = [16]int{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 0}
	mpeg1Layer1Bitrates  = [16]int{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448, 0}
	mpeg1SampleRates     = [4]int{44100, 48000, 32000, 0}
	mpeg2SampleRates     = [4]int{22050, 24000, 16000, 0}
	mpeg25SampleRates    = [4]int{11025, 12000, 8000, 0}
)

func inspectMP3OrGenericAudioBytes(head []byte) AttachmentMeta {
	meta := AttachmentMeta{Kind: AttachmentKindAudio}
	pos := skipID3v2Tag(head)
	meta.audioDataOff = pos

	// Strip optional trailing 128-byte ID3v1 tag when full file is provided.
	audioEnd := len(head)
	if audioEnd-pos > 128 && string(head[audioEnd-128:audioEnd-125]) == "TAG" {
		audioEnd -= 128
	}

	foundFrame := false
	audioPayloadOff := -1
	// Scan for the first valid MPEG audio frame sync header.
	scanLimit := min(audioEnd-4, pos+16384)
	for i := pos; i <= scanLimit; i++ {
		if head[i] != 0xFF || (head[i+1]&0xE0) != 0xE0 {
			continue
		}
		verBits := (head[i+1] >> 3) & 0x03
		layerBits := (head[i+1] >> 1) & 0x03
		brIdx := (head[i+2] >> 4) & 0x0F
		srIdx := (head[i+2] >> 2) & 0x03
		padBit := int((head[i+2] >> 1) & 0x01)
		chanMode := (head[i+3] >> 6) & 0x03
		if verBits == 1 || layerBits == 0 || brIdx == 0 || brIdx == 15 || srIdx == 3 {
			continue
		}

		var sampleRate int
		switch verBits {
		case 3: // MPEG Version 1
			sampleRate = mpeg1SampleRates[srIdx]
		case 2: // MPEG Version 2
			sampleRate = mpeg2SampleRates[srIdx]
		case 0: // MPEG Version 2.5
			sampleRate = mpeg25SampleRates[srIdx]
		}
		if sampleRate <= 0 {
			continue
		}

		var bitrateKbps int
		samplesPerFrame := 1152
		switch layerBits {
		case 1: // Layer III
			if verBits == 3 {
				bitrateKbps = mpeg1Layer3Bitrates[brIdx]
			} else {
				bitrateKbps = mpeg2Layer3Bitrates[brIdx]
				samplesPerFrame = 576
			}
		case 2: // Layer II
			if verBits == 3 {
				bitrateKbps = mpeg1Layer2Bitrates[brIdx]
			} else {
				bitrateKbps = mpeg2Layer3Bitrates[brIdx]
			}
		case 3: // Layer I
			samplesPerFrame = 384
			if verBits == 3 {
				bitrateKbps = mpeg1Layer1Bitrates[brIdx]
			} else {
				bitrateKbps = mpeg1Layer2Bitrates[brIdx]
			}
		}
		if bitrateKbps <= 0 {
			continue
		}

		foundFrame = true
		meta.audioDataOff = i
		audioPayloadOff = i
		hasVBRHeaderFrame := false

		// Check Xing / Info VBR header inside this first frame.
		sideInfoLen := 32
		if verBits == 3 {
			if chanMode == 3 { // Mono
				sideInfoLen = 17
			}
		} else {
			if chanMode == 3 {
				sideInfoLen = 9
			} else {
				sideInfoLen = 17
			}
		}
		xingOff := i + 4 + sideInfoLen
		if xingOff+12 <= audioEnd {
			tag := string(head[xingOff : xingOff+4])
			if tag == "Xing" || tag == "Info" {
				hasVBRHeaderFrame = true
				flags := binary.BigEndian.Uint32(head[xingOff+4 : xingOff+8])
				if (flags&0x01) != 0 && xingOff+12 <= audioEnd {
					totalFrames := binary.BigEndian.Uint32(head[xingOff+8 : xingOff+12])
					if totalFrames > 0 {
						meta.DurationSec = float64(uint64(totalFrames)*uint64(samplesPerFrame)) / float64(sampleRate)
						meta.DurationLabel = FormatAudioDuration(meta.DurationSec)
					}
				}
			}
		}
		// Check Fraunhofer VBRI header at fixed offset i + 4 + 32.
		vbriOff := i + 36
		if meta.DurationSec <= 0 && vbriOff+18 <= audioEnd && string(head[vbriOff:vbriOff+4]) == "VBRI" {
			hasVBRHeaderFrame = true
			totalFrames := binary.BigEndian.Uint32(head[vbriOff+14 : vbriOff+18])
			if totalFrames > 0 {
				meta.DurationSec = float64(uint64(totalFrames)*uint64(samplesPerFrame)) / float64(sampleRate)
				meta.DurationLabel = FormatAudioDuration(meta.DurationSec)
			}
		}
		if hasVBRHeaderFrame {
			var frameLen int
			if layerBits == 3 {
				frameLen = ((12*bitrateKbps*1000)/sampleRate + padBit) * 4
			} else if layerBits == 1 && verBits != 3 {
				frameLen = (72*bitrateKbps*1000)/sampleRate + padBit
			} else {
				frameLen = (144*bitrateKbps*1000)/sampleRate + padBit
			}
			if frameLen > 0 {
				audioPayloadOff = i + frameLen
			}
		}

		// CBR bitrate calculation when no VBR frame count header was present.
		if meta.DurationSec <= 0 && !hasVBRHeaderFrame {
			meta.cbrBitrateBps = bitrateKbps * 1000
			audioBytes := audioEnd - i
			if audioBytes > 0 {
				meta.DurationSec = float64(audioBytes*8) / float64(meta.cbrBitrateBps)
				meta.DurationLabel = FormatAudioDuration(meta.DurationSec)
			}
		}
		break
	}

	if foundFrame && audioPayloadOff >= 0 && audioPayloadOff < audioEnd {
		audioPayload := head[audioPayloadOff:audioEnd]
		if hasNonZeroAudioPayload(audioPayload, minCompressedWaveformPayloadBytes) {
			meta.Waveform = computeByteEnergyWaveformBars(audioPayload)
			meta.HasWaveform = true
		}
	}
	return meta
}

func skipID3v2Tag(head []byte) int {
	if len(head) < 10 || string(head[0:3]) != "ID3" {
		return 0
	}
	for i := 6; i < 10; i++ {
		if head[i]&0x80 != 0 {
			return 0
		}
	}
	tagSize := int(head[6])<<21 | int(head[7])<<14 | int(head[8])<<7 | int(head[9])
	total := 10 + tagSize
	if (head[5] & 0x10) != 0 {
		total += 10 // ID3v2.4 footer
	}
	if total < 10 {
		return 0
	}
	if total > len(head) {
		return len(head)
	}
	return total
}

func computeByteEnergyWaveformBars(payload []byte) [AttachmentWaveformBars]float32 {
	if len(payload) == 0 {
		return uniformWaveformBars(0.32)
	}
	var raw [AttachmentWaveformBars]float64
	n := len(payload)
	for bar := 0; bar < AttachmentWaveformBars; bar++ {
		start := bar * n / AttachmentWaveformBars
		end := (bar + 1) * n / AttachmentWaveformBars
		if end <= start {
			end = min(n, start+1)
		}
		if start >= n {
			start = n - 1
			end = n
		}
		chunk := payload[start:end]
		step := max(1, len(chunk)/128)
		var sum float64
		var count int
		for i := 0; i < len(chunk); i += step {
			b := chunk[i]
			// Exclude 0x00 / 0xFF padding bytes from inflating energy so quiet/padded frames dip naturally.
			if b == 0x00 || b == 0xFF {
				count++
				continue
			}
			dev := math.Abs(float64(int(b) - 128))
			sum += dev
			count++
		}
		if count > 0 {
			raw[bar] = sum / (float64(count) * 128.0)
		}
	}
	return normalizeWaveformAmplitudes(raw)
}

func normalizeWaveformAmplitudes(raw [AttachmentWaveformBars]float64) [AttachmentWaveformBars]float32 {
	minV := math.Inf(1)
	maxV := 0.0
	for _, v := range raw {
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	if maxV <= 1e-6 {
		return uniformWaveformBars(minWaveformBarHeight)
	}
	span := maxV - minV
	var out [AttachmentWaveformBars]float32
	for i, v := range raw {
		var norm float64
		if span > 1e-4 && minV > 0.08*maxV {
			// Stretch compressed-frame dynamic range across [0.18, 1.0].
			norm = (v - minV) / span
		} else {
			norm = v / maxV
		}
		if norm < 0 {
			norm = 0
		}
		if norm > 1 {
			norm = 1
		}
		h := float32(minWaveformBarHeight + norm*(maxWaveformBarHeight-minWaveformBarHeight))
		if h < minWaveformBarHeight {
			h = minWaveformBarHeight
		}
		if h > maxWaveformBarHeight {
			h = maxWaveformBarHeight
		}
		out[i] = h
	}
	return out
}

func uniformWaveformBars(h float32) [AttachmentWaveformBars]float32 {
	if h < minWaveformBarHeight {
		h = minWaveformBarHeight
	}
	if h > maxWaveformBarHeight {
		h = maxWaveformBarHeight
	}
	var out [AttachmentWaveformBars]float32
	for i := range out {
		out[i] = h
	}
	return out
}
