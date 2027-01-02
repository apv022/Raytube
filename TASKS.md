# RayTube tasks

## Linux amd64 offline review

The disposable VM exercised Studio adoption, a busy library, approval and paired access. The loopback demo also produced a live HLS playlist. Verify the graphical browser, real OBS, external peers and full publisher workflow separately. No production service was changed.

## Local CLI update

- [x] Add `raytube update [--check]` for the personal installer binary using the shared Sol CLI updater. Reject peer targeting. A disposable Linux build verified the official workflow, commit and Sigstore bundle for 0.1.0 and replaced only its CLI.
- [ ] Confirm the first released version containing the new command before directing users of older builds to it.


A ticked item is shown working by the test named beside it. "Browser e2e" is `make browsertest`
(real Chromium, desktop and phone viewports, two nodes); Go tests are in `slice_test.go`,
`manifest_test.go` and `internal/`. Don't claim PeerTube parity for a feature until it is ticked
here.

## Optional Linux host channel

- [x] Build and verify separate Sol 0.3.39 Linux amd64 and arm64 packages for
  a plain `raytube` install. Reject wrong keys, repackaging, record overwrite
  and repeated versions. Verify the local library and managed Studio exclusion
  (`scripts/test-sol-host-release.sh`).
- [x] Gate inclusion of staged SDK assets in the existing Linux release draft
  on signature, signed history, exact source rebuild, attestation and draft
  digest checks (`scripts/test-sol-draft.sh`, simulated GitHub responses).
- [x] Exercise protected and offline signing with disposable keys for two
  consecutive releases. Reject mismatched publisher, source, key or history
  (`scripts/test-sol-draft.sh`, mock GitHub responses).
- [ ] Release owner to authenticate a durable publisher fingerprint and prior
  record or first-release status, then enroll and verify the first real
  attested release draft. Check downloaded packages, first
  installation, upgrade and library continuity on both Linux architectures.
  Keep managed Studio and launcher upgrades separate. See [handoff](docs/SOL-HOST.md).

## Managed Studio

- [ ] Make Sol the only Studio sign-in. Retire standalone RayTube mode
  after a data-preserving migration. Inventory the standalone server,
  Studio token and configuration, CLI callers, scripts, demos, tests
  and install docs first. Replace standalone Studio commands and operator
  token access with clear instructions for opening Studio through Sol.
  Rehearse backup, adoption and restore with
  a disposable library, preserving channel identity, keys, videos,
  projects, drafts, settings and editor selection. Verify the owner
  can reopen Studio through Sol without a second login or RayTube account.
  Deny edits from viewers, revoked devices and old token links.
  Keep public Watch and stream access
  separate from editor authentication. Verify anonymous VOD and live playback
  without Sol. Keep authorized ingest working with revocable stream keys
  that grant no Studio access.

- [x] RayTube decides which of the owner's devices may edit: Settings lists them, every private Studio route and action
  checks the caller, agents and other devices are refused, and taking a device off the list works at the next request
  (`TestOnlyAllowedDevicesEdit`).
- [x] Follow Sol's rule that an app dials only itself on the owner's other devices: `raytube-studio` runs on both sides, over a
  private socket on the host (`TestStudioGateSocket`; `TestPairedStudio` with Sol a81a412, including a device taken off the list).
- [ ] Declare `paired_ui` and the private landing route once Sol drops its exclusion for `raytube` and `raytube-studio`. Then the
  separate launcher can go.

- [x] On Linux, adopt a stopped standalone library under Sol supervision, reject a concurrent writer, start, check status and restart. `TestPairedStudio` uses two disposable Sol profiles and a real Chromium click on the Studio tile. A separate PTY hangup check kept the host responsive after SIGHUP.
- [x] Deny unapproved devices, strip forwarded credentials, keep the guest listener separate and verify a channel write on the host after restarting Sol. See `TestPairingBoundary`, `TestStudioActionsStayPrivate` and `TestPairedStudio`.
- [ ] Confirm actual SSH logout on the intended host under its login policy. No Homelab, physical phone, boot persistence or Solnet hostname test on this runner.

## M1: Publish and watch

