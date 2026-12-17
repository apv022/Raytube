# RayTube tasks

A ticked item is shown working by the test named beside it. "Browser e2e" is `make browsertest`
(real Chromium, desktop and phone viewports, two nodes); Go tests are in `slice_test.go`,
`manifest_test.go` and `internal/`. Don't claim PeerTube parity for a feature until it is ticked
here.

## M1: Publish and watch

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
- [ ] The OBS app itself (FFmpeg publishes RTMP the same way in tests).
- [ ] Many concurrent live viewers.

## M3: Discovery and resilience

- [x] Stable channel IDs and keys, follows, signed revisions and withdrawals; tamper and replay rejected (`internal/catalog`).
- [x] Opt-in mirrors verified against signed digests; withdrawals reach mirrors (`TestMirrorWithdrawAndOriginDown`).
- [x] The player fails over to a verified mirror when the origin stops (browser e2e; `TestMirrorWithdrawAndOriginDown`).
- [x] Same channel ID after export and import on another node (`TestMoveKeepsChannelID`).
- [x] Public, unlisted and private kept apart in catalog, media, API and search (`TestPublishPlaySeekVisibility`).
- [x] Jobs survive restarts; scheduled publishing; quota refusals leave no files (`TestJobsSurviveRestart`, `TestScheduledPublish`, `TestQuota`).
- [ ] Opt-in index peers: the code exists, but there is no two-node test yet.

## M4: Creator and viewer parity (next)

- [ ] Playlists.
- [ ] Comments on videos. Decide the model first (origin-hosted, like chat).
- [ ] A subscriptions page for viewers without accounts (follow list kept in the browser).
- [ ] Import a video file already on the node (`raytube.video.import` exists; no test).
- [ ] Reports for operators on channels and videos.
- [ ] Spread viewers across mirrors instead of using the first endpoint that answers.
- [ ] A migration guide from PeerTube.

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
