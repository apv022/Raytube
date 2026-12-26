# Preparing a RayTube host for Sol 0.3.39

This is an offline publisher handoff. No official Sol channel has been established
here. The human-started Linux workflow publishes the existing attested CLI
archives. It does not publish these additional files. Leave the current release,
installer and personal CLI updater in place.

## Scope

These optional packages are for **new** plain Linux installations of `raytube`.
They open Watch at `/` and keep state in Sol's existing `SOL_APP_DATA` directory.
They do not declare `paired_ui`, include a Studio configuration, enable a public
listener or grant an editor access. Leave `raytube-studio` and existing managed
libraries on the documented [service path](../README.md#managed-studio-on-a-paired-linux-computer).
Sol 0.3.39 skips both the launcher and any RayTube install containing
`studio-config.json`, which carries the original library location and device
selection. Never remove that file to make an update appear.

## Publisher checklist

Use Linux, Go as pinned in go.mod, jq, GNU tar, and the reviewed `solpublish`
tool from Sol 0.3.39. Work on a clean release checkout. The version in
`app.json` must match the intended new tag. Run `make test`,
`scripts/test-install.sh`, `scripts/test-publish.sh` and
`scripts/test-sol-host-release.sh` with Sol 0.3.39 on PATH. The last test
generates its own temporary keys, installs under a temporary profile and checks
the managed-install exclusion. Set `SOL` and `SOLPUBLISH` to absolute tool paths
if needed.

1. The publisher must confirm the app-specific Sol signing fingerprint through
   an independently authenticated path and retain its corresponding key
   offline. Never derive trust from a GitHub download, a video channel key or
   a test run. Without a confirmed fingerprint stop here.
2. Build in a new directory outside the checkout. The script creates canonical
   uncompressed Linux packages using only the host binary, icon and manifest.
   The manifest declares `github-channel`, `sol-app`, `apv022/Raytube` and the
   specified public fingerprint. Review the exact source, both binary digests
   and reproducibility on a trusted builder before signing.
3. On the signing machine use a matching trusted checkout and tools. Set
   `HISTORY` to the most recent authenticated `sol-channel.bin`. Use `--first`
   only for the confirmed initial channel release. A lost prior record is a
   reason to recover it before proceeding. The key file must be private (0600)
   and outside the staging directory. The script makes no migration or
   automatic rollback claims.

```sh
scripts/sol-host-release.sh stage "$PUBLISHER" "$OUT"
scripts/sol-host-release.sh sign "$PUBLISHER" "$OUT" "$HISTORY" "$KEY_FILE"
scripts/sol-host-release.sh verify "$PUBLISHER" "$OUT" "$HISTORY"
```

4. Hold publication until the release owner has approved the fingerprint,
   source commit, release provenance and signed channel rollout. The release
   workflow must first support verifying and including these three additional
   files in the same reviewed draft before it becomes Latest. Keep the
   original Sigstore assets and checks. Each subsequent Latest release needs
   a new signed record and matching packages.

   - `sol-channel.bin`
   - `raytube-sol-linux-amd64.tar`
   - `raytube-sol-linux-arm64.tar`

5. Verify the downloaded files from that exact release again. Only then give
   owners the matching `sol app bootstrap raytube apv022/Raytube …` line from
   `verify`, including its per-platform digest. Owners must independently
   verify the publisher before installation. After installation, check
   `sol do raytube.status --json` and confirm the expected data path and
   public-listener setting.

Before upgrades, back up the library and rehearse restore. Check
`sol update --apps --check`, then run `sol update --apps` to update eligible
local apps. For RayTube alone use `sol update --app raytube`. A binary
rollback with `sol do sol.apps.rollback --id raytube` leaves data in place.
Use it only if the previous binary can safely read the current library.
Restore from the verified backup for incompatible migrations. Stop future
checks with `sol app revoke-updates raytube INSTALLED_VERSION`.
