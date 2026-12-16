# OpenBao production profile (E-13)

The operator decision (2026-12-12, R9) is to ship a production OpenBao profile
and wire `ConsumeLease`, not to downgrade leases to receipts. The development
file `platform/docker/docker-compose.vault.yml` remains dev-only.

## What the code does

- `platform/core/pkg/vault/broker.go` is a KV-v2 client. A lease secret is
  written on issue and read+deleted on consume (single use). A missing broker
  keeps the honest `secret_broker_unavailable` refusal; it never returns an
  empty credential.
- The durable `vault_leases` table still owns issue/validate/revoke metadata.
  Consume validates the registry (not revoked, not consumed, not expired)
  before the broker read, then marks `consumed_at`. Revoke deletes the broker
  secret.
- Configuration (`kubonad`):
  - `KUBONA_OPENBAO_ADDR` (or `BAO_ADDR`)
  - `KUBONA_OPENBAO_ROLE_ID` + `KUBONA_OPENBAO_SECRET_ID` (AppRole, preferred)
    or `KUBONA_OPENBAO_TOKEN` / `BAO_TOKEN` for a short-lived token
  - `KUBONA_OPENBAO_SECRET_PREFIX` (default `secret/data/kubona/leases`)

## Start

The service is the `openbao` profile in `platform/docker/compose.prod.yml`
(`profiles: ["openbao"]`), pinned by digest and backed by the `bao-data`
volume mounted at `/openbao/file` (PebbleDB embedded storage; OpenBao 2.7
removed the legacy file backend). It has no baked dev root token or
hardcoded token.

```bash
export KUBONA_OPENBAO_PORT=8200
docker compose --env-file .env -f platform/docker/compose.prod.yml \
  --profile openbao up -d openbao
# The healthcheck reports unhealthy until the instance is initialized and unsealed.
docker exec -e BAO_ADDR=http://127.0.0.1:8200 kubona-prod-openbao-1 bao operator init
```

Store the unseal keys and root token offline (not in `.env`, not in the repo).
Unseal after every restart:

```bash
for key in "$KEY1" "$KEY2" "$KEY3"; do
  docker exec -e BAO_ADDR=http://127.0.0.1:8200 kubona-prod-openbao-1 bao operator unseal "$key"
done
```

## Bootstrap (one time)

```bash
docker exec -e BAO_ADDR=http://127.0.0.1:8200 -e BAO_TOKEN="$ROOT_TOKEN" \
  kubona-prod-openbao-1 sh -c '
    bao secrets enable -path=secret kv-v2 &&
    bao policy write kubona-leases - <<"POLICY"
path "secret/data/kubona/leases/*" { capabilities = ["create","read","update","delete"] }
POLICY
    bao auth enable approle &&
    bao write auth/approle/role/kubona token_policies=kubona-leases token_ttl=1h token_max_ttl=4h
  '
# Read the role/secret ids and put them in .env (never commit .env).
docker exec -e BAO_TOKEN="$ROOT_TOKEN" kubona-prod-openbao-1 \
  bao read -field=role_id auth/approle/role/kubona/role-id
docker exec -e BAO_TOKEN="$ROOT_TOKEN" kubona-prod-openbao-1 \
  bao write -f -field=secret_id auth/approle/role/kubona/secret-id
```

Then set `KUBONA_OPENBAO_ADDR=http://openbao:8200` (compose network name),
`KUBONA_OPENBAO_ROLE_ID`, `KUBONA_OPENBAO_SECRET_ID` and restart `kubonad`.

## TLS

The published listener is loopback-only (`127.0.0.1:8200`), matching the
local-first posture; inside the compose network it listens on `0.0.0.0:8200`
with `tls_disable=true` (loopback-only published port). For a non-loopback
host, terminate TLS at the listener (`tls_disable=false` with cert/key mounted
read-only in a config override) or front it with a WireGuard/SSH tunnel; never
publish 8200 on a public interface. The default profile keeps
`disable_mlock=true` because the container runs read-only with `cap_drop: ALL`
(no `IPC_LOCK`); do not rely on memory locking as a swap mitigation.

## Backup and rotation

- Back up the `bao-data` volume with the ledger backup job.
- Rotate AppRole `secret_id` on a schedule; a stale id fails closed at login.
- Revoking a lease deletes the broker secret immediately; the ledger tombstone
  prevents re-issue.
