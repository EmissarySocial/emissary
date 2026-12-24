# MediaServer 2

This project reworks how Emissary stores, transforms, and serves media through [benpate/mediaserver](https://github.com/benpate/mediaserver). It fixes defects found in an audit of mediaserver v0.24.0 and its Emissary call sites, reduces the storage and disk traffic of each request, adds image and audio features, and builds the path to serving video. Transcoding moves into Emissary's turbine queue, and every rendition is described by media rules: a JSON grammar of typed steps that MediaServer compiles into FFmpeg arguments.

Most changes belong in `benpate/mediaserver`. Queue changes belong in `benpate/turbine`. Emissary changes are limited to its handlers, `model.Attachment` and `model.AttachmentRules`, `build.StepViewAttachment`, the upload steps, Template loading, and a new transcode task. Library work follows the root [AGENTS.md](AGENTS.md): a local `replace` at the top of `go.mod`, then a library tag, a pin bump, and removal of the `replace`, with the Emissary commit that adapts to the tag on the same branch.

## Goals

1. No upload can make FFmpeg read anything other than the uploaded file.
2. One request triggers at most one transcode, and the number of distinct renditions of a file is bounded.
3. Every rendition that MediaServer advertises is a valid file of the type it is served as.
4. A cold request touches storage once for the original and once for the processed copy, and writes to local disk as few times as FFmpeg requires.
5. Transcoding happens once per file across all servers, outside the request path, for any file large enough to need it.
6. Video uploads play in current browsers and federate with the metadata that Mastodon and other ActivityPub servers read.
7. Every rendition is described by data that a Template author writes and the server validates at load, and no part of that data reaches FFmpeg as text it parses.
8. A long transcode runs once, does not delay federation or other queued work, and can run on servers set aside for it.

## Current pipeline (v0.24.0)

`MediaServer.Serve` (`mediaserver_serve.go:14`) checks three layers: a working copy on local disk, then the processed cache (S3 or disk), then the original. On a cold request with S3 storage, one file goes through these steps:

1. S3 GET of the original, written in full to a local temp file named with the original's extension (`mediaserver_process.go:140`).
2. FFmpeg writes a second local temp file.
3. That file is copied into an S3 PUT to the processed cache.
4. A second S3 GET reads the processed file back, and a third local copy becomes the working file (`mediaserver_serve.go:154-163`).
5. `http.ServeContent` serves the working file, with Range support.

That is two S3 GETs, one PUT, and three full local writes before the first byte is sent. All of it runs inside the HTTP request, bounded by a 5-minute timeout. `singleflight` joins concurrent builds within one process only. Emissary creates one `WorkingDirectory` shared by every Domain (`server/factory_core.go:1293`): `os.TempDir()`, a 4-minute TTL, and 10,000 entries, with no limit on bytes.

## Phase 1: Defects

Each item names the defect, the change, and the test that shows it fixed. Items are ranked by severity.

### D1. An uploaded playlist can read other files on the server

MediaServer chooses the FFmpeg path from the original filename (`mediaserver_process.go:110`) and names the temp input with the same extension (`:140`). Go's `mime.TypeByExtension` maps `.m3u8` and `.m3u` to `audio/x-mpegurl`, so an upload named `x.m3u8` is treated as audio and FFmpeg opens it with the HLS demuxer. Tested on FFmpeg 6.1: an `http://` entry was refused, and a `file:///tmp/victim_b128.mp3` entry was followed and transcoded into the output. Working files of every Domain sit in the shared `os.TempDir()` under the name `<attachmentID>_<args>.<ext>`, so one Domain's upload can read another Domain's media.

Emissary's embedded templates all set `accept-type`, and byte sniffing refuses a text playlist there. Any external template that leaves `accept-type` empty is exposed, because `verifyContentType` treats an empty pattern as "allow anything" (`build/step_UploadAttachments.go:355`).

Change:

- Pass `-format_whitelist` before every `-i`, listing only the demuxers MediaServer supports: `mp3,mov,mp4,m4a,matroska,webm,ogg,flac,wav,aac,image2,png_pipe,jpeg_pipe,webp_pipe,gif`. Tested: it refuses the playlist and still reads real MP3 and PNG input. Reference: [FFmpeg format options](https://ffmpeg.org/ffmpeg-formats.html#Format-Options).
- Add the sniffed content type to `FileSpec` (for example `OriginalContentType`), and choose the pipeline and the temp input's extension from it rather than from the uploaded name. `model.Attachment.CanServeInline` and `isInlineMediaCategory` change with it, so the two decisions keep using the same input.
- Keep `-protocol_whitelist file` on every FFmpeg call, as `getCoverPhoto` already does.

Done when a test uploads a playlist named `.m3u8` that references another local media file, and the request fails without opening that file.

### D2. One URL can trigger unlimited transcodes and cache objects

The cache key uses the raw `Width` and `Height` (`filespec.go:92-120`), while FFmpeg scales to `round100` of them (`filespec.go:167`). `?width=101` through `?width=200` therefore produce 100 cache keys and 100 FFmpeg runs for one identical output. Any Attachment without a fixed `Rules.Width` takes `width`, `height`, and `bitrate` from the query (`model/attachmentRules.go:48-50`). Nothing limits concurrent FFmpeg processes, so a loop over widths can saturate CPU and fill the processed bucket.

Change:

- Build the cache key from the rounded values that FFmpeg uses.
- Clamp requested dimensions to the stored `Attachment.Width` and `Attachment.Height`, so no two requests above the source size create separate renditions.
- Snap requested sizes to a fixed set of widths, defined once in `AttachmentRules`, and the same for bitrates.
- Add a per-process semaphore around `ffmpeg.Run`, configured through a new `mediaserver.Option`.

Done when requests for every width from 1 to 1,000 produce at most the number of renditions in the size set, and a test shows the semaphore holds concurrent runs at its limit.

### D3. Video output is invalid except for the MP4 default

- `.webm` and `.ogg` video are encoded with `libx264` (`filespec.go:239-247`). Tested: FFmpeg exits with "Only VP8 or VP9 or AV1 video and Vorbis or Opus audio and WebVTT subtitles are supported for WebM". Ogg cannot hold H.264.
- The video branch adds no `-vf` scale and no `-b:v`, so `Width`, `Height`, and `Bitrate` change the cache key and nothing else.
- No `-pix_fmt yuv420p` is set, so a 10-bit or 4:4:4 source produces an H.264 profile that most browsers do not decode (moderate confidence).

Change: WebM uses `libvpx-vp9` or `libsvtav1` with `libopus`; Ogg video uses `libtheora` with `libvorbis`, or is removed from the supported list; every video output sets `-pix_fmt yuv420p`, scales with the same rules as images (see D6), and applies `-b:v` or `-crf`.

Done when a test encodes a short generated clip into each advertised video format and `ffprobe` reports the expected codecs and dimensions.

### D4. The extension fallback is lost

`ffmpegArguments` rewrites `filespec.Extension` to `.mp4` or `.mp3` for unknown types, through a pointer to the copy that `processArguments` received by value (`mediaserver_process.go:187`). The rewrite never reaches the cache path or the `Content-Type`. Emissary's default video list contains `ogv` (`model/attachmentRules.go:96`), so a `.ogv` request is stored as `cached.ogv` and served as `video/ogg` with `nosniff`, while the bytes are MP4. The same list contains `webp`, which encodes the whole video as an animated image on request.

Change: resolve the output format once, before the cache key is computed, in a function that returns a new `FileSpec` (for example `FileSpec.Normalize()`), and remove the in-place rewrite. Remove `ogv` and `webp` from Emissary's default video list; a video poster becomes a separate rendition in V1.

Done when the served `Content-Type`, the cache path, and `ffprobe`'s container name agree for every extension in every default list.

### D5. Metadata is not in the cache key

`view-attachment` writes metadata (title, artist, cover) into the processed file once (`build/step_ViewAttachment.go:150-176`). After the Stream is edited, the cached file keeps the old tags, and whichever metadata the first request carried is kept. `FileSpec.Cache` is read by nothing; the library's own AGENTS.md already records this, and Emissary assigns it in `build/step_ViewAttachment.go:114`, `model/attachmentRules.go:120`, and `service/streamArchive.go:338`.

Change:

- Add a stable hash of the sorted metadata, cover URL included, to the processed filename.
- Write metadata in a cheap remux pass (`-c copy`) over the cached rendition, so a metadata change does not re-encode the audio.
- Mark `FileSpec.Cache` `// Deprecated:` and remove Emissary's three assignments.

Done when editing a Stream's title changes the tags of the next downloaded file, and the second request for unchanged metadata is served from cache.

### D6. Images are stretched when width and height differ

The crop applies only when `Width == Height`. Otherwise `scale='min(W,iw)':'min(H,ih)'` forces both dimensions, so `?width=300&height=200` distorts a 4:3 photo.

Change: add a fit mode to `FileSpec`. `fit` scales within the box with `force_original_aspect_ratio=decrease`. `fill` crops to the box's ratio, then scales. Today's square crop becomes `fill` with equal sides. The fit mode is part of the cache key.

Done when a test resizes a 640x480 image to 300x200 in each mode and the output has the expected dimensions with no distortion.

### D7. Conditional requests are answered after the expensive work

- Every file gets the constant `ETag: IMMUTABLE` (`mediaserver_serve.go:174`).
- `view-attachment` short-circuits only on `If-None-Match: 1` (`build/step_ViewAttachment.go:42`), which never matches, so every revalidation of a cold file downloads or transcodes before `ServeContent` sends 304.
- `handler/attachment.go` (`:25`, `:73`, `:118`, `:170`) sends 304 before loading the record or checking permission, so a file that does not exist answers 304.

Change: MediaServer computes a strong ETag from the cache key (Attachment ID plus rendition arguments plus metadata hash) and answers `If-None-Match` before building anything. Emissary's handlers load the record and check permission, then let MediaServer answer the condition. The hand-written ETag checks in the handlers and in `view-attachment` are removed.

Done when a revalidation of a cold file answers 304 without touching storage, and a revalidation of a missing or forbidden file answers 404 or 403.

### D8. The working directory limits file count, not bytes

Ten thousand video renditions can fill `/tmp`. `Open` resets the TTL on every request, and `Delete` purges working copies only on the server that ran it.

Change: weight working-cache entries by file size with otter's `Builder.Cost` and configure a byte limit through `NewWorkingDirectory`. Keep the working directory for small files only; large files are served from storage by Range (E2). Emissary passes the byte limit from server configuration.

Done when a test writes files past the byte limit and the oldest are removed from disk.

### D9. FFmpeg's stderr is unbounded and stored whole

`ffmpeg.Run` buffers all of stderr and attaches it, with the full argument list including metadata, to the derp error that derp-mongo stores. With the default log level, a long video produces large progress output.

Change: pass `-hide_banner -loglevel error -nostats` on every call, cap the stderr buffer (for example at 8 KB, keeping the tail), and attach the argument list without metadata values.

Done when a failed run on a long input produces an error under the cap with no metadata values in it.

## Phase 2: Efficiency

Ranked by expected gain per cold request.

### E1. Write FFmpeg's output into the working directory

FFmpeg's temp output and the working directory are both on `os.TempDir()`. Rename the output into the working directory, then upload the processed copy from that file. This removes the second S3 GET and one full local copy from every cold request.

Done when a cold request with an S3 processed cache issues one GET and one PUT.

### E2. Serve large files from storage by Range

afero-s3's `File` implements `Seek` and `Read` through ranged GETs (`afero-s3@v0.5.1/s3_file.go:220-392`), so `http.ServeContent` can serve a processed file from S3 without downloading it whole. Use this for files above a size threshold, and keep working copies for small images, which are requested often and in full.

Done when a Range request for the middle of a large processed file transfers only that range from S3.

### E3. Give FFmpeg the original's path when originals are on local disk

When the originals filesystem is local, resolve the real path with `afero.BasePathFs.RealPath` and pass it to FFmpeg, skipping `writeTempFile`. The containment check that `WorkingDirectory.filename` applies to working names applies here too.

Done when a cold request with local originals writes no staged copy of the original.

### E4. Transform at upload time

Renditions marked `upload` in an Attachment's media rules (Phase 3) are made by queued tasks when the Attachment is stored (Phase 4). turbine claims each task in the database, so one server runs it, which `singleflight` cannot ensure. Images keep on-demand renditions for sizes that a rule allows at request time.

Done when a new upload's `upload` renditions exist in the processed cache before the first view, and two servers receiving the first view of a file run FFmpeg zero times.

### E5. Deduplicate processed writes across servers

Two servers can transcode the same cold file at the same time today. For on-demand renditions that remain after E4, claim the build with a Mongo lease document or an S3 conditional write (`If-None-Match: *`, [S3 conditional writes](https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-writes.html)). Per the root AGENTS.md, only the database or storage can arbitrate between servers.

Done when a test with two MediaServers sharing one processed cache and one lease store runs FFmpeg once for one cold rendition.

### E6. Set encoder quality explicitly

`mjpeg` and `webp` run with no quality setting. On a test image, `mjpeg` produced 16.9 KB without `-q:v` and 20.7 KB with `-q:v 3`, so the default is a lower quality. GIF output has no `palettegen`, which reduces colour quality. Set quality per format as `FileSpec` options with documented defaults, and use `palettegen`/`paletteuse` for GIF.

Done when each image format's output passes a visual-quality threshold (SSIM or similar) against the source in a test.

## Phase 3: Media rules

A media profile describes, in JSON, every rendition that Emissary makes from one kind of upload. A Template defines profiles, the upload steps name one, and MediaServer compiles each rendition's steps into an FFmpeg argument list. Profiles replace `model.AttachmentRules` (`Extensions`, `Width`, `Height`, `Bitrate`), the upload steps' `rules:` argument, and the `formats`, `widths`, `heights`, and `bitrates` arguments of `view-attachment`. Those arguments are public to external Templates, so they keep working by translation into an implicit profile (R4).

### R1. Grammar

A profile is a JSON object. Its `renditions` array is an ordered list, and the first rendition is the default. Each rendition has a list of steps, written like Emissary's action steps: an object with a `do:` name and its parameters.

```json
{
  "media": {
    "video": {
      "accept": ["video/*"],
      "renditions": [
        {
          "name": "poster",
          "when": "upload",
          "steps": [
            {"do": "frame", "at": "10%"},
            {"do": "scale", "width": 1280, "height": 1280, "fit": "fit"},
            {"do": "strip-metadata"},
            {"do": "encode", "format": "webp", "quality": 80}
          ]
        },
        {
          "name": "mp4",
          "when": "upload",
          "default": true,
          "fallback": "wait",
          "steps": [
            {"do": "scale", "height": 720, "fit": "fit"},
            {"do": "fps", "max": 30},
            {"do": "strip-metadata"},
            {"do": "encode", "format": "mp4", "video": "h264", "crf": 23, "preset": "medium", "audio": "aac", "audio-bitrate": 128}
          ]
        }
      ]
    },
    "photo": {
      "accept": ["image/*"],
      "renditions": [
        {
          "name": "image",
          "when": "request",
          "parameters": {"width": [320, 640, 1280, 1920], "format": ["webp", "avif", "jpeg"]},
          "steps": [
            {"do": "orient"},
            {"do": "scale", "width": "{{width}}", "fit": "fit"},
            {"do": "strip-metadata"},
            {"do": "encode", "format": "{{format}}", "quality": 80}
          ]
        }
      ]
    }
  }
}
```

Profile fields:

- `accept` lists the content types the profile applies to, matched against the type sniffed from the file's bytes, never against its name.
- `renditions` is the ordered list of renditions.

Rendition fields:

- `name` identifies the rendition in URLs and on the Attachment. Names are unique within a profile.
- `when` is `upload` (made by a queued task, Phase 4) or `request` (made on first request, as images are today).
- `default` marks the rendition served when a request names none. Without it, the first rendition is the default.
- `fallback` says what a request receives before an `upload` rendition is ready (Q3).
- `parameters`, for `request` renditions only, lists the values a request may choose. A step refers to one as `{{name}}`. A requested value snaps to the nearest allowed value at or above it, then is clamped to the source dimensions (D2). This placeholder is the only substitution the grammar has, and it accepts only values from the list.
- `steps` is the ordered list of actions.

### R2. Actions

The action list is closed. An unknown `do:` name is refused when the Template loads. Every parameter is a number, a boolean, or a value from a fixed list, with bounds checked at load. No parameter accepts free text, a filename, or a URL, except `metadata` values, which go to FFmpeg as single argv elements and never enter a filtergraph.

Input actions, compiled to options before `-i`:

| Action | Parameters | Compiles to |
|---|---|---|
| `trim` | `start`, `duration` (seconds, or percent of the probed duration) | `-ss`, `-t` |
| `frame` | `at` (seconds, or percent of the probed duration) | `-ss` before `-i`, and `-frames:v 1` on the output |

Video filters, compiled into one `-vf` chain in the order written:

| Action | Parameters | Compiles to |
|---|---|---|
| `orient` | none | rotation from EXIF orientation or the video display matrix (F2) |
| `crop` | `aspect` (`1:1`, `4:3`, `16:9`, `3:2`, `9:16`), `focal` (boolean: use the Attachment's focal point, F3) | `crop` with a computed expression |
| `scale` | `width`, `height` (1 to 8192), `fit` (`fit` or `fill`) | `scale` with `force_original_aspect_ratio=decrease`, or `crop` then `scale`; never upscales (D6) |
| `fps` | `max` (1 to 120) | `fps`, only when the probed rate is above `max` |
| `deinterlace` | none | `bwdif` |
| `palette` | `colors` (2 to 256) | `split`, `palettegen`, `paletteuse`, for GIF output |

Audio filters, compiled into one `-af` chain in the order written:

| Action | Parameters | Compiles to |
|---|---|---|
| `loudness` | `target` (LUFS, -70 to -5) | `loudnorm=I=` |
| `channels` | `count` (1 or 2) | `-ac` |
| `sample-rate` | `hz` (8000, 16000, 22050, 44100, 48000) | `-ar` |

Stream and metadata actions:

| Action | Parameters | Compiles to |
|---|---|---|
| `drop-audio` | none | `-an` |
| `drop-video` | none | `-vn` |
| `strip-metadata` | none | `-map_metadata -1` |
| `metadata` | a translate pipeline, as `view-attachment` takes today | one `-metadata key=value` element per field; part of the rendition hash (D5) |
| `cover` | `source` (`metadata` for the `cover` field, or `rendition` with a rendition name) | a second input written per container (F5); a remote cover goes through the SSRF-guarded client |

Output action, required once, as the last step:

| Action | Parameters | Compiles to |
|---|---|---|
| `encode` | `format` (`webp`, `avif`, `jpeg`, `png`, `gif`, `mp3`, `aac`, `m4a`, `opus`, `ogg`, `flac`, `mp4`, `webm`); `video` (`h264`, `vp9`, `av1`); `audio` (`aac`, `opus`, `vorbis`, `mp3`, `flac`); `crf`; `preset` (`veryfast`, `fast`, `medium`, `slow`); `bitrate`; `audio-bitrate`; `quality` (1 to 100) | encoder, codec options, container, `-pix_fmt yuv420p` for video, `+faststart` for MP4 and M4A |
| `hls` | `segment-seconds` (2 to 10), `ladder` (rendition names) | fMP4 HLS output (V4) |

### R3. Compilation

- MediaServer compiles a rendition into an argv list in Go. Filter text comes only from the compiler, and every value in it is a number or a fixed word, so no filtergraph escaping is needed and no rule can name a filter. The filters that open files (`movie`, `amovie`, `subtitles`, `ass`, `drawtext`, `sendcmd`, `lut3d`) are not in the compiler, and a test asserts that no rule produces them.
- Every command starts with `-hide_banner -loglevel error -nostats -nostdin`, `-protocol_whitelist file`, and the `-format_whitelist` from D1.
- Steps of each kind keep the order written. A step written out of its kind's place (an input action after a filter, anything after `encode`) is refused at load, never reordered.
- A codec that the container cannot hold (H.264 in WebM, for example) is refused at load (D3).
- Actions that depend on the source, such as `frame` with a percent and `fps`, read the probe stored on the Attachment (F1). A rendition that needs a probe value the Attachment lacks fails its task, with no FFmpeg run.
- The compiler fills defaults and sorts keys to make a canonical form, and hashes it. The hash identifies the rendition: the processed file is `<attachmentID>/<name>_<hash>.<ext>`. Changing a rule changes the hash, so stale renditions are never served as current ones.
- The grammar's types, JSON parsing, validation, and compiler live in a new `mediaserver/rules` package with no Emissary imports. MediaServer gains `Transcode(ctx, original, rendition, probe, output)`, which needs no HTTP request.

Done when golden tests cover the argv of every action, and a fuzz test of the parser and compiler never produces an argv element that begins with `-` from a parameter value, or a filter outside the compiler's list.

### R4. Where profiles live

- A Template declares profiles in a top-level `media` object, keyed by name. `upload-attachments` and `edit-attachments` take `media: "<name>"`. A Template's profiles are validated when it loads, as `includeCycles` is checked today.
- The server ships default profiles for images, audio, and video (V1). A step that names no profile uses the default for the sniffed type. A Template can replace a default by declaring a profile with the same name.
- The Mastodon media upload uses the defaults, because no Template applies there.
- On upload, the service stores the compiled profile on the Attachment (`Attachment.Media`), with each rendition's hash. Queued tasks and requests read the Attachment's copy, never the Template, so a later Template edit does not change what stored renditions mean. A Template edit reaches existing Attachments only through the backfill in Q7.
- An Attachment saved before this project has no `Media`. It is read through a translation of its `AttachmentRules` into an implicit `request` profile, so no upgrade slot is needed. The upload steps' `rules:` argument and `view-attachment`'s size and format arguments translate the same way.

Done when a Template with an invalid profile fails to load with the profile and rendition named, and an Attachment from before this project serves the same renditions as before.

### R5. Serving by rendition

- A request names a rendition with `?rendition=<name>`. Without one, the first rendition whose format matches the request's extension is served, then the default rendition, so existing URLs keep working.
- `Content-Type` comes from the rendition's `encode` format, and `setAttachmentHeaders` keeps its inline rule.
- A builder method returns an Attachment's ready renditions as data (URL, content type, width, height), in profile order, for a Template to write `<video>` or `<picture>` markup with `<source>` elements and a poster. It returns data rather than `template.HTML`, because the root AGENTS.md treats an HTML-returning helper as a trust boundary.

Done when a Template renders a video with a poster and two sources from the builder method alone.

## Phase 4: Queued transcoding

Renditions marked `upload` are made by turbine tasks. This phase depends on D1, D9, R3, and F1.

### Q1. Task

- A new task, `TranscodeAttachment`, in `consumer`, with arguments `hostname`, `attachmentId`, `rendition`, and `hash`. These are IDs, as the root AGENTS.md requires of queue arguments; `TaskDeleteAttachmentFiles` uses the same shape.
- The Attachment service publishes one task per `upload` rendition with `postcommit.Publish` when it stores a new Attachment, so a rolled-back upload queues nothing.
- Each task carries `queue.WithSignature("TranscodeAttachment:<attachmentId>:<rendition>:<hash>")`, so repeated publishes do not queue a rendition twice.
- Tasks are stored, not run on the publishing server: their priority is above `WithRunImmediatePriority(32)` (`server/factory_core.go:1080`). A poster runs at a higher priority than video encodes.
- One task makes one rendition. Separate tasks retry separately, keep each lock short, and let the poster finish in seconds. One FFmpeg run producing all renditions would save one decode per extra rendition, estimated at under a fifth of encode time for H.264 (low confidence); revisit after V6 measures it.

Done when uploading a video stores one task per `upload` rendition, and a rolled-back upload stores none.

### Q2. Rendition state on the Attachment

- `Attachment.Renditions` records, for each rendition: name, hash, state (`PENDING`, `WORKING`, `READY`, `FAILED`), size, width, height, duration, and the date of the last state change.
- `Attachment.Status` keeps its present meaning: whether the original is stored.
- The task marks its rendition `READY` only while the Attachment still exists and still holds the same hash. That write depends on the stored value at write time, which is the case the service AGENTS.md allows for a named function in `queries`, with a comment at the call.

Done when a test deletes an Attachment or changes its rules during a transcode, and the finished task writes no state and removes its output.

### Q3. Requests before a rendition is ready

Each `upload` rendition has a `fallback`:

- `wait` answers 503 with `Retry-After` and `Cache-Control: no-store`, through the existing `serveUnstoredAttachment` path.
- `rendition:<name>` serves another ready rendition, such as the poster while the video encodes.
- `original` serves the original's bytes, only when `CanServeInline` allows it, and otherwise as a download.

The default video profile uses `wait` for `mp4`, so a page shows the poster through R5 and the player appears when the video is ready.

Done when each fallback answers as described for a rendition in each state.

### Q4. Lock renewal (turbine)

turbine locks a claimed task for 8 minutes (`queue_mongo.New(db, 16, 8)` in `server/factory_core.go:1086`), and v0.16.0 has no way to extend a lock. A video transcode can run longer, and another server would then claim the task and run it again.

Change, in `benpate/turbine`: a running task can renew its own lock through its context, with a conditional update on the task ID and the claim it holds. `TranscodeAttachment` renews every minute while FFmpeg runs and stops FFmpeg if a renewal fails, because another server then holds the task.

A per-task timeout option would be a smaller change, but a crashed server would then hold the task for that whole timeout before another server retried it. Renewal recovers within one lock period.

Done when a test task that runs for three lock periods is not claimed by a second consumer, and a task whose server stops is claimed within one lock period.

### Q5. Worker capacity (turbine)

Every live server consumes every task type from one pool of 16 workers (`queue.New` defaults in turbine). Long transcodes would hold workers that federation delivery and email need.

Change, in `benpate/turbine`:

- A per-task-type concurrency limit (for example `queue.WithTaskLimit("TranscodeAttachment", 2)`).
- A consumer filter applied when a server claims tasks, so a server claims only task types it is configured to run. The filter belongs in the claim query, so a server never takes a task it will not run.

Change, in Emissary: a server setting names whether the server runs transcode tasks, so an operator can put transcoding on servers set aside for it. FFmpeg's own `-threads` and the D2 semaphore apply inside each task.

Done when a server configured without transcoding never claims a `TranscodeAttachment` task, and a server with a limit of 2 runs no more than 2 at once.

### Q6. Retries and failure

- turbine retries up to 8 times with exponential backoff, about 4.25 hours in all. Input that FFmpeg cannot decode never succeeds, so the task returns `queue.Failure` for it, and `queue.Error` only for storage and timeout errors.
- A failed rendition is marked `FAILED`, the original stays, and the uploader is notified.
- Errors attach the IDs from the task arguments and the capped stderr from D9, nothing else.

Done when an undecodable upload fails once with no retries, and a storage outage retries.

### Q7. Lifecycle

- Deleting an Attachment already queues `TaskDeleteAttachmentFiles`, which removes the whole processed folder (`ms.processed.RemoveAll(attachmentID)`), renditions included. A transcode that finishes after the delete writes no state (Q2) and removes its output.
- A changed profile reaches existing Attachments through a backfill task that walks them in batches of 100 by `_id` at a low priority, as the search index rebuild does. It stores the new compiled profile on each Attachment and queues its new renditions. A rendition with an old hash is removed after its replacement is `READY`, so a page never loses its video during the change.
- A rendition whose ready state changes the federated attachment (V5) needs an ascache purge, per the root AGENTS.md.
- When a rendition becomes `READY`, a realtime event lets an open edit page show it.

Done when a profile change replaces every rendition of a test set with no request answering 404 during the change.

### Q8. Tests

- Two servers sharing one database and one processed cache run FFmpeg once per rendition.
- A task that outlasts the lock is not run twice (Q4).
- Delete during a transcode leaves no files (Q2, Q7).
- A profile change requeues and then cleans up (Q7).
- All tests that need MongoDB call `mongotest.Require` or `mongotest.RequireReplicaSet` first, per the root AGENTS.md.

## Phase 5: Image and audio features

Ranked by value to Emissary.

### F1. Probe on ingest

Run `ffprobe` when an Attachment is stored and record width, height, duration, codecs, rotation, and audio presence on the Attachment. D2's clamping, the `aspect-ratio` that templates already read, and the ActivityPub properties in V5 all use these values.

Done when every newly stored image, audio, and video Attachment has its dimensions and, where it applies, duration.

### F2. Strip image metadata and apply orientation

Pass `-map_metadata -1` for image output and apply EXIF orientation before scaling. Whether FFmpeg 6.1 carries EXIF GPS into WebP or JPEG output today is untested.

Done when a test JPEG with GPS EXIF and an orientation flag produces output with no EXIF and correct orientation.

### F3. AVIF output and focal-point crops

Add AVIF output (`libsvtav1` and `libaom-av1` are present in FFmpeg 6.1 builds). Add a focal point to the Attachment, used by `fill` crops and published as Mastodon's `focalPoint`.

Done when `.avif` is in the default image list and a `fill` crop centres on a stored focal point.

### F4. AAC encoder fallback and correct audio flags

Use the native `aac` encoder when `libfdk_aac` is missing. Ubuntu's FFmpeg lacks `libfdk_aac`. Remove `-movflags +faststart` from ADTS, Ogg, and Opus output, where FFmpeg ignores it.

Done when `.aac` and `.m4a` output works on an FFmpeg build without `libfdk_aac`.

### F5. Cover art per container

`-map 1:v -c:v copy` for cover art is untested for Ogg and Opus output. Write cover art in the form each container supports (attached picture for MP3 and M4A, `METADATA_BLOCK_PICTURE` for Ogg and Opus, `PICTURE` for FLAC), or skip it where none exists.

Done when a test writes cover art into each audio format and `ffprobe` reports it.

## Phase 6: Video

Video uses upload-time processing (E4) through the queue (Phase 4), renditions defined by media rules (Phase 3), and Range serving from storage (E2). On-demand transcoding in the request path cannot serve video: the request times out after 5 minutes, builds are joined per server only, and each server downloads the full file.

### V1. Default video profile

Emissary ships a default media profile for video (R4), queued at upload (Phase 4):

1. Probe the upload (F1).
2. A `poster` rendition: one frame at 10% of the duration, scaled to fit 1280 pixels, encoded as WebP. It is queued first, at a higher priority, so a page can show it while the video encodes.
3. A `mp4` rendition: H.264 and AAC with `-pix_fmt yuv420p`, an explicit preset and CRF, `+faststart`, and height capped at 720 pixels and at the source height.

The Attachment's `mp4` rendition is its default. Until it is ready, the rendition's fallback answers (Q3).

Done when an uploaded video plays in Firefox, Chrome, and Safari from its `mp4` rendition, and its poster loads as an image.

### V2. Serving

Serve video renditions by Range from the processed cache (E2) with the strong ETag from D7. Progressive MP4 with Range covers short social clips at a fraction of HLS's complexity (moderate confidence that it covers most current use).

Done when seeking within a served video issues ranged reads and no full download.

### V3. Second rendition

Add a VP9 or AV1 rendition in WebM (D3 fixes the codecs), offered through `<source>` elements before the MP4.

Done when a browser that supports the WebM rendition chooses it and the others fall back to MP4.

### V4. HLS for long videos and adaptive bitrate

Add fMP4 HLS output (`-f hls -hls_segment_type fmp4 -hls_playlist_type vod`) with a bitrate ladder. This needs directory-shaped output in the processed cache, routes for the playlist and segments, and hls.js in TypeScript for browsers other than Safari. Reference: [FFmpeg HLS muxer](https://ffmpeg.org/ffmpeg-formats.html#hls-2).

Done when a long video plays through HLS with rendition switching, and `-format_whitelist` from D1 still refuses HLS input.

### V5. Federation

Publish `mediaType`, `width`, `height`, `duration`, `icon` (the poster), and `blurhash` on each attachment, following Mastodon's Document ([Mastodon ActivityPub spec](https://docs.joinmastodon.org/spec/activitypub/)). `model.Attachment.JSONLD` already has TODOs for blurhash, focal point, and icon. After any repair to media that has already federated, purge `tools/ascache` by the defect's shape, per the root AGENTS.md.

Done when a video post from Emissary displays with its poster and duration on Mastodon.

### V6. Resource limits

Bound transcoding with the weighted working cache (D8), the FFmpeg semaphore (D2), and `-threads`. Run the ingest task at a lower queue priority than interactive tasks.

Done when a batch of video uploads does not raise interactive request latency above an agreed limit.

## Order of work

1. D1, D2, D9: refuse untrusted input and bound the work, before any feature adds load.
2. D3, D4, D5, D6, D7: make every advertised rendition correct and cacheable.
3. E1, E2, E3, D8: reduce storage and disk traffic.
4. R1, R2, R3: the `mediaserver/rules` package, with the implicit profile from R4 so existing Attachments keep serving.
5. F1, R4, R5: probe on ingest, profiles in Templates, serving by rendition.
6. Q4, Q5 in turbine, then Q1, Q2, Q3, Q6, Q7, E4, E5: queued transcoding.
7. V1, V2, V5, V6: ship progressive MP4 video.
8. E6, F2, F3, F4, F5, V3: quality and format work.
9. V4: HLS.

## Open decisions

- Serving from storage by presigned-URL redirect instead of proxying Range reads (E2) would be faster, but it is an off-site redirect. The root AGENTS.md closes that list and requires Ben's say-so for a fifth entry, under a dot-prefixed path.
- The fixed size set in D2: which widths, and whether a Template may extend it.
- Whether Ogg video stays supported (D3) or is removed.
- The size threshold between working-copy serving and Range serving (D8, E2).
- The video encoding ladder for V1, V3, and V4.
- Whether default profiles are defined in Go inside `mediaserver/rules`, which needs a release to change, or in an embedded file loaded with the Templates, which reloads with them (R4).
- Whether a Template may set `fallback: original` for video, which sends an unconverted file to browsers that may not play it (Q3).
- The server setting that names which servers run transcode tasks (Q5): one flag, or a list of task types.
- Whether the uploader is notified of a failed rendition through Notifications, email, or the edit page only (Q6).

## Unverified assumptions

- Whether `linuxserver/ffmpeg` ships `libfdk_aac` (low confidence). If it does not, all `.aac` and `.m4a` output fails today.
- Whether FFmpeg 6.1 carries EXIF GPS into image output, and whether it applies EXIF orientation (unknown).
- The name of otter v1's cost API (moderate confidence that it is `Builder.Cost`).
- How browsers handle MP4 bytes served as `video/ogg` with `nosniff` (moderate confidence that playback fails).
- turbine v0.16.0 has no lock renewal: a search of its source found none (moderate confidence).
- The share of H.264 encode time spent decoding, which decides between one task per rendition and one run for all renditions (Q1, low confidence).
- D1 was tested on FFmpeg 6.1 only. Production runs the version that `linuxserver/ffmpeg` ships, probably 7.x (moderate confidence that it behaves the same).
