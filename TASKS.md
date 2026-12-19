# RayTube tasks

## Local CLI update

- [x] Add `raytube update [--check]` for the personal installer binary using the shared Sol CLI updater. Reject peer targeting. A disposable Linux build verified the official workflow, commit and Sigstore bundle for 0.1.0 and replaced only its CLI.
- [ ] Confirm the first released version containing the new command before directing users of older builds to it.


A ticked item is shown working by the test named beside it. "Browser e2e" is `make browsertest`
(real Chromium, desktop and phone viewports, two nodes); Go tests are in `slice_test.go`,
`manifest_test.go` and `internal/`. Don't claim PeerTube parity for a feature until it is ticked
here.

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

- [ ] Enforce the editor device in RayTube settings before opting into Sol’s
  generic paired UI. Sol verifies identity. RayTube decides what owners,
  editors and viewers can do. Keep the single remote editor restriction
  until an explicit migration preserves that selection in RayTube settings.
  Deny unpaired callers. Sol currently excludes the legacy Studio packages.
  `pairedHost` checks the dedicated stream but hands ordinary requests to
  Studio directly. Use `sol.CallerOf` on every private editor route and
  operation, including uploads, events and actions. Require a verified owner,
  reject agents, and allow only the configured editor device for remote
  access. Preserve local owner access and support revocation in RayTube.
  Keep the main tile on Watch and the authorized Studio tile on `/studio`.
  Declare `paired_ui` and the intended private landing route only after
  those checks pass. Sol handles reachability and passes caller identity.
  Test two paired devices against the same host. The selected device opens
  `/studio` and edits, the other gets denied even on direct API requests,
  and revoking the first blocks its next request. Guest Watch must stay
  read-only. Verify the managed library path and editor selection survive
  a restart before coordinating removal of Sol’s legacy exclusion.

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
- [ ] Moderation beyond the basics. Delete, mute, ban, approve and retention exist as actions, with no polished UI or dedicated tests. Kept basic on purpose.
- [x] OBS Studio 30.2.3 on loopback with MediaMTX v1.22.1 (manual Xvfb run, live HLS and replay decoded, revoked publisher reconnect rejected with 401). `TestPublisherKeyLifecycle` checks rotation, revocation, stream end and rejection of publisher credentials for read/API access.
- [ ] Many concurrent live viewers.

## M3: Discovery and resilience

- [x] Stable channel IDs and keys, follows, signed revisions and withdrawals; tamper and replay rejected (`internal/catalog`).
- [x] Opt-in mirrors verified against signed digests; withdrawals reach mirrors (`TestMirrorWithdrawAndOriginDown`).
- [x] The player fails over to a verified mirror when the origin stops (browser e2e; `TestMirrorWithdrawAndOriginDown`).
- [x] Same channel ID after export and import on another node (`TestMoveKeepsChannelID`).
- [x] Public, unlisted and private kept apart in catalog, media, API and search (`TestPublishPlaySeekVisibility`).
- [x] Jobs survive restarts; scheduled publishing; quota refusals leave no files (`TestJobsSurviveRestart`, `TestScheduledPublish`, `TestQuota`).
- [x] Opt-in index peers: a creator, directory and independent viewer exercise signed catalog discovery without mirroring media (`TestIndexDiscoversVerifiedOptInChannel`).

## M4: Creator and viewer parity (next)

