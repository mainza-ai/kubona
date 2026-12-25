# BioAlign — governed protein structure alignment & search

BioAlign is Kubona's first biology/structure capability: a bounded, deterministic
C-alpha structural alignment and ranked search rail for PDB/mmCIF protein chains,
with an explicit epistemic gate that **never promotes a computational structural
similarity into an experimental discovery or claim**.

It was researched and integrated after reading Mainza Kangombe's
[“A Guess Is Not a Discovery. That is the Point.”](https://medium.com/@mainza/a-guess-is-not-a-discovery-that-is-the-point-e429da025433),
studying Anthropic's Apache-2.0
[`anthropics/via-align`](https://github.com/anthropics/via-align) research artifact
(v0.3.1, commit `429759f549cd9c59c501ae5212abb82da886b916`), and surveying recent
protein-structure/homology and agentic-discovery literature via the Lacuna research
MCP.

## What it does

- Parses **first-model** protein chains from PDB or mmCIF text, retaining standard
  amino-acid C-alpha coordinates and residue numbering (alternative locations are
  resolved deterministically: blank/`.`/`?` then `A`, then lexical).
- Detects predicted models (AlphaFold / ESMFold / pLDDT markers) and can apply a
  documented **pLDDT Viterbi confidence mask** (two-state path, transition cost 300,
  threshold 62 with deterministic threshold relaxation, ±3 residue run growth; chains
  ≤ 40 residues are not cut).
- Performs clean-room **TM-align-style C-alpha structural alignment**: fragment
  descriptor seeds, iterative Kabsch superposition, free-end-gap dynamic programming,
  TM-score (query- and target-normalised; query-normalised primary), C-alpha RMSD,
  aligned residue count, sequence identity, coverage, aligned blocks and optional
  residue pairs.
- Supports **pairwise alignment** (`mode: "align"`) and **ranked search** against a
  bounded list (`mode: "search"`).
- Never claims a **Z-score, E-value, evolutionary homology probability, or
  experimental discovery**. `algorithm.z_score` is `null`; the result says so.

## Epistemic contract (enforced twice)

Every completed `bio_align` result carries:

```json
{
  "kind": "bio_align",
  "evidence_class": "computational_structure_alignment",
  "experimental_validation": "not_assessed",
  "claimable": false,
  "measured": false,
  "hardware": false,
  "discovery_claim": false
}
```

1. The bridge emits those fields from `platform/kubona/bioalign/pipeline.py`.
2. The Go result decoder (`platform/core/pkg/experimentresult/result.go`) rejects a
   `bio_align` result that claims `claimable=true`, sets `experimental_validation`
   to anything other than `not_assessed`, sets `hardware=true`/`measured=true`,
   omits hits, or returns unsorted hits.
3. The campaign replanner folds a valid result as a computational experiment only
   (`measured=false`, `claimable=false`) and refuses a `claimable=true` payload.

A structural hit is a **computational lead** that requires independent experimental
validation; failure/refutation is useful and preserved as a negative result.

## API

Submit through the standard governed experiment rail (session autonomy, budget
envelope, idempotency, ledger job and signed result receipt all apply):

```http
POST /api/experiments
Authorization: Bearer <token>
Content-Type: application/json

{
  "session_id": "<session-id>",
  "kind": "bio_align",
  "budget_usd": 0.01,
  "spec": {
    "kind": "bio_align",
    "mode": "align",
    "mask_low_confidence": true,
    "include_pairs": false,
    "query": {"id": "1mbo", "format": "cif", "data": "<mmCIF text>"},
    "target": {"id": "1ash", "format": "cif", "data": "<mmCIF text>"}
  }
}
```

For ranked search, use `"mode": "search"` and `"targets": [ ... ]` (1–64 structure
objects, unique ids). Results are written to the job's `result_json` and returned by
the normal job / export rails (`GET /api/jobs/{id}`, experiment-export). MCP agents
call the existing `run_experiment` tool with `kind: "bio_align"`.

### BioAlign Studio (Console)

Open the primary **Bio** dock mode (`/?surface=bio`, also in the command palette) for
the dedicated linked-view workbench:

- **Specimen Bay** — PDB/mmCIF query and align/search target cards, multi-chain
  selectors at preview time, add/remove targets in search mode, byte/residue bounds,
  server-side pLDDT mask toggle, and an explicitly labelled synthetic helix fixture
  (the surface starts empty; nothing is fabricated).
- **Observation Deck — Structure Loom** — an interactive, keyboard-operable SVG
  C-alpha trace (drag orbit, arrows/Home, zoom/reset, Query/Superpose/Target views)
  linked to a residue **Alignment Mosaic** of contiguous pair blocks. Residue hover,
  selection, block chips, aligned/unaligned dimming, and focus readout stay in sync;
  predicted models show a pLDDT preview ribbon (confidence, not function).
- **Evidence Ledger** — lead target metrics (TM-score query/target normalisation,
  Cα RMSD, aligned residues, identity, coverage, ranges), ranked candidate-switching
  in search mode, the three-step **Discovery Ladder** (computed observation →
  falsifiable conjecture → locked/not-assessed experimental finding), editable
  falsifier with copyable **validation brief** (local draft, not a ledger claim),
  saved-observation selector for completed `bio_align` jobs, and disclosures for
  provenance, limits and raw JSON. The UI independently refuses results that
  overclaim `claimable`, `measured`, `hardware`, `discovery_claim`, or a Z-score.
  Preview parse/residue errors disable **Run BioAlign** with inline feedback while
  the server remains the authoritative fail-closed parser. Predicted-model results
  surface the server-side pLDDT mask counts (`kept/total Cα · masked · method`)
  inline. The falsifier draft is deliberately ephemeral (in-memory only) and is
  not written to local/session storage: reload restores the server-persisted
  observation and discards the unrecorded draft. **Save as hypothesis draft**
  explicitly registers the observation + proposed falsifying test through the
  governed session hypothesis rail (`POST /api/sessions/{sid}/hypotheses`,
  `experiment_kind=bio_align`, status `proposed`, source `manual`); it creates
  no claim, discovery, or experimental finding. The button requires a campaign
  session and a non-empty falsifying test.

The generic Experiment Lab (`Cmd/Ctrl+E`) retains a shared BioAlign launcher backed
by the same governed API and primitives.

## Bounds (fail-closed)

| Limit | Value |
|---|---|
| Structure payload per structure | 10 MiB UTF-8 (inline, `gzip_b64`, or tenant CAS `structure_ref`) |
| Total structure payload per run | 32 MiB |
| Targets per run | 64 (`align` / `multimer` / `local_motif` require 1; `msta` requires ≥ 2) |
| Residues per chain | 10 minimum, 2,500 maximum |
| Accepted chains per structure | 64 (protein chains ≥10 residues retained; multi-chain merging via `chains`) |
| `top_k` in search | 1–64 (default 10) |
| Formats | `pdb`, `cif`/`mmcif`, or `auto` (`.gz` supported on upload) |
| Alignment modes | `rigid`, `flexible` (multi-domain hinge), `circular_permutation` (`2M` cyclic DP), `auto` |
| Complex & family modes | `multimer` (quaternary mmTM-score), `local_motif` (3D catalytic triad), `msta` (medoid structural MSA) |
| Alignment work | Rust `bioalign-core` primary engine + deterministic Python fallback (`KUBONA_BIOALIGN_FORCE_PYTHON=1`) |

Malformed JSON, unsupported format, non-protein files, duplicate ids, non-finite
coordinates, missing target, oversized payloads, and multi-chain structures without
an explicit `chain` are refused synchronously (`400`) before dispatch, and again at
the bridge.

## What this is not

- Not a byte-for-byte or algorithmic reproduction of via-align's neural/vector search
  engine, fitted log-odds weights, or calibrated Z-score; those weights and the
  million-chain index are not in this tree.
- No filesystem path inputs or arbitrary executable invocation: inputs are bounded
  inline text, `gzip_b64`, or tenant-scoped CAS `structure_ref` hashes; network
  accession fetch (`/api/bio/fetch`) is disabled by default and requires explicit
  `KUBONA_BIO_ALLOW_FETCH=1` with air-gap off.
- No experimental validation, wet-lab execution, or laboratory notebook claim.
- No ligand/water/nucleic-acid docking, multi-model ensembles, crystallographic
  symmetry expansion, or general remote-homology Z-score calibration.

## Verification

```bash
cargo test --manifest-path platform/crates/bioalign-core/Cargo.toml
cd platform
.venv/bin/python -m pytest tests/test_bioalign.py -q
.venv/bin/python -m pytest bridge/test_bioalign.py -q
.venv/bin/python -m pytest tests/test_mcp_agent_workflows.py tests/test_mcp_catalog.py -q
cd core
go test ./pkg/experimentresult ./pkg/api ./pkg/jobs ./pkg/agents -run 'BioAlign|BioStructure|BioConjecture|SchemaKind|ExperimentKind|Decode|ExperimentResultVersionGate|Replan' -count=1
```

Empirical check against the via-align CC0 examples: 1MBO chain A (153 residues) vs
1ASH chain A (147 residues) gives 139 aligned residue pairs, RMSD 1.98 Å, 15.1%
sequence identity, 90.9% longer-chain coverage, query-normalised TM-score 0.7901
(target-normalised 0.8184). via-align's README reports the same 139 aligned pairs,
91% coverage, RMSD 2.00 Å and 15.1% identity (its own Z-score 17.45 is explicitly
not reproduced here). The tracked CC0 fixtures live under
`platform/tests/fixtures/bioalign/` (`1mbo.cif`, `1ash.cif`, matching SHA-256
hashes and provenance README) and `tests/test_bioalign.py` asserts those metrics,
non-claimability and deterministic replay.

## 2026-12-23 BioAlign v2 engine, governance, and UI upgrade

- **Rust `bioalign-core` accelerator (`platform/crates/bioalign-core/`):** Zero-dependency Edition 2024 Rust crate providing Horn quaternion Kabsch (`det(R)=+1`), rigid TM-align-style DP, `2M` circular permutation DP, order-preserving flexible hinge & multi-domain peeling, local 3D active-site motif triplet hashing, superposition-free `lDDT-Cα`, Dali contact score $S$, empirical length-binned TM calibration, L/D chirality detection, coiled-coil / low-complexity detection, and 20-state 3Di-style geometric alphabet tokenization. Python fallback remains bit-exact testable via `KUBONA_BIOALIGN_FORCE_PYTHON=1`.
- **PAE domain segmentation, multimer & MSTA:** Added AlphaFold/Boltz/AF3 PAE JSON domain segmentation (`pae_json`, `domain_index`), transform-seeded quaternary multimer alignment (`mode=multimer`, resolving homo-oligomer permutation ambiguity), progressive medoid MSTA (`mode=msta`), all-atom Kabsch superposed PDB export (`include_superposed_pdb`), orthogonal Needleman-Wunsch sequence alignment (`include_sequence_alignment`), and RO-Crate JSON / FASTA downloads.
- **Tenant CAS, opt-in fetch, typed bio conjectures & manuscript honesty:** Added tenant-scoped gzip CAS structure storage (`/api/bio/structures`), fail-closed air-gap-gated opt-in RCSB/AFDB accession fetch (`/api/bio/fetch`, disabled unless `KUBONA_BIO_ALLOW_FETCH=1`), typed biological conjecture lifecycle (`/api/bio/conjectures`, failing closed on unattested wet-lab promotion + dual-use biosecurity screening), BioAlign Table D & structural-biology copy in manuscript composer (eliminating H2/PySCF leakage), and wet-lab overclaim blocking in `manuscript_verify.go`.
- **Console performance & opt-in sandbox recipe:** Cached structure previews + jump-ahead mmCIF `_atom_site` parser + memoized uncontrolled structure inputs + `.pdb/.cif/.gz` & PAE file uploads, fixed multi-lab logout/switch session clearing, and added opt-in isolated `platform/docker/Dockerfile.bioalign-engines` (disabled by default; preserves GPL-3.0 and gVisor isolation boundaries).
