# shotindex

`shotindex` reads folders of camera-original video, works out what kind of shot each
stretch of each clip is, and writes that as files Avid Media Composer can import and as
a page you can browse. It is written for raw wedding footage from Sony bodies (FX6,
A7R IV, A7R V, A1 II), where a day's shooting is hundreds of unnamed clips and a few
very long takes.

It is a single Go program with no Go dependencies. It uses `ffmpeg` and `ffprobe` to
read the files. Nothing is uploaded anywhere: by default the only network connection it
will ever make is to a vision model running on the same computer, and only if you name
one.

## What it does

For every clip it finds, it:

1. Reads the timecode, frame rate, duration and audio layout from the file, and the
   camera model, serial number, recording date, capture frame rate and picture profile
   from Sony's metadata (the `…M01.XML` sidecar, or the copy embedded in the clip when
   the sidecar was left behind on the card).
2. Decodes the picture at low resolution about twice a second and the sound in full,
   and measures brightness, colour, movement, faces, and what the sound is.
3. Divides the clip into shots where it changes character: where the sound goes from
   music to speech, where the camera is pointed at something new, where there is a cut.
   Camera originals rarely contain cuts, so this is mostly about finding the moments
   inside long takes.
4. Labels each shot (see "Labels" below).
5. Groups clips from all cameras into events by the time of day they were shot.
6. Writes the index.

## Requirements

- Go 1.22 or newer, to build.
- FFmpeg 5.1 or newer (`ffmpeg` and `ffprobe` on the `PATH`, or pass `--ffmpeg` and
  `--ffprobe`). On macOS: `brew install ffmpeg`. On Windows: `winget install ffmpeg`.
- Optional: a local vision model server (see "Describing what is in the frame").

It was built and tested on Linux. Nothing in it is platform-specific, and it is meant
to run on macOS or Windows, but it has not been run there yet.

## Build

```sh
cd shotindex
go build -o shotindex .
go test ./...          # the end-to-end tests need ffmpeg and skip themselves without it
./shotindex doctor     # confirms ffmpeg is found and new enough
```

## Run

Give each wedding its own output folder.

```sh
./shotindex scan -o ~/ShotIndex/niece  "/Volumes/Footage/Niece wedding"
./shotindex scan -o ~/ShotIndex/nephew "/Volumes/Footage/Nephew wedding"
```

Point it at the top of the footage, whether that is whole card images
(`PRIVATE/M4ROOT/CLIP`, `XDROOT/Clip`) or folders of loose clips. It walks everything
underneath. A scan can be interrupted with Ctrl-C and run again: finished clips are
cached in the output folder, so it picks up where it stopped, and a later run with
different shot or Avid settings does not decode anything twice.

Try it on a small part first: `--limit 20` analyses only the first twenty clips.

Useful flags (`./shotindex scan -h` lists all of them):

| Flag | Meaning |
|---|---|
| `-o DIR` | Output folder. Default `shotindex-out`. |
| `-j N` | Clips analysed at once. Default is a quarter of the CPU cores; ffmpeg itself uses several threads per clip. |
| `--limit N` | Only the first N clips. |
| `--min-shot 8` | Shortest stretch worth its own entry, in seconds. |
| `--max-shot 180` | Longer shots are divided at a quiet moment, so a 40-minute ceremony take gets a marker and a thumbnail every few minutes. `0` turns this off. |
| `--event-gap 10` | Minutes with no camera rolling that start a new event. |
| `--no-proxies` | Decode the originals even when camera proxies exist. |
| `--audio-source original` | Read sound from the camera original even when the picture comes from a proxy. |
| `--hwaccel auto` | Let ffmpeg use hardware decoding (VideoToolbox on a Mac). Off by default. |
| `--camera PART=LABEL` | Name the camera for clips that carry no Sony device record, by a piece of their path. Repeatable. |
| `--clock-offset "FX6=+90s"` | Correct a camera whose clock was off. Repeatable. |
| `--tz America/Chicago` | Time zone for clips that carry only a UTC time. |
| `--vision-model NAME` | Describe frames with a vision model. Off unless given. |

