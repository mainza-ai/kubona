# Release procedure

## Preconditions

- The release commit is on `main` and its full `ci.yml` run is green,
  including the Console browser/scale/colour/theme/bundle gates and the
  wiki/repo-counts checks.
- `platform/uv.lock` is current (`uv lock --check`); the bridge image is
  built from that lock.
- A signed tag exists (for example `v0.3.0`).
- GHCR package creation is allowed for the repository's `GITHUB_TOKEN`.
- The release workflow has `contents: write`, `packages: write`,
  `id-token: write`, and `actions: read`.

## Dry run (no tag, no push)

```bash
scripts/release-dry-run.sh
```

This refuses a dirty tree, runs the counts/wiki/secret/compose checks, builds
the production images (`kubonad`, `console`, `bridge`, `mcp`), verifies OCI
labels, and prints their local IDs and SHA-256 digests. It does not tag, push,
sign, or create a release. Use it before cutting the signed tag.

## Cut a release

```bash
git checkout main
git pull --ff-only
git tag -s v0.3.0 -m "Kubona v0.3.0"
git push origin v0.3.0
```

The `Release` workflow then:

1. Refuses unless the tag commit is on `origin/main`, its `ci.yml` run is
   `success`, and **`git verify-tag` accepts the tag's cryptographic
   signature** (unsigned or lightweight tags are rejected).
2. Builds `kubonad`, `console`, `bridge`, and the slim `mcp` gateway for
   `linux/amd64`, with OCI revision/version/created/source labels stamped from
   the build args.
3. Pushes `ghcr.io/<owner>/<repo>/{kubonad,console,bridge,mcp}:<tag>` and
   `:sha-<commit>` with BuildKit provenance and SBOM attestations.
4. Signs each image digest keyless with cosign and co-signs the release
   manifest (version, commit, image tags, CBOM digest) with **ML-DSA-65 +
   SLH-DSA-SHA2-128s** via `scripts/pqc-sign-release.py`. The workflow refuses
   to publish if the repository secrets `PQC_MLDSA_PRIVATE_KEY` or
   `PQC_SLHDSAPRIVATE_KEY` are missing; the signed manifest and bundle attach
   to the GitHub release and verify offline with the script. Both repository
   secrets are configured (2026-12-16); no `main` release tag has been cut on
   this develop-only hardening branch yet.
5. Creates a GitHub release for the tag.

`workflow_dispatch` takes an existing tag; tag push is the normal path.

## Verify a release

```bash
IMAGE=ghcr.io/mainza-ai/kubona/kubonad:v0.3.0
cosign verify "$IMAGE" \
  --certificate-identity-regexp 'https://github.com/mainza-ai/kubona/.github/workflows/release.yml@refs/.*' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

docker buildx imagetools inspect "$IMAGE"
```

The provenance and SBOM attestations ride with the image; `cosign
verify-attestation` checks them. The console image carries
`NEXT_PUBLIC_KUBONA_VERSION` from the tag; the Go image carries `VERSION`.

## Archival manuscript and checkpoint co-signatures

```bash
# Sign a manuscript/RO-Crate export directory (manifest + dual signature bundle)
kubonad manuscript-export --db /abs/kubona.db --session SESSION --out /abs/export \
  --mldsa-key /secure/mldsa.key --slhdsa-key /secure/slh.key --archival-kid archive-1
# Offline verification (pinning both public keys is authoritative)
kubonad archive-verify --dir /abs/export \
  --mldsa-pub /secure/mldsa.pub --slhdsa-pub /secure/slh.pub

# Attach an archival SLH-DSA co-signature to a transparency checkpoint
kubonad transparency --db /abs/kubona.db --checkpoint --slhdsa-key /secure/slh.key \
  --anchor-out /secure/checkpoint.json
kubonad transparency --db /abs/kubona.db --anchor-check /secure/checkpoint.json \
  --slhdsa-pub /secure/slh.pub
```

Legacy checkpoint anchors without the optional SLH-DSA co-signature still
verify; pinning `--slhdsa-pub` requires the co-signature and matching key.

HTTP RO-Crate ZIP and Zenodo deposit bundle endpoints include the same
`archive-manifest.json` + `archive-signatures.json` sidecar when both
`KUBONA_ARCHIVAL_MLDSA_KEY` and `KUBONA_ARCHIVAL_SLHDSA_KEY` (0600 PEM paths)
are configured (`KUBONA_ARCHIVAL_KID` optional); configuring only one key
fails closed (`500`) rather than silently returning an unsigned archive.
Verify the emitted ZIP offline with `kubonad archive-verify --dir <extracted>
--mldsa-pub ... --slhdsa-pub ...`.

## External witness submission

```bash
# Independent witness host (separate trust domain):
kubonad witness serve --state /abs/witness-state.json --listen 127.0.0.1:8099 \
  --keyring /secure/witness-keyring.json
# Log host: submit the signed checkpoint and pin the witness public key:
kubonad transparency --db /abs/kubona.db --checkpoint \
  --witness-url https://witness.example.internal \
  --witness-pub HEX_WITNESS_ED25519_PUBKEY \
  --witness-receipt-out /secure/witness-receipt.json
```

The witness refuses rollback, same-size equivocation, and growth without a
valid consistency proof; receipts are dual-signed and verified offline against
the pinned witness key.

## Notes

- The release workflow only runs on tags. The regular push/PR gate still
  runs on `main` and `develop`.
- If the tag is moved or deleted, the release is not automatically rewritten;
  delete and recreate it deliberately.
- The rate-card contract is validated at daemon startup; a stale card still
  blocks a release's runtime even if the image built.
