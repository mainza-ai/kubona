# Chemistry dependency, licence, and SBOM register (C0.12)

**Date:** 2026-12-18 · **Authority:** `platform/pyproject.toml` +
`platform/uv.lock` are the single Python resolution. No new dependency was
added by the C0/C1 chemistry work.

## Runtime dependencies exercised by chemistry rails

| Package | Pin (`platform/pyproject.toml`) | Extra | Licence | Used for | Notes |
|---|---|---|---|---|---|
| `pyscf` | `2.15.1` | `chemistry` | Apache-2.0 | SCF/DFT/MP2/CCSD(T)/CASCI/CASSCF/FCI/PCM, FCIDUMP, classical challenger, active-space diagnostics | pure Python + NumPy/SciPy; no network |
| `rdkit` | `2026.9.3` | `chemistry` | BSD-3-Clause | deterministic SMILES → 3D geometry (ETKDG/MMFF) | geometry generation only; no network |
| `quimb` | `1.10.0` | `chemistry` | Apache-2.0 | tensor-network helpers (existing rail) | optional for chemistry modules |
| `qiskit` | `2.6.2` | `qiskit` | Apache-2.0 | circuit construction/statevector, QASM | pinned by main suite |
| `qiskit-aer` | `0.18.4` | `qiskit` | Apache-2.0 | local shot sampling simulator | no QPU spend |
| `qiskit-ibm-runtime` | `0.52.1` | `qiskit` | Apache-2.0 | IBM hardware provider (C3+ gated) | not exercised by new offline paths |
| `qiskit-nature` | `0.8.0` | `qiskit` | Apache-2.0 | UCCSD/HartreeFock/Jordan-Wigner/ActiveSpaceTransformer | active-space VQE/excited-state paths |
| `qiskit-nature-pyscf` | `0.4.0` | `qiskit` | Apache-2.0 | `PySCFDriver` integration | bridge/tests |
| `numpy` / `scipy` | `2.4.6` (<3.12) / `2.5.5` (>=3.12); `1.15.3` / `1.18.1` | core | BSD | numerics/optimization | single locked resolution |
| `rdkit`, `pyscf`, Qiskit stack are **optional extras** | `chemistry` / `qiskit` | — | — | chemistry routes fail closed when imports are absent | no mandatory new package for core |

## Optional / future packages (not installed, fail-closed when requested)

| Package | Status | Planned task | Policy before adoption |
|---|---|---|---|
| `trexio` (Python) | **absent** in pinned env; `chemistry_export` refuses `format=trexio` with `unsupported_method` | C4.2 TREXIO import/export | must be pinned in `uv.lock`, licence reviewed (BSD-3-Clause), wheel check on macOS/Linux/Python 3.11, SBOM entry added, and round-trip tests landed before enabling |
| `qcelemental` / QCSchema validators | absent; current QCSchema projection is explicitly labelled `qcschema_projection_v1` | C4.2 full QCSchema validation | same pin/licence/SBOM/round-trip gate |
| `qiskit-sqd` / `qiskit-addon-sqd`, `ffsim`, Qiskit Fermions | absent in pinned env | C2.0/C2.1 D-04 spike | timeboxed comparison; optional adapter only after licence/SBOM/version compatibility review; keep S-CORE clean-room regression tests |
| `qdk` / QDK/Chemistry | absent | C2.9 optional adapter | sidecar/extra only; never load-bearing; fail closed when absent |
| `caspt2` / `nevpt2` / `shci` / `dmrg` / `afqmc` PySCF plugins | absent | C1.2/C2 optional adapters | optional pinned extras with licence review; core challenger returns explicit failure entries when unavailable |
| MLIP/QML worker (Torch/Transformers/etc.) | absent from core, not allowed in core/bridge | C4.3 | separate pinned sidecar/worker with model hash/licence card, no default network; advisory until anchored |
| Ångström/Hartree units | internal pure-Python `kubona.chemistry.units` | C0.9 | no extra dependency |

## Licence and SBOM policy

- Core/runtime must not add GPL/AGPL packages (repo policy; existing QEC extra
  is Apache/MIT-only).
- Every new optional package requires: exact pin in `platform/pyproject.toml`,
  regenerated `platform/uv.lock` (`uv lock`), one `uv-lock` CI pass, SBOM/
  dependency-audit capture, and tests proving absent-package fail-closed
  behaviour.
- Runtime network default is off; new chemistry paths make no network calls.
- Python resolution remains one: `platform/uv.lock`.

## Verification commands

```bash
cd platform
uv lock --check          # or CI uv-lock job: lock matches pyproject
python -m pytest tests/test_chemistry_contract.py tests/test_chemistry_generic_paths.py -q
# ABSENT optional exporters must refuse (no fake placeholder):
python - <<'PY'
from kubona.chemistry.export import export_qcschema_projection
from kubona.chemistry.problem import normalize_problem
# TREXIO is refused by the bridge export handler when requested (see server.py)
PY
```

Current optional-absent refusal proof: bridge internal kind
`chemistry_export` with `format="trexio"` returns `success:false`,
`error_code:"unsupported_method"` (no mislabeled file emitted). Go
`/api/chemistry/export` maps this to a 400 with detail code.
