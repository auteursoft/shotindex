#!/usr/bin/env bash
# Builds a small set of synthetic "camera cards" that imitate the folder
# layout, file naming, sidecars, proxies, timecode and audio layout of a
# Sony FX6 and Sony Alpha bodies, for exercising shotindex without real
# footage. Needs ffmpeg (with libx264 and the flite voice) and python3 with
# numpy. An optional second argument is a photo containing a face, used as
# picture content for the face detector.
#
#   scripts/make-test-media.sh OUTDIR [FACE.jpg]
set -euo pipefail
OUT=${1:?usage: make-test-media.sh OUTDIR [FACE.jpg]}
FACE=${2:-}
HERE=$(cd "$(dirname "$0")" && pwd)
W=$OUT/_work
mkdir -p "$W"
ff() { ffmpeg -hide_banner -loglevel error -y "$@"; }
say() { ff -f lavfi -i "flite=text='$2':voice=$1" -ar 48000 -ac 1 "$3"; }

python3 "$HERE/synth_audio.py" "$W"
say slt "Dearly beloved, we are gathered here today to celebrate the marriage of these two wonderful people. Marriage is a promise made in the hearts of two people who love each other, and it takes a lifetime to fulfil. Please face one another, and join hands." "$W/officiant.wav"
say awb "I promise to love you and to stand beside you. I promise to laugh with you, and to hold you when you cry. With this ring, I give you my heart. From this day forward, you shall not walk alone." "$W/vows1.wav"
say rms "I take you to be my partner in life. I will cherish our friendship, and love you today, tomorrow, and forever. I will trust you and honour you. I will laugh with you and cry with you. With this ring, I thee wed." "$W/vows2.wav"
say slt "By the power vested in me, I now pronounce you married. You may kiss." "$W/pronounce.wav"
say rms "I have known the groom for fifteen years, since we were roommates in college. He once drove four hours in the snow to bring me a spare tyre. That is the kind of friend he is. So please raise your glasses, everybody, to the happy couple. May your life together be long, and full of laughter. Cheers." "$W/toast.wav"

# Sidecar in the structure Sony writes. Args: file model serial ltc tcfps halfstep date capture format gamma channels frames
sidecar() {
cat > "$1" <<XML
<?xml version="1.0" encoding="UTF-8"?>
<NonRealTimeMeta xmlns="urn:schemas-professionalDisc:nonRealTimeMeta:ver.2.20" xmlns:lib="urn:schemas-professionalDisc:lib:ver.2.10" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" lastUpdate="$7">
	<TargetMaterial umidRef="060A2B340101010501010D4313000000000000000000000000000000000000"/>
	<Duration value="${12}"/>
	<LtcChangeTable tcFps="$5" halfStep="$6">
		<LtcChange frameCount="0" value="$4" status="increment"/>
	</LtcChangeTable>
	<CreationDate value="$7"/>
	<VideoFormat>
		<VideoRecPort port="DIRECT"/>
		<VideoFrame videoCodec="AVC_3840_2160_HP@L51" captureFps="$8" formatFps="$9"/>
		<VideoLayout pixel="3840" numOfVerticalLine="2160" aspectRatio="16:9"/>
	</VideoFormat>
	<AudioFormat numOfChannel="${11}"/>
	<Device manufacturer="Sony" modelName="$2" serialNo="$3"/>
	<RecordingMode type="normal" cacheRec="false"/>
	<AcquisitionRecord>
		<Group name="CameraUnitMetadataSet">
			<Item name="CaptureGammaEquation" value="${10}"/>
			<Item name="CaptureColorPrimaries" value="rec709"/>
			<Item name="CodingEquations" value="rec709"/>
		</Group>
	</AcquisitionRecord>
</NonRealTimeMeta>
XML
}
X264="-c:v libx264 -preset ultrafast -pix_fmt yuv420p"
PROXY="-c:v libx264 -preset ultrafast -pix_fmt yuv420p -vf scale=640:360 -g 15 -c:a aac -b:a 96k"

