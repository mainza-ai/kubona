#!/usr/bin/env python3
"""Validate kubona-cbom.cdx.json against CycloneDX 1.7 JSON Schema."""
from __future__ import annotations
import json, sys, urllib.request
from pathlib import Path

HERE = Path(__file__).resolve().parent
CACHE = HERE / ".schemas"

def load(name: str) -> dict:
    CACHE.mkdir(exist_ok=True)
    p = CACHE / name
    if not p.exists():
        url = f"https://raw.githubusercontent.com/CycloneDX/specification/master/schema/{name}"
        urllib.request.urlretrieve(url, p)
    return json.loads(p.read_text())

def main() -> int:
    try:
        import jsonschema
        from referencing import Registry, Resource
        from referencing.jsonschema import DRAFT7
    except Exception as e:
        print("jsonschema/referencing not available:", e, file=sys.stderr)
        return 2
    bom_schema = load("bom-1.7.schema.json")
    defs_schema = load("cryptography-defs.schema.json")
    registry = Registry().with_resources([
        ("http://cyclonedx.org/schema/bom-1.7.schema.json", Resource.from_contents(bom_schema, default_specification=DRAFT7)),
        ("http://cyclonedx.org/schema/cryptography-defs.schema.json", Resource.from_contents(defs_schema, default_specification=DRAFT7)),
        ("bom-1.7.schema.json", Resource.from_contents(bom_schema, default_specification=DRAFT7)),
        ("cryptography-defs.schema.json", Resource.from_contents(defs_schema, default_specification=DRAFT7)),
    ])
    bom = json.loads((HERE / "kubona-cbom.cdx.json").read_text())
    validator = jsonschema.Draft7Validator(bom_schema, registry=registry)
    errors = sorted(validator.iter_errors(bom), key=lambda e: list(e.path))
    if errors:
        for e in errors[:50]:
            print("SCHEMA ERROR:", "/".join(map(str, e.path)), "->", e.message)
        print(f"{len(errors)} validation error(s)")
        return 1
    # Additional integrity checks beyond schema
    refs = [c.get("bom-ref") for c in bom["components"]]
    assert len(refs) == len(set(refs)), "duplicate bom-ref"
    for c in bom["components"]:
        assert c["type"] == "cryptographic-asset"
        assert c["cryptoProperties"]["assetType"] in ("algorithm", "protocol", "related-crypto-material", "certificate")
        assert c.get("evidence", {}).get("occurrences"), f"no evidence for {c['name']}"
    print(f"VALID CycloneDX {bom['specVersion']} CBOM: {len(bom['components'])} cryptographic assets, {sum(len(c['evidence']['occurrences']) for c in bom['components'])} file:line evidence anchors")
    return 0

if __name__ == "__main__":
    raise SystemExit(main())
