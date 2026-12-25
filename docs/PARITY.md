# RayTube beside PeerTube and YouTube

Read on 2026-12-25 from the pages listed at the end. "Go" means a Go test, "browser" means `make browsertest`
(real Chromium, desktop and phone size, two nodes), "paired" means `TestPairedStudio` (two disposable Sol nodes).
A row without a test says so. Nothing here was run on a real phone, on Safari or over real Tor.

## Watching

| What people do there | RayTube | Shown by |
|---|---|---|
| Play, seek, change quality and speed, theater, picture in picture, full screen, keyboard keys | Same, with YouTube's usual keys. `?` lists them. Double tap skips on phones | browser |
| Captions, transcript, chapters, seek previews | All four. Transcripts can be searched and a line taps to its moment | browser; `TestDescriptionChapters`, `TestTrimReplaceThumbnail` |
| Continue where you stopped, history, watch later, playlists, autoplay | All, without an account, kept in the browser. Inside Sol your own devices share them | browser; `TestLibrarySharedByMyDevices` |
| Subscribe | Follow a channel. The feed is built in the browser, the node isn't told | browser; `TestSearchFiltersAndFeed` |
| Search and filters | Everything the node knows: its own channels, the ones it follows and opted-in index peers. No global index | `TestSearchFiltersAndFeed`, `TestIndexDiscoversVerifiedOptInChannel` |
| Share at a time, QR code, embed, oEmbed, RSS | All. The dialog says when an address only works on your own network | `TestPlaylistsArtAndPages`; browser |
| Comments and replies, pinned, creator badge, report | On the creator's node, with a name and no account | `TestCommentsAndReports` |
| Sensitive videos | Covered, hidden or shown, as the viewer picks | pages checked by screenshot only |
| Live with chat | Stream from OBS with a key. States for waiting, live, reconnecting and ended, then the replay | browser |
| Recommendations | None on purpose. "Up next" is the playlist, then the channel, then the node | browser |

## Publishing

| What creators do there | RayTube | Shown by |
|---|---|---|
| Upload several files, resume after a drop, cancel | Same. A reload picks the upload up again | browser; `TestResumableUpload` |
| Import from a link, a PeerTube video or a whole PeerTube channel | Same, with limits on size and on private addresses | `TestImportFromWeb` (stand-in PeerTube server) |
| Title, description, tags, category, language, licence, sensitive label, comment policy | Same | `TestDetailsAreAllOrNothing`; browser |
| Public, unlisted, private, scheduled | Same. Password-protected videos are missing | `TestPublishPlaySeekVisibility`, `TestScheduledPublish` |
| Captions, custom picture or a frame from the video, chapters | Same. Automatic captions are missing | browser; `TestTrimReplaceThumbnail` |
| Trim, replace the file, keep the address | Same. The old version plays until the new one is ready | `TestTrimReplaceThumbnail` |
| Playlists, channel picture, banner, links, support text | Same | `TestPlaylistsArtAndPages` |
| Move to another host | Keeps the channel's address and followers: its ID is its key | `TestMoveKeepsChannelID`, `TestHostileChannelImport` |
| Plays and traffic | Plays, bytes sent and who mirrors. No per-person analytics exist | `TestBusyAndCounting` |
| End screens, cards, premieres, monetisation | Missing | |

## Running a node

| What operators do there | RayTube | Shown by |
|---|---|---|
| Set up | First-steps page: channel, public address, limits, first upload | pages checked by screenshot only |
| Follow other nodes | One channel or everything a node publishes, by pasting any of its links | `TestFollowNodeMirrorAndRepair` |
| Redundancy | Opt-in copies with a space cap. A creator accepts each offered mirror. Players check every piece against the creator's signature and move on when a copy is wrong or gone | browser (changed mirror refused; creator's node lost mid-video); `TestFollowNodeMirrorAndRepair`, `TestClosedChannelReachesMirrors` |
| Moderation | Held comments, blocked words, reports with states and notes, blocked channels, chat slow mode, mute, ban, approved names, a log of who did what | `TestCommentsAndReports`, `TestRecordsAreAudited`; browser for chat |
| Roles | The owner, chosen devices of the owner for the Studio, chosen people for chat. No channel editors yet | `TestOnlyAllowedDevicesEdit`; paired |
| Storage and bandwidth | Space used and free, quotas, bytes sent per day, and people sent to mirrors when the uplink is full | `TestQuota`, `TestBusyAndCounting` |
| Backup and restore | Whole node in one file, with an optional passphrase | `TestBackupAndRestore` |
| Privacy | No cookies or third-party requests on public pages, no viewer accounts. Mirrors see the address of whoever they serve, and the pages say so | `TestStudioActionsStayPrivate`, `TestLearnedAddressesStayPublic` |

## What is still missing, most useful first

1. **Proof on real devices:** an iPhone, an Android phone and Tor Browser over a real onion address. iPhones use
   Apple's own HLS player, so they switch mirrors but can't check each piece against the signature.
2. **Live through mirrors:** a livestream comes only from the creator's node, so the uplink caps the audience.
   There is no rewinding while live either.
3. **Automatic captions:** they need a speech model, which is a large optional download.
4. **Channel editors:** letting another person publish to one channel.
5. **Comments from a mirror:** while the creator's node is off, comments can't be read or written.
6. **Other networks:** PeerTube and Mastodon can't follow a RayTube channel (no ActivityPub), and Nostr isn't used.
   A useful Nostr step would be an opt-in note that carries a channel's signed link to more relays. Nothing would depend on it.
7. **Page languages:** the pages are in English only.
8. **Small ones:** password-protected videos, end screens, premieres, a mini player inside the page (picture in
   picture covers most of it), nodes on Windows and macOS, and a load test with many viewers.

## Pages read

- PeerTube: [publish a video](https://docs.joinpeertube.org/use/create-upload-video),
  [watch, share, download](https://docs.joinpeertube.org/use/watch-video),
  [following and redundancy](https://docs.joinpeertube.org/admin/following-instances),
  [moderation](https://docs.joinpeertube.org/admin/moderation), [changelog](https://docs.joinpeertube.org/CHANGELOG)
- YouTube Help: [upload](https://support.google.com/youtube/answer/57407),
  [keyboard shortcuts](https://support.google.com/youtube/answer/7631406),
  [live chat moderation](https://support.google.com/youtube/answer/9826490),
  [chapters](https://support.google.com/youtube/answer/9884579)
