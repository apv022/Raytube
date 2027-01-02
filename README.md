# RayTube

RayTube is a Sol-native, creator-owned video platform. You own your channel's key, serve videos
and livestreams from your own node, choose who mirrors you, and anyone can watch from a link with
no account, no Sol install and no contact request. It aims to compete with
[PeerTube](https://docs.joinpeertube.org/) on what people can do, not to copy its stack: one Go
binary, embedded vanilla HTML/CSS/JS, FFmpeg for media and mediamtx for live ingest.

Status: early but working. Publishing, playing, mirroring, livestreams with chat, comments, playlists and moderation work
end to end and are tested in a real browser (see [Tested](#tested)). [docs/PARITY.md](docs/PARITY.md) compares it with
PeerTube and YouTube, row by row, and ranks what is missing. Linux packages
are on the [releases page](https://github.com/apv022/Raytube/releases). The latest published Linux package is [0.1.1](https://github.com/apv022/Raytube/releases/tag/v0.1.1). The feature overview describes the current source tree. [HANDOFF.md](HANDOFF.md) says where the work stands.

Open RayTube from the Sol launcher to land on Watch. Follow Sol Mobile’s pin flow to open it directly from the Android home screen without a separate APK. Studio is a separate page on the private app; guest watch links still open on the opt-in public listener without Sol or an account.

## Update the standalone CLI

On versions with this command, run `raytube update --check` to check the latest stable build without replacing anything, then `raytube update` to replace only the personal executable in `~/.local/bin`. Requires Linux and a recent authenticated GitHub CLI with attestation support. The release bundle must match the official RayTube workflow and release commit.

The previous executable stays beside it as `raytube.previous`. Restart running CLI sessions deliberately. This leaves Sol app data, other devices and running services alone. For the Sol-managed bundle use the original verified bundle installer or `sol do sol.apps.update --id raytube` if listed by `sol do sol.apps.updates`. Source and package installs should use their original build or package manager. Older versions need the verified distribution path for the first upgrade.

[Sol host packaging](docs/SOL-HOST.md) is staged for a future signed release.
There is no official bootstrap command to run yet. Existing managed Studio
installations must continue to use their service installer.

## Managed Studio on a paired Linux computer

Use this path for an existing standalone library. It runs under Sol’s background app
supervisor. The normal RayTube app still opens Watch. The **RayTube Studio** tile on
the selected paired computer goes straight to the private editor.

Use two Linux machines already paired as devices of the same Sol identity. Tested with
Sol as of 25 December 2026 (a81a412). Build this checkout with `make build` on each machine and use `./raytube`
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

   With `--allow` this installs two Sol apps: RayTube, and a small `raytube-studio` gate that only lets the
   chosen device through.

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
the host, repeat the host install with the same data directory and omit `--allow`. To turn
one device on or off, use **This node > Devices** in the Studio.
Sol settings for the original library, including any previously enabled public listener,
remain in effect. These commands create no service directory entry or public share.
Do not forward the old Studio port or publish a token URL.

Sol starts detached from the terminal. Sites that kill all user processes at logout
need to keep Sol running through their existing persistent service manager. This
installer does not change machine login policy or enable boot startup.

### Private launch contract

The host app ID is `raytube`. Its private routes include Watch at `/` and Studio at
`/studio`. Sol lets an app dial only itself on the owner's other devices, so `raytube-studio` runs on both sides. The
launcher uses the Sol SDK’s `dial` scope to reach `raytube-studio` on the configured host at `/studio-stream-v1`. Sol
supplies the authenticated session. The gate on the host requires a same-owner non-agent caller matching the configured
device ID and passes its requests to RayTube over a Unix socket in the library's `run/` folder (0700, socket 0600), where
the device is checked again. No other app on that device can open the stream.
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

## Screenshots

**Linux release 0.1.1.** Run `raytube demo -no-live` with FFmpeg installed. Open the origin watch link, then compare it with the channel page. Both views below use the generated test clip on loopback.

<p align="center">
<a href="docs/tour/raytube-watch.webp"><img src="docs/tour/raytube-watch.webp" alt="RayTube playing an original captioned test pattern" width="75%"></a>
<a href="docs/tour/raytube-channel-mobile.webp"><img src="docs/tour/raytube-channel-mobile.webp" alt="The demo channel at phone width" width="21%"></a>
</p>

### Development gallery

Every clip and picture here is original test footage made with FFmpeg. The pages follow your light or dark setting.

<p><img src="docs/screens/watch.jpg" alt="The watch page on a computer: player, details and up next"></p>
<p><img src="docs/screens/home-dark.jpg" alt="The home page in dark" width="49%">
<img src="docs/screens/studio-video.jpg" alt="Editing a video in the Studio" width="49%"></p>
<p><img src="docs/screens/phone-home.jpg" alt="Home on a phone" width="24%">
<img src="docs/screens/phone-watch.jpg" alt="Watching on a phone" width="24%">
<img src="docs/screens/phone-live.jpg" alt="Live with chat on a phone" width="24%">
<img src="docs/screens/phone-studio.jpg" alt="The Studio on a phone" width="24%"></p>

The project website is built from [`site/`](site/) and still shows the older pages.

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

**Publishing.** Make channels (the key is the channel, so its address survives a move). Upload several files at once;
an interrupted upload goes on where it stopped, even after a reload. Bring in a file from a web address, a PeerTube video
or a whole PeerTube channel you have the rights to. Set title, description, tags, category, language, licence, sensitive
label, chapters, captions (WebVTT or SRT), picture (yours or a frame), who may comment, and public, unlisted, private or
scheduled. Trim or replace a video and keep its address. Media jobs run in a sandbox, make an adaptive ladder (never above
the source) and an MP4, survive a restart, and nothing is announced before it plays.

**Watching.** Home, explore, following, library, channel, playlist, watch and live pages with no account. Quality, speed,
theater, picture in picture, captions, a transcript you can search, chapters, seek previews and YouTube's keyboard keys.
History, places, watch later, playlists and follows stay in the browser; inside Sol your own devices share them. Share a
link at a time, a QR code or an embed. Nothing of a video is fetched before play is pressed, and there are no cookies and no
third-party requests.

**Following nodes.** Paste any link to a channel, a video or a node to follow one channel or everything the node publishes.
Each channel publishes an Ed25519-signed catalog; followers refuse changed, replayed and forked ones. There is no central
index: a node searches what it knows, and may ask index peers you pick.

**Mirrors.** Keep verified copies of channels you like, within a space cap, and offer them to the creator, who decides
whether to list yours. The player checks each piece against the signed list, drops a copy that was changed, and goes on from
the next node when one disappears. When the creator's uplink is full, new viewers are sent to mirrors.

**Live.** Turn ingest on, stream from OBS with a key shown once (rotate or revoke it any time), see health in the Studio, and
publish the replay if you want. Chat has names without accounts, slow mode, approved names and guest mode.

**Moderation.** Held comments, blocked words, reports with states and notes, blocked channels, mutes and bans in chat, and a log
of who changed what. Deliberately basic.

**Running a node.** A first-steps page, space and upload in plain numbers, limits, which of your devices may use the Studio,
and a backup of the whole node in one file that restores on another machine:

```sh
raytube backup --data DIR --out node.rtbackup    # with RayTube stopped; asks for a passphrase
raytube restore --data NEW_DIR node.rtbackup
```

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

`raytube.public.onion` needs the public listener on (This node, in the Studio). Sol asks you to approve
it in its Inbox; run it again afterwards and RayTube stores the `.onion` address as its public
address.

**On its own.** `raytube serve --data DIR [--studio 127.0.0.1:8090] [--public 127.0.0.1:8080]`
prints the loopback address only. Standalone authentication still uses `DIR/studio.token` (0600).
The CLI calls the same actions: `raytube do raytube.videos --data DIR`. `raytube check` reports
the external tools. Point Tor, or an HTTPS proxy you run, at the public port to share it, and set
the public address under This node so catalogs and follow links carry it. For `.onion` peers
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
serves about 6 people at 720p or 20 at 360p. Mirrors split video viewers between nodes (a
player moves on when one fails, and when you have set your upload speed new viewers go to a mirror once it is full).
Livestreams are served only by the origin. The player buffers at most 30 to 60 s ahead, so people
who leave early waste little. Tor adds latency and its throughput varies by circuit; that was not
measured here.

## Tested

`make test` runs the Go tests and `make browsertest` drives real Chromium in desktop and phone viewports against two nodes.
These figures are from 25 December 2026, on 4 cores with everything on loopback:

| Check | Result |
|---|---|
| Desktop: play the creator's watch page, 3 sizes, captions, MP4 Range 206, seek | plays in 0.9 s, seek 0.6 s |
| Phone viewport (390x844, touch): the mirror's copy, double tap, transcript, no sideways scrolling | plays in 1.5 s, seek 0.6 s |
| Studio: an upload goes on after a dropped connection and a reload, and can be cancelled | pass |
| Studio: upload an 8 s clip, edit it, add captions, follow, save, play on the public page | ready 6.7 s after upload |
| A mirror that changed its files | refused; playback goes on from the creator's node |
| The creator's node goes away mid-video | playing from the mirror 3.4 s later |
| Live page | first frame 0.2 s after the page loads, 6 to 7 s behind the camera |
| Live publisher drops and comes back | "reconnecting" after 1.8 s, video again 5.0 s after it returns |
| Live chat from two browsers, slow mode | first post 0.6 s including proof of work |
| Stream ends, replay is published and plays | an 84 s replay is ready after 45 s |
| mediamtx with one 720p stream and one viewer | 1.9% of a core and 59 MB |
| Two disposable Sol nodes: adopt a library, open the Studio from the other device, write, turn the device off | pass |

[docs/PARITY.md](docs/PARITY.md) names the Go test behind each feature. They also cover hostile channel files, catalogs that were
changed, replayed or forked, path traversal, imports aimed at private addresses, FFmpeg limits and network isolation, a job
interrupted by a restart, and backup and restore onto a fresh node.

An earlier check used Debian OBS Studio 30.2.3 with MediaMTX v1.22.1: it streamed, its replay decoded, and a revoked key was refused.
The browser test uses FFmpeg in OBS's place.

**Not tested:** real Tor and a real onion address; real phones, Safari and iOS (the phone checks are Chromium with phone
emulation); a public PeerTube server (the import test uses a stand-in); many viewers at once; Windows or macOS nodes;
nodes that run for weeks and very large files.

## Development

```sh
make check         # FFmpeg, ffprobe and sandbox checks
make test          # go vet and go test ./...
make browsertest   # needs RAYTUBE_BROWSER and RAYTUBE_MEDIAMTX
make build         # ./raytube
```

See [AGENTS.md](AGENTS.md) for the rules this repo follows and a map of the code.

## Linux amd64 offline review

Install the entire raytube folder. The Linux review build sets main.offlineBundle to required and looks beside its executable for FFmpeg, FFprobe and MediaMTX. The normal transcoder has networking disabled. A separate narrow publisher runs for the explicit live demo. The media sandbox still requires Linux user and network namespaces. Explicit standalone tool overrides remain available. Use service install for a managed Studio host so its tools travel with the host. A paired launcher needs no media runtime. Keep production and test profiles separate.

## License

RayTube is licensed under the [GNU Affero General Public License v3.0](LICENSE)
(AGPL-3.0). hls.js in `web/` keeps its [Apache-2.0 license](web/hls.js-LICENSE).