- [x] Cancel an in-flight Studio file upload (Chromium with throttled same-origin intake, partial file observed and removed, no queued video, form retained). Node-local import cancellation and stopping an accepted job are separate.
- [x] Studio → Videos → Edit → add WebVTT to the published upload. Open the same video through the private app root at phone width, verify the parsed cue, save for later, follow the channel and verify the cue on the guest page (Chromium, standalone Sol gate).
- [x] Sol app registration: `app.json` actions served through the SDK, each with a handler (`TestManifestHandlers`).
- [x] Upload, probe before transcode, sandboxed bounded transcoding, title, description, visibility, captions, thumbnail (`TestPublishPlaySeekVisibility`; browser e2e studio upload).
- [x] Signed channel catalog; unfinished transcodes are never announced or served (`TestPublishPlaySeekVisibility`).
- [x] Playback and seek on desktop and phone viewports, adaptive HLS with several renditions, MP4 Range, captions (browser e2e).
- [x] Separate read-only public listener that refuses uploads and actions; the studio needs its token (Go; browser e2e).
- [x] A viewer with no account opens the link on either node (browser e2e).
- [ ] Real Tor: publish through Sol's onion publisher and watch from an unrelated Tor Browser. The code is written; not run here.
- [ ] Real phones, and Safari or iOS native HLS.

## M2: Livestream and chat

- [x] Operator-enabled ingest through pinned mediamtx v1.22.1; schedule, start and end; stream keys shown once, rotate and revoke (browser e2e control room; demo).
- [x] Viewer states scheduled, live, reconnecting and ended; publisher drop and recovery (browser e2e).
- [x] Latency, reconnect time and resources measured (README).
- [x] Opt-in replay published as a video and linked from the live page (browser e2e).
- [x] Per-stream chat readable without a contact; node-scoped chat names or operator guest mode; slow mode; history and reconnect; phone layout (browser e2e with two browsers).
- [x] Moderation in the Studio: chat delete, mute, ban, approve and slow mode, held comments, blocked words, reports, blocked channels and a log (`TestCommentsAndReports`, `TestRecordsAreAudited`, `TestChatRetention`). Kept basic on purpose.
- [x] OBS Studio 30.2.3 on loopback with MediaMTX v1.22.1 (manual Xvfb run, live HLS and replay decoded, revoked publisher reconnect rejected with 401). `TestPublisherKeyLifecycle` checks rotation, revocation, stream end and rejection of publisher credentials for read/API access.
- [ ] Many concurrent live viewers.

## M3: Discovery and resilience

- [x] Stable channel IDs and keys, follows, signed revisions and withdrawals; tamper and replay rejected (`internal/catalog`).
- [x] Opt-in mirrors verified against signed digests; withdrawals reach mirrors (`TestMirrorWithdrawAndOriginDown`).
- [x] The player fails over to a verified mirror when the origin stops, and refuses a mirror whose files were changed (browser e2e; `TestMirrorWithdrawAndOriginDown`).
- [x] Follow a whole node, repair damaged copies, close a channel everywhere (`TestFollowNodeMirrorAndRepair`, `TestClosedChannelReachesMirrors`).
- [x] Back up a whole node to one file and restore it on another (`TestBackupAndRestore`).
- [x] Same channel ID after export and import on another node (`TestMoveKeepsChannelID`).
- [x] Public, unlisted and private kept apart in catalog, media, API and search (`TestPublishPlaySeekVisibility`).
- [x] Jobs survive restarts; scheduled publishing; quota refusals leave no files (`TestJobsSurviveRestart`, `TestScheduledPublish`, `TestQuota`).
- [x] Opt-in index peers: a creator, directory and independent viewer exercise signed catalog discovery without mirroring media (`TestIndexDiscoversVerifiedOptInChannel`).

## M4: Creator and viewer parity (next)

