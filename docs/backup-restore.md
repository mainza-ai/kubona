# Ledger backup and restore

The ledger is one SQLite WAL database (`~/.kubona/kubona.db` by default, or
`--db /abs/path`). It is the money and provenance authority; a backup that
has not been verified is not a backup.

## Backup (online, daemon may keep running)

```bash
# Absolute paths only. The command refuses relative paths and never
# overwrites an existing output.
kubonad backup \
  --db /home/kubona/.kubona/kubona.db \
  --out /backups/kubona-$(date -u +%Y%m%dT%H%M%SZ).db
```

The command uses SQLite `VACUUM INTO` for a consistent snapshot, opens the
copy read-only, runs `VerifyChain`, and prints:

```
backup: /backups/kubona-20261029T180000Z.db
size: 123456
sha256: <hex>
chain: clean
```

Any non-zero exit means the copy is not trustworthy. Do not ship it.

If the command reports `chain fault(s)` (for example legacy events with
`prev_hash=""`), the SQLite snapshot may still be consistent
(`PRAGMA integrity_check = ok`) but it is **forensic, not a verified restore
source**. Preserve it, record the fault count, and resolve the chain before
using it for restore. FK quarantine can still proceed because it is
transactional and preserves every row in `_fk_orphans`, but state the caveat
in the operator log.

## Encrypted backups (current posture)

The local stack requires backup encryption by default
(`KUBONA_BACKUP_REQUIRE_ENCRYPTION=1`). Two writer formats are supported, with
the **hybrid envelope preferred** (and used by the current live deployment):

- **Hybrid `.kbenv` (preferred):** set `KUBONA_BACKUP_HYBRID_RECIPIENTS` to the
  public recipients JSON file path or inline JSON (see below). Uses chunked
  X25519+ML-KEM-768 / HKDF-SHA384 / AES-256-GCM envelopes with a sealed private
  recipient key kept off-host (0600).
- **Legacy classical `age`:** set `KUBONA_BACKUP_AGE_RECIPIENT` (an
  `age1...` recipient). `age` v1 is classical X25519 and remains supported for
  migration/decrypt compatibility only.

If both recipient variables are set, the hybrid envelope takes precedence. If
you deliberately accept plaintext same-host backups, set
`KUBONA_BACKUP_PLAINTEXT_ACK=1` as an explicit residual-risk waiver (preflight
and backup-status warn rather than silently accepting). Private key material
lives **outside the repository and outside the backup volume**:

```
~/.kubona/backup-age.key              (0600, legacy age identity)
/secure/backup-1.key.json             (0600, sealed hybrid recipient key)
```

Copy private keys off-host now. Without them, encrypted backups cannot be
restored; the daemon never needs the private key (only public recipients are
configured for writing). The pre-encryption plaintext artifacts were verified
against the live ledger, then removed after the first encrypted backup
restored clean.

Restore from the newest encrypted artifact:

```bash
docker run --rm \
  -v kubona-prod_kubona-backups:/backups:ro \
  -v "$HOME/.kubona/backup-age.key:/key:ro" \
  -v "$PWD/scripts:/scripts:ro" --entrypoint bash kubona/kubonad:prod \
  -c 'KUBONAD_BIN=/usr/local/bin/kubonad KUBONA_AGE_IDENTITY=/key \
      bash /scripts/backup-restore-check.sh /backups'
```

`kubonad backup-status` reports the detected artifact format (`hybrid-envelope`
for `.kbenv`, `age-encrypted` for `.age`); `preflight` and the backup
healthcheck fail if the newest artifact is plaintext while encryption is
required. Use `--verify-decrypt` with `--envelope-key-file` (hybrid) or
`--age-identity` (legacy age) to prove full decrypt/authentication.

## Prove the scheduled file restores

`kubonad restore-drill` snapshots the live ledger and proves that round-trip;
it does **not** read the backup volume. The acceptance check for the scheduled
artifact is:

