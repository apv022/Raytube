# RayTube

RayTube is a Sol-native, creator-owned video platform. You own your channel's key, serve videos
and livestreams from your own node, choose who mirrors you, and anyone can watch from a link with
no account, no Sol install and no contact request. It aims to compete with
[PeerTube](https://docs.joinpeertube.org/) on what people can do, not to copy its stack: one Go
binary, embedded vanilla HTML/CSS/JS, FFmpeg for media and mediamtx for live ingest.

Status: early but working. The publish, play and mirror slice, livestreams with chat, and the
studio work end to end and are tested in a real browser (see [Tested](#tested)). [Linux v0.1.0](https://github.com/apv022/Raytube/releases/tag/v0.1.0) is available. Parity work is staged in [TASKS.md](TASKS.md).

Open RayTube from the Sol launcher to land on Watch. Follow Sol Mobile’s pin flow to open it directly from the Android home screen without a separate APK. Studio is a separate page on the private app; guest watch links still open on the opt-in public listener without Sol or an account.

## Update the standalone CLI

On versions with this command, run `raytube update --check` to check the latest stable build without replacing anything, then `raytube update` to replace only the personal executable in `~/.local/bin`. Requires Linux and a recent authenticated GitHub CLI with attestation support. The release bundle must match the official RayTube workflow and release commit.

The previous executable stays beside it as `raytube.previous`. Restart running CLI sessions deliberately. This leaves Sol app data, other devices and running services alone. For the Sol-managed bundle use the original verified bundle installer or `sol do sol.apps.update --id raytube` if listed by `sol do sol.apps.updates`. Source and package installs should use their original build or package manager. Older versions need the verified distribution path for the first upgrade.

## Managed Studio on a paired Linux computer

Use this path for an existing standalone library. It runs under Sol’s background app
supervisor. The normal RayTube app still opens Watch. The **RayTube Studio** tile on
the selected paired computer goes straight to the private editor.

Use two Linux machines already paired as devices of the same Sol identity. Tested with
Sol v0.3.10. Build this checkout with `make build` on each machine and use `./raytube`
below. Run as the Sol owner, with `sol` on PATH. Set `SOL_DIR` for a nondefault Sol
profile. Keep FFmpeg and ffprobe on the host daemon’s PATH.

1. On the host, stop the foreground `raytube serve` process first. Back up the existing
   data directory and use the same directory that contains `state.json`. This build
   locks the directory against a second writer. Older builds do not take the lock.
   Keep data outside Sol’s replaceable app bundles.
2. Run `sol do sol.devices.list --json` to find paired device names. Use an exact
   device ID if names collide. For a host named StudioHost and a paired device named
   Laptop, run these commands on **StudioHost**, substituting your data path.

   ```sh
   ./raytube service install --data "$HOME/raytube-data" --allow Laptop
   ./raytube service status
   ```

3. On **Laptop**, run `./raytube service install --host StudioHost`. Open Sol Home and
   click **RayTube Studio**. No Studio password, IP address, hostname entry or port
   share is needed. If the host is offline or the device is no longer allowed, the
   tile reports that Studio is unavailable.

Use `./raytube service start` to bring Sol and its installed apps back up.
`./raytube service restart` restarts RayTube alone via Sol’s local admin API.
`./raytube service status` checks the host process and a read-only channel call.
Append `--launcher` to those three commands on Laptop to manage the launcher.
Launcher status checks the local process. Open the tile to check end-to-end access.

Install replaces that Sol app’s bundle, leaves the library in place and starts the app.
Run the same install commands after rebuilding. A generic bundle replacement does not
carry the managed data path or device selection. To disable the paired shortcut on
the host, repeat the host install with the same data directory and omit `--allow`.
Sol settings for the original library, including any previously enabled public listener,
remain in effect. These commands create no service directory entry or public share.
Do not forward the old Studio port or publish a token URL.

Sol starts detached from the terminal. Sites that kill all user processes at logout
need to keep Sol running through their existing persistent service manager. This
installer does not change machine login policy or enable boot startup.

### Private launch contract

The host app ID is `raytube`. Its private routes include Watch at `/` and Studio at
`/studio`. The optional `raytube-studio` launcher uses the Sol SDK’s `dial` scope to
reach only the configured host device, app and `/studio-stream-v1` path. Sol supplies
the authenticated session. The host requires a same-owner non-agent caller matching
the configured device ID. Only allow a trusted device and trusted software on it.
Sol identifies the calling device, not which dial-capable app on it made the request.
Each stream carries one HTTP request. Cookies, authorization and inner caller headers
are stripped. Studio uses the owner-only `/api/studio-action/` route because Sol
reserves `/_sol/` for its bridge. The guest listener has neither route.

Sol owns naming, browser authentication and device routing. There is no dependency
on a specific Solnet hostname format. No raw TCP Studio listener is needed in managed
mode. The app-specific restart uses Sol’s admin token only inside the local CLI
over its Unix socket. It never sends that credential to the launcher.

Run `RAYTUBE_TEST_SOL=1 go test -count=1 -v ./cmd/browsertest -run TestPairedStudio`
with Sol and Chromium available to repeat the two-node test in disposable profiles.

## Desktop installation

RayTube desktop bundles target Linux on amd64 or arm64. Install and start Sol first.
FFmpeg and ffprobe are required for video uploads; optional mediamtx v1.22.1 is needed
for livestream ingestion. RayTube does not install these programs in the background.

For a new profile, download and review the installer. Use an authenticated GitHub CLI with
`gh attestation verify --bundle` and `--source-digest` support (tested with v2.108.0).

```sh
curl -fsSLO https://raw.githubusercontent.com/apv022/Raytube/master/install.sh && sh install.sh
```

The installer checks the published bundle's GitHub build provenance before extracting or
executing it. It registers RayTube with the running Sol app host and installs the
`raytube` command in `~/.local/bin`, without sudo or changes to shell startup files.
The installer verifies the published Sigstore bundle against the official workflow and the
commit behind the release tag. For an existing managed library, use the service install
commands above to preserve the library path and device selection.

Named viewer playlists stay in this browser by default. **Export public videos** makes a JSON file of
only stable public video references already verified by this viewer's catalogs; it is not a backup of
private or unlisted links. Names, titles and endpoints are not exported. Import checks references
against the receiving viewer's catalogs and saves a newly named local list.

## Screenshots

The website is [apv022.github.io/Raytube](https://apv022.github.io/Raytube/), built from
[`site/`](site/) with [muhssg](https://github.com/apv022/muhssg). Every clip is original test
footage made with FFmpeg. The public pages are dark; the studio follows your light or dark
setting.

<p><img src="site/assets/screens/watch.jpg" alt="The watch page playing a test clip"></p>
<p><img src="site/assets/screens/live.jpg" alt="A livestream with chat" width="49%">
<picture><source media="(prefers-color-scheme: dark)" srcset="site/assets/screens/studio-videos-dark.png"><img src="site/assets/screens/studio-videos.png" alt="The studio video list" width="49%"></picture></p>
<p><img src="site/assets/screens/phone-watch.jpg" alt="The watch page on a phone" width="24%">
<img src="site/assets/screens/phone-live.jpg" alt="Live with chat on a phone" width="24%">
<picture><source media="(prefers-color-scheme: dark)" srcset="site/assets/screens/phone-studio-dark.png"><img src="site/assets/screens/phone-studio.png" alt="The studio on a phone" width="24%"></picture></p>

More: [home](site/assets/screens/home.jpg), [channel](site/assets/screens/channel.jpg),
[upload](site/assets/screens/studio-upload.png), [control room](site/assets/screens/studio-live.png),
[node and settings](site/assets/screens/studio-node.png).

## Try it: one command

```sh
make demo          # same as: go run ./cmd/raytube demo
```

This needs Go 1.27+, FFmpeg, and for the livestream part mediamtx v1.22.1 (on PATH or in
`RAYTUBE_MEDIAMTX`). It starts two nodes on loopback with throwaway data, generates an original
test clip (FFmpeg's colour pattern and a tone, with captions), publishes it on the origin, has the
second node follow and mirror the channel, lists the mirror in the channel's signed catalog, and
starts a livestream with chat, fed by FFmpeg over RTMP the same way OBS would. It prints:

- watch links on the origin and on the mirror, the channel page and search
- the live page with chat, and the RTMP server and stream key
- studio links for both nodes (with a token: for your own devices only)

`--stop-origin-after 2m` closes the origin's public listener mid-demo so you can watch the player
move to the mirror. `--keep DIR` keeps the data, `--no-live` skips the stream, and
`--base-port N` picks the ports (default 8080).

## What works

**Creators (studio).** Make channels (handle unique per node; key and ID stable for life). Upload
with progress, title, description, visibility (public, unlisted, private) and scheduled
publishing. Choose **Cancel upload** while the file is sending to stop the transfer and keep
the form for retry. The node discards incomplete bodies. Once the transfer finishes, check Videos
before retrying. Cancellation cannot undo a queued transcode. In **Videos → Edit**, add WebVTT
or SRT captions and a custom thumbnail. Workers validate the upload, probe
it, and transcode it in a sandbox into an adaptive HLS ladder (1080p, 720p, 480p, 360p, 240p,
never above the source; three rungs by default), a progressive MP4 for old browsers, and a
thumbnail. Nothing is announced until it plays. Jobs are saved and resume after a restart. Delete
withdraws a video from the signed catalog, and mirrors drop their copies. Export a channel (with
its key) and import it on another node: same channel ID, higher catalog sequence, so followers
keep following.

**Viewers (public pages).** Home, channel, search, watch and live pages. hls.js (vendored, light
build) with adaptive bitrate, native HLS on Safari and iOS, MP4 as the last fallback. Seeking
loads only the segments it needs; the MP4 supports Range. Captions are real `<track>` elements.
If the node serving a video stops answering, the player switches to the next endpoint in the
channel's signed catalog and resumes where it was. No cookies on public pages and no third-party
requests.

**Federation.** Each channel publishes an Ed25519-signed catalog (`/c/{id}/catalog.json`) with a
sequence number, endpoints, per-video manifest digests and withdrawals. Followers verify every
revision, refuse replays and forks, and verify every mirrored file against the signed digests
before serving it. Mirroring is opt-in per followed channel, with a space cap. Index peers and
serving an index are opt-in. ActivityPub is not implemented (a gateway is a later option).

**Livestreams.** The operator turns on ingest (off by default); RayTube runs mediamtx on loopback,
and mediamtx asks RayTube to authenticate every publisher. Creators schedule a stream, get an
RTMP server and a stream key shown once, rotate or revoke the key, see health (bitrate, tracks,
viewers, reconnects) and a preview in the control room, and end the stream. Viewers see
scheduled, live, reconnecting and ended states; a publisher that drops has 90 seconds to come
back before the stream ends. Opt-in replays are recorded and published as a normal video, and the
live page links to the replay once it is ready.

**Live chat.** One room per stream, readable by anyone. Writing needs a chat name on that node
(no account; a small proof of work in the browser slows scripts down) or, where the operator
allows it, guest mode. Modes: off, read-only, registered, approved-only, guest. Slow mode,
bounded history, retention, reconnect with resume. Delete, mute, ban and approve exist as actions
for the creator and the moderators they name; moderation is deliberately basic.

**Operators.** Node status shows storage used and free, quotas, media jobs, the public listener,
live ingest, FFmpeg and sandbox checks, and egress per minute for the last hour. Settings cover
node and channel quotas, largest upload, transcode threads and time limit, renditions, mirror
space, index peers, guest chat and live ingest.

## How it is split

| Surface | Where | Who |
|---|---|---|
| Studio and actions | the Sol app UI, or a loopback port with a token when run on its own | you, your devices, and chat moderators you name (moderation actions only) |
| Public listener | a separate, opt-in, read-only loopback port | anyone, through Sol's onion publisher or an HTTPS proxy you run |
| Live ingest | mediamtx's RTMP port, off until the operator turns it on | OBS (or any RTMP encoder) with a valid stream key |

The public listener serves only published media, signed catalogs, the viewer pages and open chat
rooms. It has no upload, studio, admin or private-video routes. Your Sol profile and key are never
published; your public identity is the channel key plus RayTube handles.

## Running it

**Under Sol.** RayTube is a Sol app (`app.json`, binary `raytube`). Install it like any Sol app
and open Watch at the app root or Studio at `/studio`. Every studio action is also a Sol action:

```sh
sol do raytube.status
sol do raytube.public.onion   # asks Sol to publish the public listener as an onion service
```

`raytube.public.onion` needs the public listener on (Node and settings). Sol asks you to approve
it in its Inbox; run it again afterwards and RayTube stores the `.onion` address as its public
address.

**On its own.** `raytube serve --data DIR [--studio 127.0.0.1:8090] [--public 127.0.0.1:8080]`
prints the loopback address only. Standalone authentication still uses `DIR/studio.token` (0600).
The CLI calls the same actions: `raytube do raytube.videos --data DIR`. `raytube check` reports
the external tools. Point Tor, or an HTTPS proxy you run, at the public port to share it, and set
the public address in Node and settings so catalogs and follow links carry it. For `.onion` peers
set `--socks socks5h://127.0.0.1:9050` (or `RAYTUBE_SOCKS`).

**OBS.** Service: Custom. Server and stream key: as shown once in the control room. Set the
keyframe interval to 2 s, because segments follow keyframes.

## External tools

| Tool | Needed for | License | Notes |
|---|---|---|---|
| FFmpeg and ffprobe | all media jobs | LGPL or GPL, depending on the build | tested with a GPL 6.1.1 build with libx264; run as a separate program, argv only, never through a shell; `RAYTUBE_FFMPEG` and `RAYTUBE_FFPROBE` override the paths |
| mediamtx v1.22.1 | livestreams only | MIT | [release v1.22.1](https://github.com/bluenviron/mediamtx/releases/tag/v1.22.1); linux/amd64 release archive SHA-256 `654fefeaefacec7af6b439ab918cddef24189111a50a6df23ee29aa0c0c31d13`, extracted binary SHA-256 `dba1aa55962ef70e9bfbed3d4c51cdb2121a289482461a098df48ee1fdc90acf`; `RAYTUBE_MEDIAMTX` if it isn't on PATH |
| hls.js 1.7.5 (light) | playback in browsers without native HLS | Apache-2.0 | vendored in `web/`, license alongside |
| Chromium | `make browsertest` only | BSD | `RAYTUBE_BROWSER` |

Media workers use a separate Linux network namespace when available. Check `make check` for
`sandbox: netns` before processing untrusted media. The runner also sets CPU, memory,
file-size and wall-time limits, with threads capped by settings. Uploads are probed before any
transcode and must contain a real video stream.

## Bandwidth: plan by concurrent viewers

Followers cost almost nothing. People watching at the same moment cost upload bandwidth, because
each one pulls roughly the rendition's rate (video, audio and container overhead):

| Rendition | Per viewer | 5 viewers | 20 viewers | 100 viewers |
|---|---|---|---|---|
| 1080p | 5.6 Mb/s | 28 Mb/s | 112 Mb/s | 560 Mb/s |
| 720p | 3.2 Mb/s | 16 Mb/s | 64 Mb/s | 320 Mb/s |
| 480p | 1.7 Mb/s | 8.5 Mb/s | 34 Mb/s | 170 Mb/s |
| 360p | 1.0 Mb/s | 5 Mb/s | 20 Mb/s | 100 Mb/s |

Players step down to a lower rendition when the node's upload is full, so a 20 Mb/s home uplink
serves about 6 people at 720p or 20 at 360p. Mirrors split video viewers between nodes (each
player starts on the first endpoint that answers and moves on failure; load is not balanced yet).
Livestreams are served only by the origin. The player buffers at most 30 to 60 s ahead, so people
who leave early waste little. Tor adds latency and its throughput varies by circuit; that was not
measured here.

## Tested

`make test` runs the Go tests and `make browsertest` drives real Chromium in desktop and phone
viewports against the same two-node demo. Earlier baseline measurements (4
cores, everything on loopback):

| Check | Result |
|---|---|
| Desktop: play the origin's watch page, 3 renditions, captions load, MP4 Range 206, seek to 75% | plays in 1.1 to 1.3 s, seek 0.6 s |
| Phone viewport (390x844, touch): play and seek the mirror's copy, no sideways scrolling | plays in 1.1 s, seek 0.6 s |
| Search on the mirror and the origin's channel page show the signed catalog | pass |
| Studio: upload an 8 s clip through the form; it becomes ready and plays on the public page; control room preview plays; a new stream shows its key; node page; phone layout; the public port refuses studio calls and the studio refuses requests without the token | ready 4.5 to 6.5 s after upload |
| Live page plays the stream | first frame 0.2 s after the page loads |
| Live latency (2 s segments) | about 6.0 s behind the live edge (5.1 to 6.2), 6.4 to 6.5 s behind the server's ingest clock; the encoder's own delay is not included |
| Live media resources: mediamtx and the FFmpeg standing in for OBS, 720p at about 3 Mb/s, one viewer | mediamtx 1.7 to 1.8% of a core and 60 to 66 MB; FFmpeg 1.1 to 1.2% and 50 MB |
| Chat: two browsers (desktop and phone, separate names) register, post and see each other; slow mode refuses a second message within 2 s; the phone layout puts chat under the player | first post 0.6 to 1.5 s including proof of work |
| Publisher drops and comes back | viewers see "reconnecting" 1.6 to 2.0 s after the drop, "live" 3.0 s after the encoder returns, and video again 5.2 s after it returns |
| Stream ends; replay is published and plays | replay ready 25 to 45 s after the end |
| Origin's public listener closes mid-playback; the player seeks past its buffer | moves to the verified mirror and plays in 3.4 s |

Transcoding (FFmpeg veryfast, 2 threads): a 10 s 720p clip in 7 s, 40 s in 27 s, 60 s in 38 s.
A mirror verified and served its copy within about 1 s of following.

The Go tests cover: unfinished videos are not announced or served; public, unlisted and private
isolation in the catalog, media, API and search; Range; path traversal refused; the public
listener refuses uploads and actions; scheduled publishing; a job interrupted by a restart
finishes; upload limits leave no files behind; two-node mirroring with byte-identical copies;
withdrawal reaching the mirror; the mirror serving with the origin down; export and import keeping
the channel ID with a higher sequence; catalog signing with tamper and replay rejection; the
network isolation where Linux namespaces are available; FFmpeg time limits; caption conversion; and a handler for every
declared Sol action.

A separate loopback check used Debian OBS Studio 30.2.3 under Xvfb with a generated 640×360
colour source, software x264 and a two-second keyframe interval. MediaMTX v1.22.1 accepted the
custom RTMP stream. FFmpeg decoded the public HLS feed and the resulting replay. Revoking the
credential disconnected OBS and its automatic reconnect received HTTP 401. The browser suite
uses FFmpeg for repeatable publisher drops and tests chat with two browser tabs.

**Not tested:** real Tor and onion publishing through a running Sol (Tor isn't installed here);
real phones, and Safari or iOS (the phone checks are Chromium with phone emulation); many concurrent viewers or a load benchmark; nodes
on Windows or macOS; long-running nodes and large files.

## Development

```sh
make check         # FFmpeg, ffprobe and sandbox checks
make test          # go vet and go test ./...
make browsertest   # needs RAYTUBE_BROWSER and RAYTUBE_MEDIAMTX
make build         # ./raytube
```

See [AGENTS.md](AGENTS.md) for the rules this repo follows and a map of the code.

## License

RayTube is licensed under the [GNU Affero General Public License v3.0](LICENSE)
(AGPL-3.0). hls.js in `web/` keeps its [Apache-2.0 license](web/hls.js-LICENSE).
