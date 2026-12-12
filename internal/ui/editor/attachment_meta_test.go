package editor

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

func TestInspectAttachmentBytesPDFPageCountAndTitle(t *testing.T) {
	pdfBytes := []byte("%PDF-1.7\n" +
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n" +
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 14 >>\nendobj\n" +
		"3 0 obj\n<< /Type /Pages /Kids [5 0 R] /Count 6 >>\nendobj\n" +
		"8 0 obj\n<< /Title (Quarterly Architecture \\(2026\\)) /Author (Mote) >>\nendobj\n")

	meta := InspectAttachmentBytes("application/pdf", "arch.pdf", pdfBytes)
	if meta.Kind != AttachmentKindPDF {
		t.Fatalf("Kind = %v, want AttachmentKindPDF", meta.Kind)
	}
	if meta.PageCount != 14 {
		t.Fatalf("PageCount = %d, want 14 (root /Pages max /Count)", meta.PageCount)
	}
	if meta.PDFTitle != "Quarterly Architecture (2026)" {
		t.Fatalf("PDFTitle = %q, want %q", meta.PDFTitle, "Quarterly Architecture (2026)")
	}

	// Fallback when /Pages dictionary is at trailer beyond head: counts /Type /Page markers.
	linearizedHead := []byte("%PDF-1.6\n" +
		"10 0 obj << /Type /Page /Parent 2 0 R >> endobj\n" +
		"11 0 obj << /Type /Page /Parent 2 0 R >> endobj\n" +
		"12 0 obj << /Type /Page/MediaBox[0 0 612 792] >> endobj\n")
	metaFallback := InspectAttachmentBytes("", "scan.pdf", linearizedHead)
	if metaFallback.Kind != AttachmentKindPDF || metaFallback.PageCount != 3 {
		t.Fatalf("fallback PDF meta = %+v, want Kind=PDF PageCount=3", metaFallback)
	}
}

func makeTestWAV16Mono(sampleRate int, durationSec float64) []byte {
	numSamples := int(float64(sampleRate) * durationSec)
	dataSize := numSamples * 2
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16)) // PCM fmt chunk size
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))  // PCM format
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))  // 1 channel (mono)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*2)) // byteRate
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))            // blockAlign
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))           // bitsPerSample
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(dataSize))
	for i := 0; i < numSamples; i++ {
		progress := float64(i) / float64(max(1, numSamples))
		envelope := 0.15 + 0.85*math.Sin(math.Pi*progress)
		sample := int16(envelope * 28000 * math.Sin(2*math.Pi*440*float64(i)/float64(sampleRate)))
		_ = binary.Write(&buf, binary.LittleEndian, sample)
	}
	return buf.Bytes()
}

func makeTestMP3CBR128k(durationSec int) []byte {
	// MPEG1 Layer III, 128 kbps (brIdx=9 -> 0x90), 44100 Hz (srIdx=0 -> 0x00), Joint Stereo (0x40).
	// 128 kbps = 16000 bytes/sec. Include a 20-byte ID3v2 header to verify ID3 skipping.
	var buf bytes.Buffer
	buf.Write([]byte{'I', 'D', '3', 3, 0, 0, 0, 0, 0, 10})
	buf.Write(make([]byte, 10))

	audioBytes := durationSec * 16000
	frameSize := 417 // 144 * 128000 / 44100
	written := 0
	frameIdx := 0
	for written < audioBytes {
		rem := audioBytes - written
		chunkLen := min(frameSize, max(4, rem))
		frame := make([]byte, chunkLen)
		frame[0] = 0xFF
		frame[1] = 0xFB // MPEG1 Layer III no-CRC
		frame[2] = 0x90 // 128 kbps, 44100 Hz
		frame[3] = 0x40 // Joint Stereo
		for j := 4; j < chunkLen; j++ {
			// Modulate payload bytes across frames so waveform has realistic energy variation.
			amp := int(20 + (frameIdx*13)%100)
			if j%2 == 0 {
				frame[j] = byte(128 + amp)
			} else {
				frame[j] = byte(128 - amp)
			}
		}
		buf.Write(frame)
		written += chunkLen
		frameIdx++
	}
	return buf.Bytes()
}