```bash
docker run --rm -v kubona-prod_kubona-backups:/backups:ro \
  -v "$PWD/scripts:/scripts:ro" --entrypoint bash kubona/kubonad:prod \
  -c 'KUBONAD_BIN=/usr/local/bin/kubonad bash /scripts/backup-restore-check.sh /backups'
```

It selects the newest `*.backup-*` artifact, runs `kubonad verify`, restores it
into a scratch ledger with `restore --apply`, and verifies the restored chain.
An encrypted artifact refuses unless `KUBONA_AGE_IDENTITY` is supplied (the
script decrypts first). This proves the file an operator would actually reach
for is readable; it is not a substitute for retention/off-host tests.

## Off-host copy

Copy the verified file and its printed sha256 to storage outside the host.
Recompute the hash after transfer:

```bash
sha256sum /backups/kubona-*.db
```

Encrypt at rest if the storage is shared (for example `age` or `gpg`). The
ledger contains spend, tenant, and provenance records.

## Restore

Restore is a two-step command. The default is a dry run; `--apply` refuses
while the daemon holds the state lock.

```bash
# Dry run: verify the source and show what would move.
kubonad restore \
  --from /backups/kubona.db.backup-20261031T030000Z \
  --db /home/kubona/.kubona/kubona.db

# Stop the daemon, then apply.
systemctl stop kubonad
kubonad restore \
  --from /backups/kubona.db.backup-20261031T030000Z \
  --db /home/kubona/.kubona/kubona.db \
  --apply
systemctl start kubonad
curl -fsS http://127.0.0.1:8080/api/ready
```

`--apply` verifies the source chain and `PRAGMA integrity_check`, stages the
copy in the target directory, atomically renames it into place, and verifies
the installed ledger again. The current database and its WAL/SHM sidecars
are moved to `<db>.pre-restore-<UTC>/ledger.db` (never deleted). If the
installed copy fails verification, the command restores the preserved state.

The command exits non-zero and changes nothing when the source is faulted,
the daemon lock is held, the paths are relative, or source and target are
the same. Do not start the daemon on a faulted ledger; keep the preservation
directory and escalate.

## Hybrid envelope backups (preferred format)

```bash
export KUBONA_SECRET_KEY=$(openssl rand -hex 32)   # seals the private recipient key
kubonad envelope keygen --kid backup-1 \
  --key-file /secure/backup-1.key.json --recipients-file /secure/backup-1.recipients.json
# Then set in .env (or mount the public recipients file):
#   KUBONA_BACKUP_HYBRID_RECIPIENTS=/secure/backup-1.recipients.json
```

When `KUBONA_BACKUP_HYBRID_RECIPIENTS` is set, `backup-loop.sh` writes
`*.kbenv` (chunked X25519+ML-KEM-768 hybrid envelope, streaming, bounded
memory) instead of `.age`; it takes precedence over the legacy age recipient.
Restore/decrypt with:

```bash
kubonad envelope decrypt --in /backups/kubona.db.backup-<ts>.kbenv \
  --out /scratch/kubona.db --key-file /secure/backup-1.key.json
kubonad backup-status --dir /backups --verify-decrypt \
  --envelope-key-file /secure/backup-1.key.json
KUBONA_BACKUP_ENVELOPE_KEY=/secure/backup-1.key.json \
  scripts/backup-restore-check.sh /backups
```

`backup-restore-check.sh` decrypts `.kbenv` with
`KUBONA_BACKUP_ENVELOPE_KEY` and legacy `.age` with `KUBONA_AGE_IDENTITY`
before running `kubonad verify`, `restore --apply`, and verifying the restored
chain. The private key stays off-host (mounted read-only for the drill); never
copy it into the state or backup volumes.

