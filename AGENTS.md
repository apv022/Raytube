# Agent instructions

Both projects are Sol-native: integrate via documented Sol app/SDK APIs and reuse Anchor plus Sol's public onion publisher. Read the current Sol AGENTS.md, app manifest examples, Sol admin/public onion docs, and this repo before touching code. Keep identity/paired devices/private app management separate from public media delivery; no forced Sol contact, install, central login, or public posting merely to listen/watch. Use a distinct opt-in, read-only loopback media listener; never expose Sol or private app ports, admin routes, unpublished files, or upload APIs. Ship a Go service and embedded vanilla HTML/CSS/JS using APV's UI kit where it fits; no Node/npm/Electron/CDN, small pinned and vendored FOSS dependencies only when needed; document required external tools. Use the existing default branch only; keep README.md, AGENTS.md, TASKS.md and HANDOFF.md current, skip unrelated changes, and do not publish releases or deploy publicly. Use original/redistributable fixtures. Test through real user entry points; report unrun hardware/network tests plainly.

Start with remote-viewable video and one mirror. Keep verified metadata apart from delivery. Treat uploaded media, external manifests, and public requests as untrusted. Use explicit FFmpeg installation/version checks and bounded worker execution; no fake transcoding, demos, or parity claims. Build in creator, viewer, and operator paths without exposing management to public viewers. Read README.md and TASKS.md and preserve explicit acceptance gates.

Treat live ingest, playback, and chat as distinct trust surfaces. Opt-in OBS-compatible ingest must authenticate publishers with revocable stream credentials. Public read access must not enable chat writes by default. Keep private Sol profile/People identifiers out of public records; public creator identity is RayTube-scoped, follows survive renamed handles or endpoint changes, and no global registry is required.

## Code map

- `raytube.go`, `state.go`: the `App`, its saved state (`state.json`, mode 0600) and settings.
- `actions.go`, `app.json`: every studio action. A new action goes in both; `manifest_test.go` checks they match.
- `serve.go`: the studio handler (Sol app UI, actions, upload, previews). Never mount it on the public listener.
- `public.go`: the public read-only listener: viewer pages, published media, signed catalogs and open chat rooms. Nothing private, unfinished or writable except chat posts.
- `publish.go`, `videos.go`: upload intake, the job queue, transcodes, captions, thumbnails, scheduled publishing and deletion.
- `meta.go`, `edit.go`, `resumable.go`, `importurl.go`: details and chapters, trim and replace, resumable uploads, imports from the web. `netguard.go` keeps every outgoing fetch off private addresses.
- `federation.go`: follows, catalog fetch and verification, mirrors and indexes. `discover.go`: whole nodes, mirror offers and availability. `move.go`: channel export, import and closing.
- `comments.go`, `moderation.go`, `playlists.go`, `library.go`: comments, reports, blocks and the log; channel playlists and art; what the pages list, search and feed.
- `access.go`: which device may edit, and the library the owner's devices share. `backup.go`, `housekeeping.go`: backup, restore and clean-up. `pages.go`, `assets.go`: page shells, feeds, embeds and versioned files.
- `live.go`: mediamtx supervision, publisher auth, stream state and health, replays. `chat.go`: chat rooms.
- `internal/canon`, `internal/catalog`: canonical JSON and signed catalogs, with the tamper and replay tests.
- `internal/media`: FFmpeg probing and transcoding inside the sandbox.
- `internal/standalone`: nodes without Sol, and the two-node demo used by `raytube demo` and the browser test.
- `cmd/raytube`: the binary (`serve`, `demo`, `do`, `check`; under Sol it serves the app). `cmd/browsertest`: the Chromium end-to-end test, and `shots`, which fills two test nodes and photographs the pages.
- `cmd/raytube/service.go` manages the Sol-supervised host and paired launcher. `paired.go` accepts only an explicitly allowed owner device: `raytube-studio` on the other device dials `raytube-studio` on the host, which reaches RayTube over a private socket. Keep browser routes outside Sol’s reserved `/_sol/` namespace. Run `RAYTUBE_TEST_SOL=1 go test -count=1 ./cmd/browsertest -run TestPairedStudio` when changing this flow.
- `web/`: the viewer pages (ES modules; `app.js` routes, `player.js` plays, `library.js` keeps the viewer's own lists). `ui/`: the Studio (`studio.js` routes). Both use [ui-kit](https://github.com/apv022/ui-kit), pinned in go.mod and served under `/a/{version}/ui/`.
- `docs/PARITY.md`: PeerTube and YouTube compared, with sources and ranked gaps. `HANDOFF.md`: where the work stands.

## Working rules

- Any binary or test that runs media jobs calls `media.MaybeSandbox()` first, because the sandbox re-executes the binary.
- Run `make test` before every commit, and `make browsertest` after changing pages, playback, live or chat.
- Never announce or serve a video before its transcode finished and it is published.
- Keep moderation basic; APV doesn't want time spent on it.
- Commit as APV with no co-author lines. Keep TASKS.md honest: tick only what a test shows.
- Detached Sol host packaging: see `docs/SOL-HOST.md`. Run `scripts/test-sol-host-release.sh` and `scripts/test-sol-draft.sh` with disposable signing keys only. Keep the managed Studio installer separate.
- Releases: prepare `app.json`, `docs/releases/` and a green master, then hand over. Only the repository owner starts or reruns the Release RayTube workflow. Keep private signing material confined to the offline signer or the protected signing step.
