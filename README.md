# RayTube

RayTube is a planned Sol-native, creator-owned video platform. The goal is to compete with [PeerTube](https://docs.joinpeertube.org/) on what people can do, without adopting its deployment stack. Own your channel, serve videos from your node, control your mirrors and indexes, and let people watch without an account or Sol contact.

First prove upload → playable clip → signed catalog → public onion link → second-node mirror. Video bandwidth belongs to creators and opted-in mirrors; Sol supplies app integration and public service publication. Publish a separate read-only listener, not the admin/UI port. Use ordinary HTTPS only as an operator opt-in. See [TASKS.md](TASKS.md). Planning only; no release yet.

## Live and identity

Livestreams with OBS-compatible ingest, browser playback, moderated live chat, and optional replays are core. Watching requires no account. Creators and chat participants use RayTube handles/display names; copying your Sol display name is optional and never publishes your Sol People identity/contact record. Handles are node-scoped, with a stable signing-key identity for followers. Private Sol pairing and device management stay separate.
