import { apiFetch, authHeaders } from '@/lib/api';
import { formatDecimal } from '@/lib/format-science';

// Chemistry Studio pure model/decoder helpers. Fail-closed: advisory results
// can never render as claimable quantum/hardware claims, and missing
// provenance/hashes suppress a "verified" presentation instead of inventing one.

export const CHEMISTRY_BASES = ['sto-3g', '3-21g', '6-31g', '6-31g*', '6-31+g*', 'cc-pvdz', 'cc-pvtz', 'def2-svp'] as const;
export type ChemistryBasis = (typeof CHEMISTRY_BASES)[number];

export interface ChemistryDraft {
  formula: string;
  geometryFormat: 'atom' | 'smiles' | 'xyz';
  geometryData: string;
  basis: ChemistryBasis;
  charge: string;
  spin: string;
  ncas: string;
  nelecas: string;
  chunkLimit: string;
}

export interface ChemistryRunRecord {
  id: string;
  kind: string;
  label: string;
  success: boolean;
  energyHartree: number | null;
  deltaMha: number | null;
  claimable: boolean;
  hardware: boolean;
  measured: boolean;
  evidenceClass: string;
  deterministicHash: string | null;
  provenanceSchema: string | null;
  error: string | null;
  payload: Record<string, unknown>;
}

export function emptyChemistryDraft(): ChemistryDraft {
  return {
    formula: '', geometryFormat: 'atom', geometryData: '', basis: 'sto-3g',
    charge: '0', spin: '0', ncas: '2', nelecas: '2', chunkLimit: '4',
  };
}

export function sampleChemistryDraft(): ChemistryDraft {
  return {
    formula: 'H2', geometryFormat: 'atom', geometryData: 'H 0 0 0; H 0 0 0.7414',
    basis: 'sto-3g', charge: '0', spin: '0', ncas: '2', nelecas: '2', chunkLimit: '3',
  };
}

function intField(value: string, name: string, min: number, max: number): { ok: true; value: number } | { ok: false; error: string } {
  const trimmed = value.trim();
  if (!/^-?\d+$/.test(trimmed)) return { ok: false, error: `${name} must be an integer` };
  const n = Number(trimmed);
  if (!Number.isSafeInteger(n) || n < min || n > max) return { ok: false, error: `${name} must be in [${min},${max}]` };
  return { ok: true, value: n };
}

export function buildChemistryProblemDraft(draft: ChemistryDraft): { ok: true; problem: Record<string, unknown> } | { ok: false; error: string } {
  const geometryData = draft.geometryData.trim();
  if (!geometryData) return { ok: false, error: 'geometry data is required' };
  if (geometryData.length > 20000) return { ok: false, error: 'geometry data exceeds 20000 characters' };
  if (draft.geometryFormat === 'atom' && !geometryData.includes(';')) {
    return { ok: false, error: 'atom geometry must contain at least two atoms separated by ";"' };
  }
  if (!CHEMISTRY_BASES.includes(draft.basis)) return { ok: false, error: 'basis must be in the allowlist' };
  const charge = intField(draft.charge, 'charge', -2, 2);
  if (!charge.ok) return charge;
  const spin = intField(draft.spin, 'spin', 0, 4);
  if (!spin.ok) return spin;
  const ncas = intField(draft.ncas, 'ncas', 1, 14);
  if (!ncas.ok) return ncas;
  const nelecas = intField(draft.nelecas, 'nelecas', 1, 28);
  if (!nelecas.ok) return nelecas;
  if (nelecas.value >= 2 * ncas.value) return { ok: false, error: 'nelecas must be < 2*ncas for an active space with a virtual orbital' };
  if ((nelecas.value - spin.value) % 2 !== 0 || nelecas.value < spin.value) {
    return { ok: false, error: 'electron parity error: nelecas and spin are incompatible' };
  }
  const formula = draft.formula.trim().slice(0, 64) || undefined;
  return {
    ok: true,
    problem: {
      schema: 'kubona.chemistry.problem/v1',
      system: {
        ...(formula ? { formula } : {}),
        charge: charge.value,
        spin: spin.value,
        geometry: { format: draft.geometryFormat, data: geometryData, units: 'angstrom' },
      },
      method: {
        driver: 'vqe',
        basis: draft.basis,
        active_space: {
          ncas: ncas.value, nelecas: nelecas.value,
          selection_method: 'manual', orbitals: 'canonical',
        },
      },
    },
  };
}