Migrating an existing live backup loop: generate the hybrid key/recipients
off-host, make the public recipients JSON readable inside the backup
container (copy it to the existing state volume, for example
`/home/kubona/.kubona/backup-1.recipients.json` — public material only — or
pass inline JSON), set `KUBONA_BACKUP_HYBRID_RECIPIENTS` on the `backup`
service, keep the existing `kubona-backups` volume, and restart the backup
profile. Keep the sealed private key off-host (0600, mounted read-only only
for decrypt/restore verification). New backups are `.kbenv`; old `.age` files
stay readable/restorable.

Legacy plaintext/`age` backups remain readable; `backup-status` verifies the
envelope header, `.sha256` receipt, and (with `--verify-decrypt`) full
decrypt/authentication.

## Scheduled backups

`compose.prod.yml` includes an opt-in `backup` profile (`profiles: ["backup"]`):

```bash
# In .env (choose at least one recipient; hybrid preferred):
#   KUBONA_BACKUP_HYBRID_RECIPIENTS=/secure/backup-1.recipients.json
#   KUBONA_BACKUP_AGE_RECIPIENT=age1...     # legacy age only; required unless waived
#   KUBONA_BACKUP_REQUIRE_ENCRYPTION=1      # default; fail closed if no recipient/waiver
docker compose --env-file .env -f platform/docker/compose.prod.yml \
  --profile backup up -d
```

The backup loop runs `kubonad backup`, encrypts with the hybrid envelope when
`KUBONA_BACKUP_HYBRID_RECIPIENTS` is set or with legacy `age` otherwise
(plaintext refuses unless `KUBONA_BACKUP_PLAINTEXT_ACK=1` is explicitly set),
writes a sha256 receipt, and keeps the newest `KUBONA_BACKUP_KEEP` artifacts
(default 7). `kubonad backup-status` verifies the envelope header and the
`.sha256` receipt (with `KUBONA_BACKUP_REQUIRE_INTEGRITY=1` by default in
compose, a missing receipt fails closed). It ignores an in-flight plaintext
sibling while `backup-loop.sh` is encrypting. For full cryptographic
decrypt/authentication of the newest backup, run:

```bash
# Hybrid .kbenv (preferred):
kubonad backup-status --dir /backups --max-age 26h \
  --verify-decrypt --envelope-key-file /secure/backup-1.key.json
# Legacy .age:
kubonad backup-status --dir /backups --max-age 26h \
  --verify-decrypt --age-identity /run/secrets/backup-age.key
```

`kubonad restore` accepts a plaintext verified backup; decrypt an `.age`
artifact first:

```bash
age -d -i /secure/kubona-backup.key \
  /backups/kubona.db.backup-20261031T030000Z.age > /tmp/restore.db
kubonad restore --from /tmp/restore.db --db /home/kubona/.kubona/kubona.db
``` A failed backup leaves the previous verified copy in place and
records `.last-failure`. The healthcheck runs:

```bash
kubonad backup-status --dir /backups --max-age 26h
```

It is unhealthy when no backup exists or the newest is older than the age
budget. The backup directory is the `kubona-backups` volume; copy its
encrypted artifacts off-host as part of the retention policy.

For the quarterly encrypted off-host proof, use a genuinely separate mount
and the age identity:

```bash
kubonad offhost-drill --db /abs/kubona.db --offhost-dir /mnt/offhost \
  --age-recipient age1... --age-identity /secure/kubona-backup.key
```

It verifies the live backup chain, encrypts into the off-host mount, decrypts
the off-host artifact, restores to scratch, compares
`sessions/jobs/ledger_events/claim_records`, and prints the encrypted artifact
sha256. The command refuses an unverified/faulted backup; it never copies an
unverified database.

## Manual recovery fallback

If the CLI is unavailable, the previous shell procedure is still documented
here as an emergency fallback: stop the daemon, move the live DB and sidecars
aside, copy the verified backup, remove stale sidecars, run `kubonad verify`,
then start the daemon. Prefer the command path because it verifies before and
after the swap and performs rollback on failure.

