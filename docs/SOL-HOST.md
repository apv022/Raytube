# Sol 0.3.39 Linux host release

Only the repository owner starts or reruns **Release RayTube** on master. No official RayTube Sol
publisher is enrolled here yet. Until enrollment, leave **sol_sign** off and **sol_record**
blank and the existing attested CLI release path stays available.

## Scope

These optional packages are for **new** plain Linux installations of `raytube`.
They open Watch at `/` and keep state in Sol's existing `SOL_APP_DATA` directory.
They do not declare `paired_ui`, include a Studio configuration, enable a public
listener or grant an editor access. Leave `raytube-studio` and existing managed
libraries on the documented [service path](../README.md#managed-studio-on-a-paired-linux-computer).
Sol 0.3.39 skips both the launcher and any RayTube install containing
`studio-config.json`, which carries the original library location and device
selection. Never remove that file to make an update appear.

## Owner checklist

1. Independently authenticate RayTube's app-specific Sol publisher fingerprint.
   Keep an encrypted offline backup of its signing key, mode 0600. Never use a video channel key,
   disposable test key or a key supplied by a download. Commit the next
   version in `app.json`, matching release notes and a reviewed
   `.github/sol-channel.json` to master. Example for first enrollment only:

   ```json
   {"publisher":"<confirmed channel fingerprint>","previous":"first"}
   ```

   For later releases replace `first` with the lowercase SHA-256 of your
   archived, verified previous `sol-channel.bin`. Keep the publisher unchanged.
   CI compares this digest to the last stable release and verifies its
   signature, repository, sequence and version against the new record.
   Recover a missing prior record before proceeding. Never restart the chain.

2. Choose **one** signing path.

   **Protected GitHub signing.** Configure repository variable
   `RAYTUBE_PUBLISHER` to match the reviewed fingerprint. Create the
   `sol-publisher` environment with required review and a deployment rule
   limited to protected master. Store the existing Sol channel key file
   as single-line base64 in the environment secret `SOL_CHANNEL_KEY_B64`.
   Never put that secret in workflow inputs, repository variables or logs.
   Only enable this mode if the environment can enforce those restrictions.
   GitHub's hosted signer can read the private key during signing.

   Start the manual workflow with **sol_sign** checked and **sol_record**
   blank. Review the exact master commit, publisher and previous digest
   before approving the protected job. Its runner builds only the pinned
   Sol verifier, rechecks the source ledger and signs both Linux packages.
   For post-release verification use the same public fingerprint and prior
   record as below. Skip the offline signing commands.

   **Offline signing.** Leave **sol_sign** unchecked. On a clean checkout of that exact green master commit, use Linux, Go as
   pinned in go.mod, jq, GNU tar and the reviewed Sol 0.3.39 `solpublish`
   binary. Set `OUT` to a new directory outside the checkout. For a subsequent
   release set `PREVIOUS_RECORD` to the archived file. Review the executable
   digests and take the packages to the offline signer with a trusted copy
   of this checkout. Set `KEY_FILE` only there.

   ```sh
   pin=$(jq -er .publisher .github/sol-channel.json)
   history=$(jq -er .previous .github/sol-channel.json)
   if [ "$history" = first ]; then history=--first; else
     test "$(sha256sum "$PREVIOUS_RECORD" | cut -d' ' -f1)" = "$history" || exit 1
     history=$PREVIOUS_RECORD
   fi
   scripts/sol-host-release.sh stage "$pin" "$OUT"
   scripts/sol-host-release.sh sign "$pin" "$OUT" "$history" "$KEY_FILE"
   scripts/sol-host-release.sh verify "$pin" "$OUT" "$history"
   base64 -w0 "$OUT/sol-channel.bin"
   ```

3. For offline signing, paste only the public base64 record into **sol_record**.
   For both paths CI rebuilds the canonical host packages
   including `source-commit.txt` and verifies the owner-signed record against
   those bytes. It attests both `raytube-sol-linux-{amd64,arm64}.tar` files,
   `sol-channel.bin` and the existing CLI archives together. Before making
   the draft Latest, the publish job verifies the exact source and workflow
   attestations and every draft asset digest. A failed check may leave a
   private draft. Inspect it before retrying. The release script refuses
   an existing tag or draft.

4. Download and verify the three SDK assets again using the same `verify`
   command and checkout. Then distribute its matching
   `sol app bootstrap raytube apv022/Raytube …` line with the per-platform
   digest. Owners should confirm the publisher independently before installation,
   then check `sol do raytube.status --json` for the data path and public setting.

## Rehearsal and upgrades

Run `make test`, `scripts/test-install.sh`, `scripts/test-publish.sh`,
`scripts/test-sol-host-release.sh` and `scripts/test-sol-draft.sh` with Sol
0.3.39 on PATH. Set `SOL` and `SOLPUBLISH` to absolute tool paths if needed.
The SDK tests use disposable keys and mock GitHub calls. They never dispatch
a workflow or use production signing authority.

Before upgrades, back up the library and rehearse restore. Check
`sol update --apps --check`, then run `sol update --apps` to update eligible
local apps. For RayTube alone use `sol update --app raytube`. A binary
rollback with `sol do sol.apps.rollback --id raytube` leaves data in place.
Use it only if the previous binary can safely read the current library.
Restore from the verified backup for incompatible migrations. Stop future
checks with `sol app revoke-updates raytube INSTALLED_VERSION`.