function asRecord(value: unknown): Record<string, unknown> | null {
  return value && typeof value === 'object' && !Array.isArray(value) ? (value as Record<string, unknown>) : null;
}

function finiteNumber(value: unknown): number | null {
  return typeof value === 'number' && Number.isFinite(value) ? value : null;
}

export function decodeChemistryResult(expectedKind: string, payload: unknown): { ok: true; record: ChemistryRunRecord } | { ok: false; error: string } {
  const rec = asRecord(payload);
  if (!rec) return { ok: false, error: 'result is not a JSON object' };
  if (rec.success !== true) {
    return { ok: false, error: String(rec.error || rec.error_code || 'chemistry operation refused') };
  }
  const kind = String(rec.kind || expectedKind);
  if (expectedKind && kind !== expectedKind) {
    return { ok: false, error: `result kind ${kind} does not match expected ${expectedKind}` };
  }
  // Strict provenance markers for all new chemistry contract results.
  const provenanceSchema = typeof rec.provenance_schema === 'string' ? rec.provenance_schema : null;
  const requiresProvenance = ['qse_offline', 'sqd_offline', 'periodic_band_gap', 'chem_bio_lead', 'chemistry_active_space', 'classical_challenger', 'chemistry_skqd', 'chemistry_qpe', 'chemistry_aimd', 'chemistry_pbc_dft', 'pes'].includes(kind);
  if (requiresProvenance && provenanceSchema !== 'kubona.chemistry.provenance/v1') {
    return { ok: false, error: `${kind} result lacks provenance schema` };
  }
  const claimable = rec.claimable === true;
  const measured = rec.measured === true;
  const hardware = rec.hardware === true;
  // Fail-closed overclaim lock: no advisory/classical/offline kind may claim claimable=true.
  const advisoryKinds = new Set(['classical_challenger', 'chemistry_active_space', 'periodic_band_gap', 'sqd_offline', 'qse_offline', 'chemistry_export', 'chem_bio_lead', 'chemistry_qpe', 'chemistry_aimd', 'chemistry_pbc_dft']);
  if (advisoryKinds.has(kind) && claimable) {
    return { ok: false, error: `${kind} overclaim rejected: claimable=true is not permitted for this evidence class` };
  }
  if (kind === 'chem_bio_lead') {
    if (rec.binding_claim !== 'not_assessed' || rec.binding_affinity !== null && rec.binding_affinity !== undefined) {
      return { ok: false, error: 'chem_bio_lead overclaim rejected: binding must stay not_assessed' };
    }
    const lock = asRecord(rec.overclaim_lock);
    if (!lock || lock.binding_claim !== 'not_assessed' || lock.claimable !== false) {
      return { ok: false, error: 'chem_bio_lead overclaim lock missing or invalid' };
    }
  }
  if (kind === 'qec_chemistry' && (hardware || claimable)) {
    return { ok: false, error: 'qec_chemistry simulation must not claim hardware/claimable' };
  }
  const energy = finiteNumber(rec.energy) ?? finiteNumber(rec.ground_energy) ?? finiteNumber(rec.primary_energy_hartree) ?? finiteNumber(rec.reaction_energy);
  const delta = finiteNumber(rec.delta_mha);
  return {
    ok: true,
    record: {
      id: `${kind}-${String(rec.deterministic_result_sha256 || rec.content_sha256 || Date.now()).slice(0, 12)}`,
      kind, label: kind.replace(/_/g, ' '), success: true,
      energyHartree: energy, deltaMha: delta,
      claimable, hardware, measured,
      evidenceClass: String(rec.evidence_class || 'unclassified'),
      deterministicHash: typeof rec.deterministic_result_sha256 === 'string' ? rec.deterministic_result_sha256 : null,
      provenanceSchema,
      error: null, payload: rec,
    },
  };
}

export function claimLadder(record: ChemistryRunRecord): Array<{ label: string; status: 'pass' | 'fail' | 'unavailable'; detail: string }> {
  return [
    { label: 'Runs', status: record.success ? 'pass' : 'fail', detail: record.success ? 'computed result present' : 'no result' },
    { label: 'Provenance', status: record.provenanceSchema ? 'pass' : 'unavailable', detail: record.provenanceSchema ?? 'no provenance marker' },
    { label: 'Measured', status: record.measured ? 'pass' : 'unavailable', detail: record.measured ? 'measured=true' : 'computational/advisory only' },
    { label: 'Hardware', status: record.hardware ? 'pass' : 'unavailable', detail: record.hardware ? 'hardware=true' : 'simulator/offline' },
    { label: 'Claimable', status: record.claimable ? 'pass' : 'fail', detail: record.claimable ? 'claim gate passed' : 'claimable=false (not a claim)' },
  ];
}

