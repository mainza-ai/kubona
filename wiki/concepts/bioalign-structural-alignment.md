---
type: concept
name: BioAlign Governed Structural Alignment
date: 2026-12-24
updated: 2026-12-24
tags: [bioalign, structural-biology, rust, epistemic-governance, kubona]
sources: [source-architecture-paper, source-gap-analysis-plan]
status: adopted
---

# BioAlign Governed Structural Alignment

**Design thesis.** Structural similarity between two protein backbones is a
*computational lead*, never an experimental discovery or validated biological claim.
BioAlign extends Kubona's shared governance, provenance, and fail-closed verification
kernel into structural biology without relaxing any epistemic bar
([[epistemic-continuum-and-ontology]], [[provenance-and-reproducibility]],
[[integration-topology-and-licence-discipline]]).

Inspiration and reference comparison include Mainza Kangombe's *"A Guess Is Not a
Discovery. That is the Point."* and Anthropic's Apache-2.0
[`anthropics/via-align`](https://github.com/anthropics/via-align) (v0.3.1, commit
`429759f549cd9c59c501ae5212abb82da886b916`). Kubona implements an independent,
clean-room structural alignment stack under Apache-2.0 rather than vendoring external
neural weights or Z-score tables.

## Epistemic invariants (fail-closed at every boundary)

Every `bio_align` outcome carries:

- `evidence_class: "computational_structure_alignment"`
- `experimental_validation: "not_assessed"`
- `claimable: false`, `measured: false`, `hardware: false`, `discovery_claim: false`
- `algorithm.z_score: null` (no fabricated evolutionary homology Z-score or E-value)

These invariants are enforced independently at three layers:

1. **Python bridge (`platform/kubona/bioalign/pipeline.py`):** produces bounded,
   deterministic outputs and refuses malformed, oversized, or non-protein inputs.
2. **Go result decoder & replanner (`platform/core/pkg/experimentresult/result.go`):**
   refuses any `bio_align` payload asserting `claimable=true`, `measured=true`,
   `hardware=true`, `discovery_claim=true`, or non-`not_assessed` validation.
3. **Manuscript verification (`platform/core/pkg/api/manuscript_verify.go`):**
   `lintManuscriptBioOverclaims` blocks publication signoff if prose asserts wet-lab
   validation from computational `bio_align` runs, while pure-BioAlign manuscripts
   render dedicated structural-biology copy and Table D (`tab:results-bioalign`) with
   zero chemistry (`H2`/`PySCF`) leakage.

## BioAlign v2 architecture (shipped in `platform/`)

- **Zero-dependency Rust accelerator (`platform/crates/bioalign-core/`):** Edition 2024
  native binary wired into CI and `platform/docker/Dockerfile.bridge`, with a
  bit-compatible deterministic Python fallback (`KUBONA_BIOALIGN_FORCE_PYTHON=1`).
  Implements Horn quaternion Kabsch (`det(R)=+1`), rigid TM-align-style DP, `2M`
  circular permutation DP, order-preserving flexible multi-domain hinge peeling, local
  3D active-site motif triplet hashing, superposition-free `lDDT-Cα`, Dali contact
  score `S`, empirical length-binned TM calibration, L/D chirality detection,
  coiled-coil / low-complexity detection, and 20-state 3Di-style geometric tokenization.
- **Bounded domain & complex capabilities (`platform/kubona/bioalign/`):**
  - Bounds: `10 MiB`/structure, `32 MiB`/run, `2,500 aa`/chain, up to `64` targets and
    `64` chains per structure (with explicit multi-chain merging via `chains`).
  - Modes: `align`, `search` (with 3Di prefiltering for `>16` targets), `multimer`
    (transform-seeded quaternary `mmTM` resolving homo-oligomer chain-permutation
    ambiguity), `local_motif` (3D catalytic triad matching), and `msta` (progressive
    medoid structural MSA).
  - Predicted-model handling: AlphaFold/ESMFold pLDDT Viterbi masking plus
    AlphaFold/Boltz/AF3 PAE JSON domain segmentation (`pae.py`).
  - Exports: all-atom Kabsch superposed PDB, orthogonal Needleman–Wunsch sequence
    alignment FASTA, and RO-Crate JSON.
- **Control-plane storage, opt-in fetch, and conjectures (`platform/core/pkg/api/`):**
  - Tenant-scoped gzip content-addressed storage (`/api/bio/structures`,
    `/api/bio/structures/{sha256}` hashed via `pkg/crypto`).
  - Air-gap-respecting, fail-closed opt-in RCSB/AFDB accession fetch
    (`/api/bio/fetch`, disabled unless `KUBONA_BIO_ALLOW_FETCH=1`).
  - Typed biological conjecture lifecycle (`/api/bio/conjectures`,
    `/api/bio/conjectures/{id}`) with fail-closed wet-lab attestation and dual-use
    biosecurity screening.
  - Opt-in isolated sandbox recipe (`platform/docker/Dockerfile.bioalign-engines`,
    disabled by default) preserving licence (GPL-3.0) and gVisor isolation boundaries
    for external engines (`via-align`, `foldseek`).
- **Observatory Console (`BioAlignStudio`):** Jump-ahead `_atom_site.` mmCIF parser,
  LRU preview cache, in-memory Specimen File Cards collapsing payloads `>32 KiB` to
  avoid browser textarea reflow, `.pdb`/`.cif`/`.gz` and PAE `.json` uploads, linked
  3D/SVG Cα Structure Loom + Alignment Mosaic, chirality/coiled-coil alerts, and
  governed hypothesis / conjecture handoffs.

## Prototype verification summary (2026-12-23)

- Tracked CC0 fixture benchmark (`1mbo.cif` vs `1ash.cif` under
  `platform/tests/fixtures/bioalign/`): `139` aligned pairs, RMSD `1.98 Å`, `15.1%`
  sequence identity, `90.9%` coverage, `TM_q = 0.7901` (matching `via-align`'s
  reported geometry without reproducing its neural Z-score).
- Both the Rust primary path (`bioalign-core`) and forced Python fallback pass unit
  and bridge tests in CI; real-PDB / real-AFDB stress scenarios (multi-PDB search,
  PAE domain split, flexible Calmodulin hinge, circular permutation, catalytic triad
  motif, hemoglobin multimer, D-mirror chirality & coiled-coil warnings, and Table D
  manuscript composition) were verified in live Chromium at `$0.00` QPU / `$0.00`
  cloud LLM spend.

Operator guide: `docs/bio-align.md`. Related: [[epistemic-continuum-and-ontology]] ·
[[provenance-and-reproducibility]] · [[publication-pipeline]] ·
[[integration-topology-and-licence-discipline]] · [[risks]].
