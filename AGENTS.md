# Agent instructions

Both projects are Sol-native: integrate via documented Sol app/SDK APIs and reuse Anchor plus Sol's public onion publisher. Read the current Sol AGENTS.md, app manifest examples, Sol admin/public onion docs, and this repo before touching code. Keep identity/paired devices/private app management separate from public media delivery; no forced Sol contact, install, central login, or public posting merely to listen/watch. Use a distinct opt-in, read-only loopback media listener; never expose Sol or private app ports, admin routes, unpublished files, or upload APIs. Ship a Go service and embedded vanilla HTML/CSS/JS using APV's UI kit where it fits; no Node/npm/Electron/CDN, small pinned and vendored FOSS dependencies only when needed; document required external tools. Use the existing default branch only; keep README.md, AGENTS.md and TASKS.md current, skip unrelated changes, and do not publish releases or deploy publicly. Use original/redistributable fixtures. Test through real user entry points; report unrun hardware/network tests plainly.

Start with remote-viewable video and one mirror. Keep verified metadata apart from delivery. Treat uploaded media, external manifests, and public requests as untrusted. Use explicit FFmpeg installation/version checks and bounded worker execution; no fake transcoding, demos, or parity claims. Build in creator, viewer, and operator paths without exposing management to public viewers. Read README.md and TASKS.md and preserve explicit acceptance gates.

Treat live ingest, playback, and chat as distinct trust surfaces. Opt-in OBS-compatible ingest must authenticate publishers with revocable stream credentials. Public read access must not enable chat writes by default. Keep private Sol profile/People identifiers out of public records; public creator identity is RayTube-scoped, follows survive renamed handles or endpoint changes, and no global registry is required.

## Code map

- `raytube.go`, `state.go`: the `App`, its saved state (`state.json`, mode 0600) and settings.
- `actions.go`, `app.json`: every studio action. A new action goes in both; `manifest_test.go` checks they match.
- `serve.go`: the studio handler (Sol app UI, actions, upload, previews). Never mount it on the public listener.
- `public.go`: the public read-only listener: viewer pages, published media, signed catalogs and open chat rooms. Nothing private, unfinished or writable except chat posts.
- `publish.go`, `videos.go`: upload intake, the job queue, transcodes, captions, thumbnails, scheduled publishing and deletion.
- `federation.go`: follows, catalog fetch and verification, mirrors and indexes.
- `live.go`: mediamtx supervision, publisher auth, stream state and health, replays. `chat.go`: chat rooms.
- `internal/canon`, `internal/catalog`: canonical JSON and signed catalogs, with the tamper and replay tests.
- `internal/media`: FFmpeg probing and transcoding inside the sandbox.
- `internal/standalone`: nodes without Sol, and the two-node demo used by `raytube demo` and the browser test.
- `cmd/raytube`: the binary (`serve`, `demo`, `do`, `check`; under Sol it serves the app). `cmd/browsertest`: the Chromium end-to-end test.
- `cmd/raytube/service.go` manages the Sol-supervised host and paired launcher. `paired.go` accepts only an explicitly allowed owner device. Keep browser routes outside Sol’s reserved `/_sol/` namespace. Run `RAYTUBE_TEST_SOL=1 go test -count=1 ./cmd/browsertest -run TestPairedStudio` when changing this flow.
- `web/`: the public viewer pages. `ui/`: the studio, built on the Sol kit served at `/kit/`.

## Working rules

- Any binary or test that runs media jobs calls `media.MaybeSandbox()` first, because the sandbox re-executes the binary.
- Run `make test` before every commit, and `make browsertest` after changing pages, playback, live or chat.
- Never announce or serve a video before its transcode finished and it is published.
- Keep moderation basic; APV doesn't want time spent on it.
- Commit as APV with no co-author lines. Keep TASKS.md honest: tick only what a test shows.