## What you get

```
shotindex-out/
  index.html        browse and search every shot; open it in a browser
  shots.csv         one row per shot
  clips.csv         one row per clip, with warnings and audio notes
  index.json        everything, for other tools
  avid/
    clips_23.976fps.ale       one row per clip: merge into the clips already in a bin
    subclips_23.976fps.ale    one row per shot: have Avid create a subclip for each
    markers/<day>/<camera>/<clip>.txt   a marker at the start of each shot
  frames/           the JPEG frames the page shows (640 px wide)
  cache/            analysis results, so re-runs are fast
```

There is one pair of ALE files per frame rate, because an ALE states a single frame
rate in its heading.

### Labels

Every shot gets these, from the picture and sound alone:

| Column | Values | How it is decided |
|---|---|---|
| Kind | `speech`, `music`, `crowd`, `b-roll`, `slow-motion`, `non-content` | The dominant sound; `slow-motion` when Sony's metadata says the capture rate was higher than the playback rate (S&Q); `non-content` for black frames and blips under 1.5 s. |
| Sound | `speech`, `music`, `mixed`, `crowd`, `ambient`, `silent`, `none` | Signal statistics per second, smoothed. Speech has deep 3–6 Hz modulation with pauses; music has a steady level, bass and a regular pulse; applause and room chatter are bright and steady. |
| Motion | `static`, `subject-motion`, `camera-move`, `active` | How much the frame changes between samples, and whether a whole-frame shift explains the change. |
| Light | `dark`, `low-light`, `normal`, `bright` | Median brightness. S-Log3 clips are converted to display values first, so they do not all read as grey. |
| Scale, People | `close` / `medium` / `wide`; `one` / `two` / `group` | The built-in face detector: how large the largest face is and how many there are. Left blank when no face is found reliably. |
| Flags | `black`, `high frame rate`, `possible dance floor`, … | |

With a vision model, each shot also gets a **story beat** (`getting-ready`, `details`,
`processional`, `ceremony`, `kiss-recessional`, `portraits-couple`, `speeches-toasts`,
`first-dance`, `cake-cutting`, `dancing`, `send-off` and so on; `./shotindex beats`
prints the full list), a one-line description, keywords, and indoor/outdoor. The beat
then becomes the shot's **category**; without a model the category is the kind.

Be clear about what the signal-based labels are. They will tell you "this is 46 seconds
of one person speaking on a locked-off medium shot at 3:30 pm, during the same event as
these four other clips", which is usually enough to recognise vows or a toast. They
cannot tell a first dance from a parent dance, or a cake from a bouquet. That takes
the vision model.

### Events

Clips from every camera are ordered by the time each started recording and grouped
into events: a new event starts when no camera has rolled for `--event-gap` minutes.
The page shows shots in that order, so the day reads top to bottom as it happened, with
the cameras interleaved. This depends on the camera clocks agreeing. If one body was
off, find a moment all cameras saw and correct it with `--clock-offset`. Clips with no
recording date in their metadata fall back to the file's modification time and say so
in `clips.csv`.

## Getting it into Media Composer

There are three routes. I could not run Media Composer, so none of these imports has
been tried against the real application: the file layouts follow Avid's documented
formats and the working recipes cited at the end, and the first thing to do is try
each on a handful of clips.

Link or import the footage into a bin first, as you normally do.

**1. Put the labels on your clips as bin columns.** Select the clips in the bin, choose
*Input > Import Media…* from the bin's context menu, open *Options…*, and on the *Shot
Log* tab choose **Merge events with known master clips**. Then pick
`avid/clips_<rate>fps.ale`. Each clip gains columns: Shot Category, Shot Kind, Story
Beat, Shot Scale, People, Setting, Sound, Motion, Light, Keywords, Event, Clock Time,
Cam, Capture FPS, Gamma, Audio QC, Flags, and a summary in Comments. New columns may
need the bin closing and reopening, then *Choose Columns…*. You can then sort and sift
the bin on them.