# Picture content with a face in it: the photo composited, undistorted, on a
# plain 16:9 background and drifting slightly. $1 is the height of the photo
# in the 720-line frame, which sets how large the face reads.
facevf() {
  if [ -n "$FACE" ]; then
    echo "[0:v]scale=-2:$1[f];color=c=0x56606b:s=1280x720:r=24000/1001[bg];[bg][f]overlay=x='(W-w)/2+14*sin(t/3)':y='(H-h)/2+6*sin(t/2)':shortest=1"
  else
    echo "[0:v]null"
  fi
}
if [ -n "$FACE" ]; then
  FACESRC=(-loop 1 -framerate 24000/1001 -i "$FACE")
else
  FACESRC=(-f lavfi -i "smptehdbars=s=1280x720:r=24000/1001")
fi

### FX6: XDROOT/Clip/*.MXF, four mono 24-bit channels, sidecar, proxy in XDROOT/Sub.
FX=$OUT/Wedding_A/FX6_card/XDROOT
mkdir -p "$FX/Clip" "$FX/Sub"
# One long ceremony take: music in, officiant, vows, applause, music out.
ff -i "$W/ballad.wav" -i "$W/officiant.wav" -i "$W/vows1.wav" -i "$W/vows2.wav" -i "$W/pronounce.wav" -i "$W/applause.wav" -i "$W/dance.wav" \
  -filter_complex "[0]atrim=0:38,volume=0.5[a0];[5]atrim=0:14[a5];[6]atrim=0:30,volume=0.6[a6];[a0][1][2][3][4][a5][a6]concat=n=7:v=0:a=1[a]" -map "[a]" -ar 48000 "$W/ceremony.wav"
DUR=$(ffprobe -v error -show_entries format=duration -of csv=p=0 "$W/ceremony.wav")
NAME=A001C001_260613AB
ff "${FACESRC[@]}" -i "$W/ceremony.wav" -i "$W/hum.wav" \
  -filter_complex "$(facevf 300),format=yuv422p10le[v];[1:a]asplit=2[c1][c2x];[c2x]volume=0.5[c2];anullsrc=r=48000:cl=mono[c3];[2:a]aloop=loop=-1:size=960000[c4]" \
  -map "[v]" -map "[c1]" -map "[c2]" -map "[c3]" -map "[c4]" -t "$DUR" \
  -c:v libx264 -preset ultrafast -g 1 -pix_fmt yuv422p10le -c:a pcm_s24le -ar 48000 -timecode 15:30:00:00 "$FX/Clip/$NAME.MXF"
FR=$(ffprobe -v error -select_streams v:0 -count_packets -show_entries stream=nb_read_packets -of csv=p=0 "$FX/Clip/$NAME.MXF")
sidecar "$FX/Clip/${NAME}M01.XML" ILME-FX6V 4001234 00003015 24 false 2026-06-13T15:30:00-05:00 23.98p 23.98p s-cinetone 4 "$FR"
ff -i "$FX/Clip/$NAME.MXF" -map 0:v -map 0:a:0 $PROXY -timecode 15:30:00:00 "$FX/Sub/${NAME}S03.MP4"

### A7R V: PRIVATE/M4ROOT/CLIP/C000n.MP4, stereo PCM, sidecars, proxies in SUB.
A5=$OUT/Wedding_A/A7RV_card/PRIVATE/M4ROOT
mkdir -p "$A5/CLIP" "$A5/SUB" "$A5/THMBNL"
# C0001: quiet establishing b-roll, 23.976, S-Log3 flagged in the sidecar.
ff -f lavfi -i "mandelbrot=s=1280x720:r=24000/1001:maxiter=200" -i "$W/roomtone.wav" -t 22 $X264 -g 12 -c:a pcm_s16le -ac 2 -timecode 14:05:10:00 "$A5/CLIP/C0001.MP4"
sidecar "$A5/CLIP/C0001M01.XML" ILCE-7RM5 5005678 00100514 24 false 2026-06-13T14:05:10-05:00 23.98p 23.98p s-log3-cine 2 528
ff -i "$A5/CLIP/C0001.MP4" $PROXY "$A5/SUB/C0001S03.MP4"
# C0002: 59.94p drop-frame. ffmpeg counts this timecode at 60, a camera at 30: ;04 here is ;02 in the sidecar.
# It is a second angle on the ceremony and overlaps the FX6 take in time.
ff -f lavfi -i "testsrc2=s=1280x720:r=60000/1001" -i "$W/ceremony.wav" -t 50 $X264 -g 30 -c:a pcm_s16le -ac 2 -timecode "15:31:00;04" "$A5/CLIP/C0002.MP4"
sidecar "$A5/CLIP/C0002M01.XML" ILCE-7RM5 5005678 42003115 30 true 2026-06-13T15:31:00-05:00 59.94p 59.94p rec709 2 2997
# C0003: lens cap, three seconds.
ff -f lavfi -i "color=c=black:s=1280x720:r=24000/1001" -f lavfi -i "anullsrc=r=48000:cl=stereo" -t 3 $X264 -c:a pcm_s16le -timecode 16:00:00:00 "$A5/CLIP/C0003.MP4"
sidecar "$A5/CLIP/C0003M01.XML" ILCE-7RM5 5005678 00000016 24 false 2026-06-13T16:00:00-05:00 23.98p 23.98p rec709 2 72
: > "$A5/THMBNL/C0001T01.JPG"

