#!/usr/bin/env bash
# Verify Docker daemon memory headroom before launching Kubona compose stack (D2).
# Refuses silently under-provisioned Docker Desktop VMs (default floor: 6144 MiB).
set -euo pipefail

MIN_MIB="${KUBONA_MIN_DOCKER_RAM_MIB:-6144}"

if ! command -v docker >/dev/null 2>&1; then
  echo "ensure-docker-ram: docker CLI is not installed" >&2
  exit 1
fi

MEM_BYTES="$(docker info --format '{{.MemTotal}}' 2>/dev/null || echo 0)"
if ! [[ "$MEM_BYTES" =~ ^[0-9]+$ ]] || [[ "$MEM_BYTES" -le 0 ]]; then
  echo "ensure-docker-ram: unable to query Docker daemon memory (is Docker running?)" >&2
  exit 1
fi

MEM_MIB=$((MEM_BYTES / 1024 / 1024))
if [[ "$MEM_MIB" -lt "$MIN_MIB" ]]; then
  echo "ensure-docker-ram: Docker daemon has ${MEM_MIB} MiB RAM; minimum required is ${MIN_MIB} MiB." >&2
  echo "ensure-docker-ram: increase Docker Desktop -> Settings -> Resources -> Memory to at least $((MIN_MIB / 1024)) GB." >&2
  exit 1
fi

echo "ensure-docker-ram: ok (${MEM_MIB} MiB available >= ${MIN_MIB} MiB minimum)"