**2. Get a subclip for every shot.** The same import, but choose **Merge events with
known sources and automatically create subclips** and pick
`avid/subclips_<rate>fps.ale`. That gives a bin of subclips named like
`C0042.03 speeches-toasts`, carrying the same columns. Sort it by Event and Clock Time,
sift it to one category, and drag the selection to a timeline to get a string-out.

**3. Markers inside a long take.** Load a clip in the Source monitor, open *Tools >
Markers*, right-click in the Markers window, choose *Import Markers* and pick that
clip's file under `avid/markers/`. Each shot start becomes a coloured marker whose
comment is the shot's description. This is one clip at a time, so it is for the long
takes.

Avid matches an ALE row to a clip by a source name plus timecode, and for the clip
merge the Start and End must match exactly. Three settings decide whether it matches;
check them against one clip in your bin before importing everything:

- **Which column holds the source name.** Linked file-based clips have no tape name;
  Avid tracks them in the *Source File* column. That is the default here. If your bin
  shows the name in *Tape* instead, use `--avid-id-column Tape`.
- **What that column contains.** By default `shotindex` writes the file name with its
  extension (`C0001.MP4`). If your bin shows it without (`C0001`), use
  `--avid-id-value stem`.
- **The ALE heading.** `--avid-format` must suit your project: `1080` (the default),
  `720`, or `CUSTOM` for UHD and other rasters.

You do not need to re-scan to change these:

```sh
./shotindex export -o ~/ShotIndex/niece --avid-id-column Tape --avid-id-value stem --avid-format CUSTOM
```

Things I expect to need care, in order of likelihood:

- The Alpha bodies name every card's clips `C0001`, `C0002`, …, so two cameras produce
  clips with the same name. Matching uses the source name and the timecode together, so
  clips with the same name and different timecode are told apart, but if two cameras
  ran free-run timecode from the same jam, import one camera's clips at a time.
- 59.94p and 119.88p clips. Their timecode counts at 30 (each count covers two or four
  frames), which is how the cameras write it. If your project displays 60-frame
  timecode for these, the ALE values will not line up.
- Mixed frame rates in one project. Import each `_<rate>fps.ale` with only that rate's
  clips selected.

If the ALE routes will not match on your setup, the page and `shots.csv` still give you
clip name and source timecode for every shot, which is enough to find it by hand.

## The page

Open `index.html` in a browser. It is one file plus the `frames` folder and makes no
network requests. It shows every shot as a card with a thumbnail, grouped by event in
story order (or by category, or by clip), with filters for day, event, camera,
category, sound, scale, motion and light, and a search box over clip names,
descriptions and keywords.

Clicking a timecode copies `clip name, in, out`. Starring shots builds a pick list, in
the order you star them; **Download picks as ALE** saves that list as an ALE of
subclips, numbered in pick order, to import by route 2 above. That is the closest thing
here to roughing out a storyline before opening Avid.

## Describing what is in the frame

The built-in analysis cannot see that a frame shows rings on a table or a bride on a
staircase. A vision-language model can. `shotindex` will use one if you give it a
name, over the OpenAI-compatible API that Ollama, LM Studio and llama.cpp's server all
provide:

```sh
ollama pull qwen3-vl:8b          # the model Ollama's own vision example uses; any vision model works
./shotindex doctor --vision-model qwen3-vl:8b
./shotindex scan -o ~/ShotIndex/niece --vision-model qwen3-vl:8b "/Volumes/Footage/Niece wedding"
```

It shows the model one 640-pixel frame per shot, plus one every `--vision-interval`
seconds (default 30) inside long shots, with what it already measured (sound, light,
clock time) as a hint, and asks for a beat, scale, people, setting, a description and
keywords as JSON. Where the beat changes inside a take, the take is divided there.
Answers are cached per frame, so a re-run asks nothing twice, and adding a model later
re-uses the signal analysis already done.