## Retention and cadence

- Back up at least daily, and before any migration or release.
- Keep a minimum of 7 daily and 4 weekly verified copies.
- Record the sha256 and verification result in the operator log.
- Test a restore monthly. A backup that has never been restored is a hope,
  not a recovery plan.

## Foreign-key orphan audit (before enabling enforcement)

`PRAGMA foreign_key_check` is read-only and does not take the writer lock:

```bash
kubonad fk-audit --db /home/kubona/.kubona/kubona.db
kubonad fk-audit --db /home/kubona/.kubona/kubona.db --json
```

Exit 0 means clean, 1 means orphan rows were found (the report names the
table, rowid, parent, and fkid), 2 is a usage error. Run this on every
restored copy and before a release that turns on FK enforcement. Do not
enable `PRAGMA foreign_keys=ON` while orphans exist; inserts will start
failing on rows the migration should have repaired first.

## FK orphan repair plan (dry run)

`fk-audit` finds the rows; `fk-repair-plan` classifies them without touching
anything:

```bash
kubonad fk-repair-plan --db /home/kubona/.kubona/kubona.db
kubonad fk-repair-plan --db /home/kubona/.kubona/kubona.db --json
```

It groups orphans into `content` (`chat_messages`), `spend` (`jobs`, `loops`),
and `unknown`, prints counts, and exits 1 when action is needed. It never
deletes or re-parents a row. Jobs and loops may carry reservations or mandate
references, so they need manual review. Take a verified backup first; the
actual quarantine/delete is an explicit operator action.

## Quarantine (explicit apply)

```bash
# Dry run: prints counts, writes nothing.
kubonad fk-quarantine --db /home/kubona/.kubona/kubona.db

# Apply: copies each full row to _fk_orphans, then deletes it from the live
# table in one transaction. Refuses unknown tables. Does not enable FK.
kubonad fk-quarantine --db /home/kubona/.kubona/kubona.db --apply
```

Stop the daemon first (the writer lock is exclusive), take a verified backup,
and inspect the dry run. Jobs/loops keep their spend, estimate, and mandate
fields in `_fk_orphans.row_json`; nothing is discarded. After a clean
`fk-audit`, FK enforcement can be considered.

## Production startup gate

With `KUBONA_ENV=production` (or the explicit `KUBONA_FK_ENFORCE=1`),
`kubonad` opens SQLite with `_foreign_keys=on` and runs
`PRAGMA foreign_key_check` before serving. If any orphan exists, it refuses
to start and names the repair:

```
ledger has N foreign-key orphan row(s) [...]: repair with
`kubonad fk-quarantine --apply` after a verified backup, then restart
```

This is deliberate: enforcement without the audit would only fail later,
on the first insert, with an opaque constraint error. The development/test
open path stays permissive so the audit, plan, and quarantine tools can
run against the broken ledger.

## Retention pruner

```bash
# Dry run: prints would-delete lines, removes nothing.
kubonad backup-prune --dir /backups

# Apply: only files named *.backup-YYYYMMDDTHHMMSSZ are candidates.
kubonad backup-prune --dir /backups --apply
```

Defaults keep the newest 7 backups, the newest backup per UTC day for 7
days, and the newest backup per ISO week for 4 weeks. Directories, symlinks,
and unparseable names are never touched; an all-zero retention set is refused.
Use `--now RFC3339` for a restore drill or a replay.

## Schema upgrades

The ledger records `schema_migrations` and refuses a database written by a
newer binary. When an older schema is opened, the daemon takes a verified
`VACUUM INTO` snapshot at `<db>.pre-migration-<UTC>` before any migration;
a failed snapshot or chain verification refuses the upgrade. The snapshot is
the rollback point for that upgrade. Future migrations must append a version
and keep the same fail-closed behavior.

Take a fresh verified backup before every upgrade as an independent control.
Do not restore a backup over a running daemon.