func TestInspectAttachmentBytesWAVAndMP3DurationAndWaveform(t *testing.T) {
	// 1. WAV PCM (65 seconds -> "01:05")
	wav := makeTestWAV16Mono(8000, 65.0)
	// Pass only the first 64 KiB head to verify WAV header duration works even on truncated head slices!
	wavMeta := InspectAttachmentBytes("audio/wav", "voice-memo.wav", wav[:64*1024])
	if wavMeta.Kind != AttachmentKindAudio {
		t.Fatalf("WAV Kind = %v, want AttachmentKindAudio", wavMeta.Kind)
	}
	if wavMeta.DurationLabel != "01:05" {
		t.Fatalf("WAV DurationLabel = %q (sec=%v), want 01:05", wavMeta.DurationLabel, wavMeta.DurationSec)
	}
	if !wavMeta.HasWaveform {
		t.Fatal("expected WAV HasWaveform=true")
	}
	var minBar, maxBar float32 = 2, 0
	for i, b := range wavMeta.Waveform {
		if b < 0.18 || b > 1.0 {
			t.Fatalf("WAV waveform bar[%d] = %v outside [0.18, 1.0]", i, b)
		}
		if b < minBar {
			minBar = b
		}
		if b > maxBar {
			maxBar = b
		}
	}
	if maxBar-minBar < 0.15 {
		t.Fatalf("expected non-flat WAV waveform contour, min=%v max=%v", minBar, maxBar)
	}

	// 2. MP3 CBR 128 kbps with ID3v2 header (9 seconds -> "00:09")
	mp3 := makeTestMP3CBR128k(9)
	mp3Meta := InspectAttachmentBytes("audio/mpeg", "podcast.mp3", mp3)
	if mp3Meta.Kind != AttachmentKindAudio {
		t.Fatalf("MP3 Kind = %v, want AttachmentKindAudio", mp3Meta.Kind)
	}
	if mp3Meta.DurationLabel != "00:09" {
		t.Fatalf("MP3 DurationLabel = %q (sec=%v), want 00:09", mp3Meta.DurationLabel, mp3Meta.DurationSec)
	}
	if !mp3Meta.HasWaveform {
		t.Fatal("expected MP3 with >=256 non-zero audio frame payload bytes to have HasWaveform=true")
	}
	for i, b := range mp3Meta.Waveform {
		if b < 0.18 || b > 1.0 {
			t.Fatalf("MP3 waveform bar[%d] = %v outside [0.18, 1.0]", i, b)
		}
	}

	// 3. FLAC STREAMINFO header (48000 Hz, 48000 * 125 = 6,000,000 samples -> "02:05")
	// With only 8 bytes after STREAMINFO (< 256 bytes), HasWaveform must honestly remain false.
	var flac bytes.Buffer
	flac.WriteString("fLaC")
	flac.WriteByte(0x80) // last-metadata-block = 1, type = 0 (STREAMINFO)
	flac.Write([]byte{0x00, 0x00, 0x22})
	streamInfo := make([]byte, 34)
	// sampleRate = 48000 (0x0BB80), channels=2 (1), bps=16 (15), totalSamples = 6000000 (0x005B8D80)
	streamInfo[10] = 0x0B
	streamInfo[11] = 0xB8
	streamInfo[12] = 0x02 // low 4 bits of sr=0, channels=1, high bit of bps=0
	streamInfo[13] = 0xF0 // low 4 bits of bps=15, high 4 bits of totalSamples=0
	streamInfo[14] = 0x00
	streamInfo[15] = 0x5B
	streamInfo[16] = 0x8D
	streamInfo[17] = 0x80
	flac.Write(streamInfo)
	flac.Write([]byte{0xFF, 0xF8, 0x69, 0x18, 0x20, 0x90, 0x40, 0xE0})
	flacMeta := InspectAttachmentBytes("audio/flac", "clip.flac", flac.Bytes())
	if flacMeta.DurationLabel != "02:05" {
		t.Fatalf("FLAC DurationLabel = %q (sec=%v), want 02:05", flacMeta.DurationLabel, flacMeta.DurationSec)
	}
	if flacMeta.HasWaveform {
		t.Fatal("expected FLAC with <256 audio payload bytes to report HasWaveform=false")
	}

	// Appending >=256 non-zero FLAC audio frame bytes yields HasWaveform=true.
	audioFrames := make([]byte, 320)
	for i := range audioFrames {
		audioFrames[i] = byte(32 + (i*17)%180)
	}
	flac.Write(audioFrames)
	flacFullMeta := InspectAttachmentBytes("audio/flac", "clip.flac", flac.Bytes())
	if !flacFullMeta.HasWaveform {
		t.Fatal("expected FLAC with >=256 audio frame payload bytes to report HasWaveform=true")
	}
}