- [x] Public-only playlist transfer: download/import bounded JSON of stable IDs only; verify against current known published catalogs, deduplicate, and do not transfer local names, titles, endpoints, unavailable or private/unlisted entries (320 px Chromium transfer regression).
- [x] Channel playlists with their own page, and a viewer library the owner's devices share through Sol (`TestPlaylistsArtAndPages`, `TestLibrarySharedByMyDevices`). Accountless browser-local Watch later and up to 16 named playlists already support add/dedupe, reorder, rename, persistence and explicit removal (320 px Chromium fixture). Named lists are never public routes exposing a stored list, and merely saving does not change video visibility.
- [x] Keyboard-accessible playback speed: 0.5×–2× preference persists on this viewer origin and applies after a source reload (desktop and phone-width Chromium). See [PeerTube watch controls](https://docs.joinpeertube.org/use/watch-video).
- [x] Manual VOD rendition selection in the HLS.js client (Auto stays default; desktop and phone-width Chromium assert the actual decoded resolution). Native HLS/MP4 fallback remains device-managed.
- [x] Searchable transcript for each available caption language: browser-parsed text, plain-text display, keyboard-accessible cue seek and no-match state (real desktop and phone-width Chromium). Transcript language selection leaves playback captions unchanged.
- [x] Hosted Watch links with optional playback timestamp, without exposing the private Sol Watch origin or starting playback automatically (desktop and phone-width Chromium).
- [x] Comments on videos, kept on the creator's node (`TestCommentsAndReports`).
- [x] Accountless Following page: add/remove channel, save on this origin, and retain across reload (320 px Chromium UI fixture). Cross-device subscription sync is not implied.
- [x] Import a video file already on the node (`TestImportNodeLocalPrivateClip`: real FFmpeg, invalid paths rejected, source retained, private clip not listed publicly).
- [x] Reports for operators on videos, comments and chat (`TestCommentsAndReports`).
- [x] Send new viewers to mirrors once the set uplink is full (`TestBusyAndCounting`). Not measured with many viewers.
- [x] Import a PeerTube video or channel by its address (`TestImportFromWeb`, against a stand-in server; not yet tried on a public one).
- [ ] Channel editors, live through mirrors, automatic captions and the rest of the ranked list in docs/PARITY.md.

## PeerTube parity program

The row-by-row comparison, the tests behind it and the ranked gaps are in [docs/PARITY.md](docs/PARITY.md). Match the user
journeys, not the dependency stack.

Sol host distribution: `scripts/prepare-sol-channel.sh VERSION KEY BUILD_DIR NEW_RECORD` signs reviewed Linux amd64/arm64 packages offline without GitHub login or starting a daemon. Verified with a disposable key and Sol’s release verifier (publisher, app ID, version, kinds, sizes, SHA-256); overwrite and wrong versions refused. Two disposable Sol nodes followed and installed the real signed 0.1.0 bundle through Sol’s channel actions. The installed launcher could not bind its Unix socket on this cloud runner (`operation not permitted`); that signed-channel launch, physical pin and update remain open. A separate local Sol bundle install now passes the managed Studio test. No official channel published.

## M5: Scale and interoperability

- [ ] Load and throughput benchmark: concurrent viewers per uplink, over Tor and over HTTPS.
- [ ] Livestreams served by mirrors or relays.
- [ ] An optional ActivityPub gateway, evaluated once native federation is stable.
- [ ] Windows and macOS nodes (the media sandbox is Linux only today).
- [ ] Operator docs for opt-in HTTPS adapters.

## Website

- [ ] Turn on the website. `site/` is the project website (muhssg; screenshots in `site/assets/screens/`, also used by README.md) and `.github/workflows/pages.yml` deploys it to https://apv022.github.io/Raytube/. The owner turns on Settings > Pages > Source: GitHub Actions, then re-runs the Pages workflow. The pages changed on 2026-12-25: retake the screenshots with `browsertest shots` and update the text.

## Deferred ideas (not current build scope)

- [ ] **Voluntary Raynix tips.** Revisit only after Raynix payments are ready and APV explicitly prioritizes it. Allow creators to opt in to direct tips, with a separate optional “Support this server” button. Viewers confirm in their own wallets; RayTube does not custody funds, take an automatic cut, or link payments to watch history. Keep watching account- and wallet-free; no pay-to-rank or token-gated chat. Planning only: do not implement this in the current Duet run.

## Release readiness

- [x] Linux packages: `scripts/package-desktop.sh x.y.z amd64 dist` (or arm64) builds the Sol bundle and stamps its binary and manifest. Published [v0.1.0](https://github.com/apv022/Raytube/releases/tag/v0.1.0) from de255d9. Both public archives passed checksum, provenance and independent binary rebuild checks. The current `install.sh` verifies the release bundle and tagged source, then checks the running Sol app. A fresh amd64 installation and paired browser launch passed. Arm64 verification used QEMU for the version command only.
- [ ] Prerequisites: running Sol, GitHub CLI with attestation support, FFmpeg and ffprobe. Pin/verify mediamtx separately for optional live creator ingest; do not silently install it. macOS/Windows node packaging remains blocked by the Linux-only media sandbox.
- [ ] Android: pin RayTube using Sol Mobile. The private app root opens Watch and /studio opens creator controls. No standalone APK. Go tests verify Watch/Studio route boundaries, a published media byte range and private-media refusal; Chromium exercised the private app root on a standalone node. Physical Android pin/play/seek and Tor remain open.

### Publishing a Linux release

1. Set `version` in `app.json`, write `docs/releases/vX.Y.Z.md`, run `make test`, and push to master.
2. A person opens Actions > **Release RayTube** > **Run workflow** on GitHub. Agents never start it, by any route.

The job tests, builds and attests both archives with read-only access. A second job checks them (contents, version, attestation
against this workflow and commit, SHA256SUMS), puts them on a draft and publishes it. Any failed check stops before anything is
public. `scripts/test-publish.sh` runs those checks against a stand-in `gh`. Nobody reads the files by hand before they are
public; APV chose that on 2026-12-25. A push never publishes.