- [x] Public-only playlist transfer: download/import bounded JSON of stable IDs only; verify against current known published catalogs, deduplicate, and do not transfer local names, titles, endpoints, unavailable or private/unlisted entries (320 px Chromium transfer regression).
- [ ] Shareable hosted playlists and optional Sol device sync. Accountless browser-local Watch later and up to 16 named playlists already support add/dedupe, reorder, rename, persistence and explicit removal (320 px Chromium fixture). Named lists are never public routes exposing a stored list, and merely saving does not change video visibility.
- [x] Keyboard-accessible playback speed: 0.5×–2× preference persists on this viewer origin and applies after a source reload (desktop and phone-width Chromium). See [PeerTube watch controls](https://docs.joinpeertube.org/use/watch-video).
- [x] Manual VOD rendition selection in the HLS.js client (Auto stays default; desktop and phone-width Chromium assert the actual decoded resolution). Native HLS/MP4 fallback remains device-managed.
- [x] Searchable transcript for each available caption language: browser-parsed text, plain-text display, keyboard-accessible cue seek and no-match state (real desktop and phone-width Chromium). Transcript language selection leaves playback captions unchanged.
- [x] Hosted Watch links with optional playback timestamp, without exposing the private Sol Watch origin or starting playback automatically (desktop and phone-width Chromium).
- [ ] Comments on videos. Decide the model first (origin-hosted, like chat).
- [x] Accountless Following page: add/remove channel, save on this origin, and retain across reload (320 px Chromium UI fixture). Cross-device subscription sync is not implied.
- [x] Import a video file already on the node (`TestImportNodeLocalPrivateClip`: real FFmpeg, invalid paths rejected, source retained, private clip not listed publicly).
- [ ] Reports for operators on channels and videos.
- [ ] Spread viewers across mirrors instead of using the first endpoint that answers.
- [ ] A migration guide from PeerTube.

## PeerTube parity program

Benchmark [publish and live](https://docs.joinpeertube.org/use/create-upload-video), [federation and redundancy](https://docs.joinpeertube.org/admin/following-instances), and [operator moderation](https://docs.joinpeertube.org/admin/moderation). Match the user journeys, not the dependency stack. Publish/viewing privacy, server roles and the Sol launcher are independent scopes: keep guest links usable without Sol, Studio private and mobile Watch inside Sol with a home-screen pin. No separate APK.

| Order | Workflow | Present baseline and remaining proof |
| --- | --- | --- |
| P0 | Watch on desktop and mobile | Signed catalogs, HLS/MP4/ranges, captions and mirrors exist. Run the full browser path, including private Watch through a paired Sol launcher, pin/reopen on physical Android, captions, keyboard controls, focus, and playback/seek over both HTTPS and opt-in Tor. |
| P0 | Create and publish | Channel, Studio upload, scheduled visibility, captions, thumbnails, transcoding and local-file import exist. Add node-local import progress/errors and cancellation, metadata export/import and PeerTube migration history tests. No anonymous upload to Studio. |
| P1 | Personal library | Accountless browser-local Following works; playlists (ordered, exportable, visibility-aware), saved/watch history and opt-in Sol-backed sync are separate tasks. Verify edits, withdrawals, device scoping and imports. |
| P1 | Live and replay | Opt-in revocable OBS-compatible ingest, public playback, replay and chat exist. Exercise re-key, reconnect and chat moderation under load. HTTPS fits sustained video better than promising Tor performance; keep Tor viewing separate and opt-in. |
| P1 | Federation and discovery | Stable publisher IDs, signed follows and mirrors exist. Test independent index peers, withdrawal convergence and verified mirror selection; evaluate optional ActivityPub interoperability only after native acceptance. |
| P1 | Roles and abuse controls | Separate public viewer, authenticated Studio and scoped operator controls. Add actionable reports, scoped mute/block and moderation audit feedback; test no access to unpublished media or guest-to-owner privilege. |
| P2 | Operators and migration | Signed host bundles, restore/recovery, quota and health reporting, migration verification, throughput/battery measurements and portability tests. Don't promise Windows/macOS hosting or full PeerTube parity until the required runtime works there. |

Parity inventory beyond the first workflows:
- Viewer: accountless discovery, playlists/reorder, history/restart, playback speed and quality selection, transcript/subtitle accessibility, clear embed/share controls, reports, and opt-in viewing preferences. Keep sensitive-content suppression and captions independent of a viewer login.
- Creator: draft/visibility transitions, metadata/tags/language/license, custom artwork and captions, rights-approved URL import with size/network guards, upload retry/quota, published edits and withdrawal, live latency/replay options, and portable exports. Evaluate optional transcription separately; no mandatory model pack or torrent runtime.
- Operator: understandable config and CPU/disk quotas, job queue and runtime preflight, abuse report triage, scoped moderator roles, server/channel block and allow rules, authenticated live publisher rotation, backup/restore and no hidden index dependency. The [PeerTube configuration guide](https://docs.joinpeertube.org/admin/configuration) separates optional external search from trusted server federation; preserve that separation.

Historical Chromium evidence for the Following increment: desktop playback/captions/renditions/Range/seek, phone-width mirrored playback and seek, signed catalog search/Following persistence and removal, private Watch playback, and Studio upload/public playback passed. The shortened 24-second run could not exercise mid-playback failover because the entire clip pre-buffered. The 90-second baseline (before Following) passed all five non-live checks, including verified mid-stream mirror failover in 3.91 s. Live/OBS were skipped: pinned MediaMTX was unavailable. This does not establish physical Android, OBS, Tor, or full parity.
Sol host distribution: `scripts/prepare-sol-channel.sh VERSION KEY BUILD_DIR NEW_RECORD` signs reviewed Linux amd64/arm64 packages offline without GitHub login or starting a daemon. Verified with a disposable key and Sol’s release verifier (publisher, app ID, version, kinds, sizes, SHA-256); overwrite and wrong versions refused. Two disposable Sol nodes followed and installed the real signed 0.1.0 bundle through Sol’s channel actions. The installed launcher could not bind its Unix socket on this cloud runner (`operation not permitted`); that signed-channel launch, physical pin and update remain open. A separate local Sol bundle install now passes the managed Studio test. No official channel published.

## M5: Scale and interoperability

- [ ] Load and throughput benchmark: concurrent viewers per uplink, over Tor and over HTTPS.
- [ ] Livestreams served by mirrors or relays.
- [ ] An optional ActivityPub gateway, evaluated once native federation is stable.
- [ ] Windows and macOS nodes (the media sandbox is Linux only today).
- [ ] Operator docs for opt-in HTTPS adapters.

## Website

- [ ] Turn on the website. `site/` is the project website (muhssg; screenshots in `site/assets/screens/`, also used by README.md) and `.github/workflows/pages.yml` deploys it to https://apv022.github.io/Raytube/. The owner turns on Settings > Pages > Source: GitHub Actions, then re-runs the Pages workflow. Retake the screenshots when the pages change.

## Deferred ideas (not current build scope)

- [ ] **Voluntary Raynix tips.** Revisit only after Raynix payments are ready and APV explicitly prioritizes it. Allow creators to opt in to direct tips, with a separate optional “Support this server” button. Viewers confirm in their own wallets; RayTube does not custody funds, take an automatic cut, or link payments to watch history. Keep watching account- and wallet-free; no pay-to-rank or token-gated chat. Planning only: do not implement this in the current Duet run.

## Release readiness

- [x] Linux packages: `scripts/package-desktop.sh x.y.z amd64 dist` (or arm64) builds the Sol bundle and stamps its binary and manifest. The manual Desktop release preparation workflow only builds, tests and attests; it does not publish. Published [v0.1.0](https://github.com/apv022/Raytube/releases/tag/v0.1.0) from de255d9. Both public archives passed checksum, provenance and independent binary rebuild checks. The current `install.sh` verifies the release bundle and tagged source, then checks the running Sol app. A fresh amd64 installation and paired browser launch passed. Arm64 verification used QEMU for the version command only.
- [ ] Prerequisites: running Sol, GitHub CLI with attestation support, FFmpeg and ffprobe. Pin/verify mediamtx separately for optional live creator ingest; do not silently install it. macOS/Windows node packaging remains blocked by the Linux-only media sandbox.
- [ ] Android: pin RayTube using Sol Mobile. The private app root opens Watch and /studio opens creator controls. No standalone APK. Go tests verify Watch/Studio route boundaries, a published media byte range and private-media refusal; Chromium exercised the private app root on a standalone node. Physical Android pin/play/seek and Tor remain open.

### Linux draft attachment

After reviewing and testing the two CI archives, use **Attach verified Linux packages to a draft** with the successful preparation run ID, empty draft ID and both reviewed archive SHA-256 digests. The draft must target the full build commit SHA. The job checks both signed subjects against the original workflow and commit before uploading. It does not publish or overwrite assets.