func TestInspectAttachmentBytesNeverFabricatesFakeWaveforms(t *testing.T) {
	// 1. Empty / nil bytes MUST produce HasWaveform=false across all audio formats.
	for _, tc := range []struct {
		mime string
		name string
	}{
		{"audio/wav", "empty.wav"},
		{"audio/mpeg", "empty.mp3"},
		{"audio/flac", "empty.flac"},
		{"audio/ogg", "empty.ogg"},
		{"audio/mp4", "empty.m4a"},
	} {
		metaNil := InspectAttachmentBytes(tc.mime, tc.name, nil)
		if metaNil.Kind != AttachmentKindAudio || metaNil.HasWaveform {
			t.Fatalf("%s nil bytes: Kind=%v HasWaveform=%v, want Audio & HasWaveform=false", tc.name, metaNil.Kind, metaNil.HasWaveform)
		}
		metaEmpty := InspectAttachmentBytes(tc.mime, tc.name, []byte{})
		if metaEmpty.Kind != AttachmentKindAudio || metaEmpty.HasWaveform {
			t.Fatalf("%s empty bytes: Kind=%v HasWaveform=%v, want Audio & HasWaveform=false", tc.name, metaEmpty.Kind, metaEmpty.HasWaveform)
		}
	}

	// 2. Header-only WAV (0 PCM data bytes) MUST report HasWaveform=false.
	wavHeaderOnly := makeTestWAV16Mono(8000, 0)
	if m := InspectAttachmentBytes("audio/wav", "silent-hdr.wav", wavHeaderOnly); m.HasWaveform {
		t.Fatal("expected header-only WAV with 0 PCM samples to report HasWaveform=false")
	}

	// 3. MP3 containing only an ID3v2 metadata tag (even >256 bytes of tag padding/art) MUST report HasWaveform=false.
	var id3Only bytes.Buffer
	// ID3v2 tag size = 512 bytes (synchsafe: 0x00, 0x00, 0x04, 0x00)
	id3Only.Write([]byte{'I', 'D', '3', 3, 0, 0, 0, 0, 4, 0})
	tagPayload := make([]byte, 512)
	for i := range tagPayload {
		tagPayload[i] = byte(65 + (i % 26))
	}
	id3Only.Write(tagPayload)
	if m := InspectAttachmentBytes("audio/mpeg", "id3-only.mp3", id3Only.Bytes()); m.HasWaveform {
		t.Fatal("expected ID3v2-only MP3 without MPEG audio frames to report HasWaveform=false")
	}

	// 4. M4A containing only ftyp + moov metadata without mdat audio payload MUST report HasWaveform=false.
	var m4aHeaderOnly bytes.Buffer
	_ = binary.Write(&m4aHeaderOnly, binary.BigEndian, uint32(16))
	m4aHeaderOnly.WriteString("ftypM4A ")
	_ = binary.Write(&m4aHeaderOnly, binary.BigEndian, uint32(0))
	if m := InspectAttachmentBytes("audio/mp4", "meta-only.m4a", m4aHeaderOnly.Bytes()); m.HasWaveform {
		t.Fatal("expected metadata-only M4A without mdat payload to report HasWaveform=false")
	}
}