By default the server must be on this computer (`127.0.0.1`, `localhost`). A server on
another machine, on your network or on the internet, is refused unless you pass
`--allow-remote-vision`, because that sends frames of the footage to it. A hosted
model would label better than a small local one; whether family footage should go to
one is your decision, and the tool does nothing of the kind unless told. For a server
that needs a key, set `SHOTINDEX_VISION_API_KEY`.

To change the list of beats (for a tea ceremony, a baraat, a hora), write the built-in
list to a file, edit it, and pass it back:

```sh
./shotindex beats > beats.txt
./shotindex scan --beats beats.txt --vision-model … 
```

I could not test this against a real model: the build machine could reach neither a
model server nor a model download. The client is tested against a stand-in server that
behaves like a real one (rejects the strict JSON format the way older servers do,
returns fenced and slightly off JSON the way small models do). Expect to adjust the
prompt in `internal/vision/vision.go` once you see what your model says about real
frames.

## Speed, and camera proxies

If you recorded proxies in camera (`…/M4ROOT/SUB/C0001S03.MP4`,
`…/XDROOT/Sub/<clip>S03.MP4`), `shotindex` finds them and analyses those instead of the
originals, taking timecode and everything else from the original. It checks that the
two are the same length first. This matters most for the FX6's XAVC-I and the Alphas'
XAVC S-I, which are all-intra: every frame of a 4K original has to be read to get its
sound and decoded to get its picture.

For long-GOP files (XAVC S, XAVC HS, XAVC-L) it decodes keyframes only; I have assumed
these cameras write one every half second to a second. On the four-core build machine,
in software, a 20-second UHD 59.94p 10-bit 4:2:2 HEVC test clip with a keyframe every
second took 1.6 seconds to analyse, about twelve times faster than real time. Files
whose keyframes turn out to be sparse are detected and decoded in full. I have no figure for 4K all-intra originals. `--hwaccel auto` should help on a
Mac and is worth a try on a few clips; it is off by default because I could not test
it.

One consequence of proxies: a proxy carries compressed audio and may not carry every
channel of the original. The sound classification is unaffected, but the per-channel
audio notes then describe the proxy. `clips.csv` says so in its warnings. Use
`--audio-source original` when you want the notes to be exact.

## Audio notes for RX

For each audio channel `shotindex` records peak and RMS level, the level between words,
runs of full-scale samples, mains hum at 50 or 60 Hz, and the share of energy below
80 Hz, and turns them into short notes in the Audio QC column, naming the RX module to
reach for: clipping (De-clip), hum (De-hum), heavy low-frequency energy outside music
(De-wind, De-rustle), a high noise floor under speech (Voice De-noise, Dialogue
Isolate), and silent channels, so you know which of the FX6's four channels are worth
opening. These are screening measurements, not a substitute for listening.

## When the labels are wrong

The thresholds were set on synthetic test material (see "What was and was not tested").
Real rooms, real microphones and real music will not sit exactly where the synthetic
ones do. To see what the program measured for a clip whose content you know:

```sh
./shotindex debug "/path/to/C0042.MP4" > c0042.tsv
```

That prints every picture sample, every second of sound with its features and class,
every channel's levels, and the shots, as tab-separated text. The sound rules are one
function, `classifySecond` in `internal/analyze/audioclass.go`; the motion, light and
face rules are in `describe` in `internal/segment/segment.go`; the face detector's
confidence bar is `faceQuality` in `internal/analyze/video.go`. A unit test pins the
sound rules to the measured values, so a change shows up as a deliberate edit to that
test.

## What was and was not tested

Tested here:

- Timecode arithmetic, including drop-frame across minute and ten-minute boundaries
  and 59.94p clips, against hand-worked values and against a real Sony sidecar's start
  and end timecodes.