export function compareChemistryRuns(a: ChemistryRunRecord, b: ChemistryRunRecord): Record<string, unknown> | null {
  if (!a.success || !b.success) return null;
  const deltaEnergy = a.energyHartree !== null && b.energyHartree !== null ? b.energyHartree - a.energyHartree : null;
  const deltaDelta = a.deltaMha !== null && b.deltaMha !== null ? b.deltaMha - a.deltaMha : null;
  return {
    left: a.id, right: b.id,
    energyDeltaHartree: deltaEnergy,
    deltaMhaDelta: deltaDelta,
    sameKind: a.kind === b.kind,
    bothClaimable: a.claimable && b.claimable,
    note: 'Comparison is descriptive only; no improvement/advantage claim is inferred.',
  };
}

function atomPairFromDraft(draft: ChemistryDraft): { ok: true; a: GeometryPoint; b: GeometryPoint } | { ok: false; error: string } {
  if (draft.geometryFormat !== 'atom') {
    return { ok: false, error: 'PES/reaction frontier view requires two-atom atom-format geometry' };
  }
  const points = parseGeometryPreview(draft).points;
  if (points.length !== 2) {
    return { ok: false, error: 'PES/reaction frontier view requires exactly two atoms in the atom geometry' };
  }
  return { ok: true, a: points[0], b: points[1] };
}

function diatomicBase(draft: ChemistryDraft) {
  const built = buildChemistryProblemDraft(draft);
  if (!built.ok) return built;
  const problem = built.problem as {
    system: { charge: number; spin: number };
    method: { basis: string; active_space: { ncas: number; nelecas: number } };
  };
  return {
    ok: true as const,
    basis: problem.method.basis,
    charge: problem.system.charge,
    spin: problem.system.spin,
    ncas: problem.method.active_space.ncas,
    nelecas: problem.method.active_space.nelecas,
  };
}

/** Build a governed generic active-space PES experiment spec from a diatomic draft. */
export function buildLegacyPesSpec(
  draft: ChemistryDraft,
  rMin: string,
  rMax: string,
  steps: string,
): { ok: true; spec: Record<string, unknown> } | { ok: false; error: string } {
  const pair = atomPairFromDraft(draft);
  if (!pair.ok) return pair;
  const base = diatomicBase(draft);
  if (!base.ok) return base;
  const lo = Number(rMin), hi = Number(rMax), n = Number(steps);
  if (!Number.isFinite(lo) || !Number.isFinite(hi) || !(lo >= 0.3 && lo < hi && hi <= 10)) {
    return { ok: false, error: 'PES requires 0.3 <= r min < r max <= 10 Å' };
  }
  if (!Number.isInteger(n) || n < 2 || n > 21) {
    return { ok: false, error: 'PES steps must be an integer in [2,21]' };
  }
  return {
    ok: true,
    spec: {
      atom: `${pair.a.symbol} 0 0 0; ${pair.b.symbol} 0 0 {r}`,
      basis: base.basis, charge: base.charge, spin: base.spin,
      ncas: base.ncas, nelecas: base.nelecas,
      r_min: lo, r_max: hi, steps: n,
      layers: 1, shots: 512, max_iterations: 20, seed: 7,
    },
  };
}

/** Build a governed generic active-space two-endpoint reaction spec from a diatomic draft. */
export function buildLegacyReactionSpec(
  draft: ChemistryDraft,
  productDistance: string,
): { ok: true; spec: Record<string, unknown> } | { ok: false; error: string } {
  const pair = atomPairFromDraft(draft);
  if (!pair.ok) return pair;
  const base = diatomicBase(draft);
  if (!base.ok) return base;
  const d0 = Math.hypot(pair.b.x - pair.a.x, pair.b.y - pair.a.y, pair.b.z - pair.a.z);
  const d1 = Number(productDistance);
  if (!(d0 >= 0.3 && d0 <= 10)) return { ok: false, error: 'reactant distance must be in [0.3,10] Å' };
  if (!Number.isFinite(d1) || !(d1 >= 0.3 && d1 <= 10)) {
    return { ok: false, error: 'product distance must be in [0.3,10] Å' };
  }
  return {
    ok: true,
    spec: {
      reactant_atom: `${pair.a.symbol} 0 0 0; ${pair.b.symbol} 0 0 ${formatDecimal(d0, 6)}`,
      product_atom: `${pair.a.symbol} 0 0 0; ${pair.b.symbol} 0 0 ${formatDecimal(d1, 6)}`,
      basis: base.basis, charge: base.charge, spin: base.spin,
      ncas: base.ncas, nelecas: base.nelecas,
      layers: 1, shots: 512, max_iterations: 20, seed: 7,
    },
  };
}

