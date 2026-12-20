package sony

import (
	"os"
	"path/filepath"
	"testing"
)

// A synthetic document with the structure Sony writes (element and attribute
// names as in real sidecars; values invented).
const sample = `<?xml version="1.0" encoding="UTF-8"?>
<NonRealTimeMeta xmlns="urn:schemas-professionalDisc:nonRealTimeMeta:ver.2.20" xmlns:lib="urn:schemas-professionalDisc:lib:ver.2.10" lastUpdate="2026-06-13T15:02:11-05:00">
	<TargetMaterial umidRef="060A2B340101010501010D4313000000000000000000000000000000000000"/>
	<Duration value="1438"/>
	<LtcChangeTable tcFps="30" halfStep="true">
		<LtcChange frameCount="0" value="45511105" status="increment"/>
		<LtcChange frameCount="1437" value="61061205" status="end"/>
	</LtcChangeTable>
	<CreationDate value="2026-06-13T15:02:11-05:00"/>
	<VideoFormat>
		<VideoRecPort port="DIRECT"/>
		<VideoFrame videoCodec="AVC_3840_2160_HP@L51" captureFps="59.94p" formatFps="59.94p"/>
		<VideoLayout pixel="3840" numOfVerticalLine="2160" aspectRatio="16:9"/>
	</VideoFormat>
	<AudioFormat numOfChannel="2">
		<AudioRecPort port="DIRECT" audioCodec="LPCM16" trackDst="CH1"/>
		<AudioRecPort port="DIRECT" audioCodec="LPCM16" trackDst="CH2"/>
	</AudioFormat>
	<Device manufacturer="Sony" modelName="ILCE-7RM5" serialNo="1234567"/>
	<RecordingMode type="normal" cacheRec="false"/>
	<AcquisitionRecord>
		<Group name="CameraUnitMetadataSet">
			<Item name="CaptureGammaEquation" value="s-log3-cine"/>
			<Item name="CaptureColorPrimaries" value="s-gamut3-cine"/>
			<Item name="CodingEquations" value="rec709"/>
		</Group>
	</AcquisitionRecord>
</NonRealTimeMeta>`

func TestParse(t *testing.T) {
	m, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if m.Model != "ILCE-7RM5" || m.Serial != "1234567" || FriendlyCamera(m.Model) != "A7R V" {
		t.Errorf("device: %+v", m)
	}
	if m.StartTC == nil || m.StartTC.String() != "05:11:51;05" {
		t.Errorf("start tc: %v", m.StartTC)
	}
	if !m.HalfStep || m.TCBase != 30 || m.DurationFrames != 1438 {
		t.Errorf("ltc table: %+v", m)
	}
	if m.Gamma != "s-log3-cine" || m.Gamut != "s-gamut3-cine" {
		t.Errorf("gamma: %q %q", m.Gamma, m.Gamut)
	}
	if m.Created.IsZero() || m.Created.Hour() != 15 {
		t.Errorf("created: %v", m.Created)
	}
	if m.CaptureFPS < 59.9 || m.CaptureFPS > 59.95 {
		t.Errorf("capture fps: %v", m.CaptureFPS)
	}
}

func TestParseLTC(t *testing.T) {
	for in, want := range map[string]string{
		"45511105": "05:11:51;05",
		"61061205": "05:12:06;21", // 0x61: drop flag, another flag bit, frame 21
		"00000001": "01:00:00:00",
		"23595923": "23:59:59:23",
	} {
		tc, err := ParseLTC(in, 30)
		if err != nil {
			t.Fatal(err)
		}
		if tc.String() != want {
			t.Errorf("%s: got %s want %s", in, tc, want)
		}
	}
	if _, err := ParseLTC("zz000000", 30); err == nil {
		t.Error("expected error")
	}
}

func TestSidecarAndEmbedded(t *testing.T) {
	dir := t.TempDir()
	clip := filepath.Join(dir, "C0001.MP4")
	// A fake container: binary junk, then the XML, then more junk.
	junk := make([]byte, 100000)
	for i := range junk {
		junk[i] = byte(i * 7)
	}
	data := append(append(append([]byte{}, junk...), sample...), junk[:5000]...)
	if err := os.WriteFile(clip, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if SidecarPath(clip) != "" {
		t.Error("no sidecar expected yet")
	}
	m, err := ReadEmbedded(clip)
	if err != nil || m.Model != "ILCE-7RM5" {
		t.Fatalf("embedded: %v %+v", err, m)
	}
	side := filepath.Join(dir, "C0001M01.XML")
	os.WriteFile(side, []byte(sample), 0o644)
	if got := SidecarPath(clip); got != side {
		t.Errorf("sidecar path: %q", got)
	}
}