### A7R IV: its own C0001.MP4 (same name as the A7R V's), a roaming reception clip.
A4=$OUT/Wedding_A/A7RIV_card/PRIVATE/M4ROOT
mkdir -p "$A4/CLIP"
# Toast on a held shot, then a hard change to a busy dance floor.
ff -i "$W/toast.wav" -i "$W/dance.wav" -filter_complex "[1]atrim=0:35[d];[0][d]concat=n=2:v=0:a=1[a]" -map "[a]" "$W/reception.wav"
TD=$(ffprobe -v error -show_entries format=duration -of csv=p=0 "$W/toast.wav")
ff "${FACESRC[@]}" -f lavfi -i "life=s=320x180:r=24000/1001:mold=10:ratio=0.2:death_color=#101028:life_color=#ff80c0,scale=1280:720:flags=neighbor,eq=brightness=-0.25" -i "$W/reception.wav" \
  -filter_complex "$(facevf 700),trim=0:${TD},setpts=PTS-STARTPTS[a];[1:v]trim=0:35,setpts=PTS-STARTPTS[b];[a][b]concat=n=2:v=1:a=0[v]" -map "[v]" -map 2:a \
  $X264 -g 12 -c:a pcm_s16le -ac 2 -timecode 19:42:07:00 "$A4/CLIP/C0001.MP4"
FR=$(ffprobe -v error -select_streams v:0 -count_packets -show_entries stream=nb_read_packets -of csv=p=0 "$A4/CLIP/C0001.MP4")
sidecar "$A4/CLIP/C0001M01.XML" ILCE-7RM4 4409999 00074219 24 false 2026-06-13T19:42:07-05:00 23.98p 23.98p rec709 2 "$FR"

### A1 II: S&Q slow motion, no audio; and a clip copied off the card without its sidecar.
A1=$OUT/Wedding_A/A1II_card/PRIVATE/M4ROOT
mkdir -p "$A1/CLIP"
ff -f lavfi -i "testsrc2=s=1280x720:r=24000/1001,hue=h=t*20" -t 12 $X264 -g 12 -an -timecode 17:15:00:00 "$A1/CLIP/C0007.MP4"
sidecar "$A1/CLIP/C0007M01.XML" ILCE-1M2 1102222 00001517 24 false 2026-06-13T17:15:00-05:00 119.88p 23.98p rec709 0 288
mkdir -p "$OUT/Wedding_A/copied_loose"
ff -f lavfi -i "cellauto=s=1280x720:r=24000/1001:rule=110" -i "$W/applause.wav" -t 12 $X264 -g 12 -c:a pcm_s16le -ac 2 -timecode 17:40:00:00 "$W/loose.mp4"
sidecar "$W/loose.xml" ILCE-1M2 1102222 00004017 24 false 2026-06-13T17:40:00-05:00 23.98p 23.98p rec709 2 288
# Append the metadata inside a well-formed top-level "free" box, as a stand-in for Sony's embedded copy.
python3 - "$W/loose.mp4" "$W/loose.xml" "$OUT/Wedding_A/copied_loose/C0011.MP4" <<'PY'
import struct, sys
mp4, xml, out = sys.argv[1:]
x = open(xml, "rb").read()
open(out, "wb").write(open(mp4, "rb").read() + struct.pack(">I4s", len(x) + 8, b"free") + x)
PY

rm -rf "$W"
echo "Test cards written to $OUT"