export function pesChartPoints(points: Array<Record<string, unknown>>): string {
  const coords: Array<{ r: number; e: number }> = [];
  for (const p of points) {
    const r = typeof p.bond_distance === 'number' ? p.bond_distance : null;
    const e = typeof p.energy === 'number' ? p.energy : null;
    if (r !== null && e !== null && Number.isFinite(r) && Number.isFinite(e)) coords.push({ r, e });
  }
  if (coords.length < 2) return '';
  const rMin = Math.min(...coords.map((c) => c.r));
  const rMax = Math.max(...coords.map((c) => c.r));
  const eMin = Math.min(...coords.map((c) => c.e));
  const eMax = Math.max(...coords.map((c) => c.e));
  const rx = (r: number) => 10 + ((r - rMin) / (rMax - rMin || 1)) * 180;
  const ey = (e: number) => 90 - ((e - eMin) / (eMax - eMin || 1)) * 80;
  return coords.map((c) => `${formatDecimal(rx(c.r), 1)},${formatDecimal(ey(c.e), 1)}`).join(' ');
}

export function formatHartree(value: number | null): string {
  return value === null ? '—' : `${formatDecimal(value, 6)} Ha`;
}

export function formatMha(value: number | null): string {
  return value === null ? '—' : `${formatDecimal(value, 3)} mHa`;
}


export interface GeometryPoint { symbol: string; x: number; y: number; z: number; }

export function parseGeometryPreview(draft: ChemistryDraft): { points: GeometryPoint[]; note: string } {
  const data = draft.geometryData.trim();
  if (!data) return { points: [], note: 'No geometry entered.' };
  if (draft.geometryFormat === 'smiles') {
    return { points: [], note: 'SMILES geometry is embedded on the bridge (RDKit ETKDG); no client-side coordinates are fabricated.' };
  }
  const points: GeometryPoint[] = [];
  if (draft.geometryFormat === 'xyz') {
    const lines = data.split(/\r?\n/).map((l) => l.trim()).filter(Boolean);
    for (const line of lines.slice(2)) {
      const parts = line.split(/\s+/);
      if (parts.length < 4) continue;
      const [x, y, z] = [Number(parts[1]), Number(parts[2]), Number(parts[3])];
      if ([x, y, z].every(Number.isFinite)) points.push({ symbol: parts[0], x, y, z });
    }
    return { points, note: points.length ? `${points.length} atoms parsed from XYZ.` : 'XYZ geometry has no valid atom lines.' };
  }
  for (const part of data.split(';')) {
    const toks = part.trim().split(/\s+/);
    if (toks.length < 4) continue;
    const [x, y, z] = [Number(toks[1]), Number(toks[2]), Number(toks[3])];
    if ([x, y, z].every(Number.isFinite)) points.push({ symbol: toks[0], x, y, z });
  }
  return { points, note: points.length ? `${points.length} atoms parsed from atom string.` : 'Atom geometry has no valid coordinate entries.' };
}

/** Bounded chemistry POST helper (same-origin/API_BASE via apiFetch). */
export async function postChemistryJson(
  path: string,
  body: Record<string, unknown>,
): Promise<{ ok: boolean; payload?: Record<string, unknown>; error?: string }> {
  try {
    const res = await apiFetch(path, {
      method: 'POST', cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(body),
    });
    const text = await res.text();
    let parsed: unknown = {};
    try { parsed = text ? JSON.parse(text) : {}; } catch { parsed = { error: text }; }
    const rec = parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? (parsed as Record<string, unknown>) : {};
    if (!res.ok) {
      const msg = typeof rec.message === 'string' ? rec.message : typeof rec.error === 'string' ? rec.error : `HTTP ${res.status}`;
      return { ok: false, error: msg };
    }
    return { ok: true, payload: rec };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}