- Sony metadata parsing, against the structure of a real `M01.XML` sidecar (from a
  Sony action camera; I had no sidecar from your four bodies).
- The whole pipeline, on synthetic "cards" that imitate your cameras' folder layout,
  file naming, sidecars, proxies, timecode and audio layout: an FX6-style MXF with four
  mono 24-bit channels and a proxy, Alpha-style MP4s at 23.976 and 59.94 drop-frame,
  an S&Q clip, a lens-cap clip, a clip with only embedded metadata, and two clips with
  the same name on different cameras. `scripts/make-test-media.sh` rebuilds them.
- Sound classification, on synthesised speech (ffmpeg's flite voices), synthesised
  music with and without drums, synthesised applause, room tone and hum.
- Face detection, on one portrait composited at different sizes.
- The page, loaded in a scripted browser environment: rendering, filters, search,
  grouping, picks and the ALE it generates.
- The vision path, against a stand-in server.

Not tested, because I had no access to them:

- Your footage, or any real footage from an FX6, A7R IV, A7R V or A1 II. The things
  most likely to differ from my assumptions are how each body's file reports timecode
  for 59.94p and 119.88p, and what the FX6's MXF reports for recording date when the
  sidecar is missing. `shotindex debug` on one clip from each camera will show both in
  its first line.
- Any import into Media Composer.
- Any real vision model.
- Real speech, music and applause recorded in a room.
- macOS and Windows.
- 4K all-intra decoding speed, and hardware decoding.

## What it deliberately does not do

- It does not write to, rename or move any footage. It only reads.
- It does not transcribe speech. A local Whisper pass would make vows and toasts
  searchable by what is said, and would be the most valuable next addition.
- It does not read Sony's per-frame lens data (focal length, aperture, focus distance),
  which sits in a separate track in the file. Focal length would be a better guide to
  shot scale than face size.
- It does not write AAF or EDL. ALE with subclips reaches the same place through bins,
  with a text format that can be checked by eye.
- It does not sync cameras. Media Composer does that from audio waveforms or timecode.

## Source layout

```
main.go scan.go label.go debug.go   command line, the scan pipeline, the vision stage
internal/timecode    SMPTE timecode at 24/25/30 with drop-frame; mapping picture time to timecode
internal/sony        NonRealTimeMeta sidecar and embedded metadata
internal/media       finding clips and proxies; probing a clip into a record
internal/ffx         ffmpeg and ffprobe wrappers
internal/analyze     picture pass, sound pass, DSP, sound rules
internal/pigo        face detector (trimmed copy of github.com/esimov/pigo, MIT; see its LICENSE)
internal/segment     dividing a clip into shots and describing each
internal/classify    the taxonomy
internal/vision      OpenAI-compatible vision client
internal/events      grouping clips into events
internal/export      ALE, markers, CSV, JSON, HTML
internal/cache       per-clip analysis and per-frame vision answers
scripts/             synthetic test media
```

## Where the format decisions come from

- ALE merge behaviour and the Shot Log options: Pomfort's Silverstack knowledge base
  ("Transferring metadata to Avid Media Composer") and its metadata workflow white
  paper; the Avid Community thread "How do you merge an ALE with AMA clips?", which
  gives the rule that Tape, Start and End must match exactly and that linked clips are
  matched on Source File; a Creative COW thread on creating subclips from an ALE.
- Marker text layout (user, timecode, track, colour, comment, `1`, empty, colour,
  tab-separated): the `avid-media-composer-scripts` project on GitHub and InqScribe's
  Avid marker exporter.
- Sony sidecar structure and the timecode encoding in `LtcChange`: a real sidecar
  published in the `media_gpsplot` project on GitHub, and MediaInfo's note that the
  drop-frame flag is bit 0x40 of the frames byte.
- Sony proxy naming (`S03` suffix, `Sub` folder): Sony's help guide for the FR7.
- OpenAI-compatible vision requests: Ollama's API documentation.
