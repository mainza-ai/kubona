import { CHEMISTRY_NON_CLAIMABLE_KINDS } from './generated/chemistryClaimPolicy';
import { API_BASE, apiFetch, authHeaders } from '@/lib/api';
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
  // Strict provenance markers for all chemistry contract results that carry
  // solver provenance. Newer solver kinds are included explicitly so a
  // stripped/unprovenanced payload cannot pass the browser decoder.
  const provenanceSchema = typeof rec.provenance_schema === 'string' ? rec.provenance_schema : null;
  const requiresProvenance = new Set([
    'qse_offline', 'sqd_offline', 'periodic_band_gap', 'chem_bio_lead',
    'chemistry_active_space', 'classical_challenger', 'chemistry_skqd',
    'chemistry_sqdrift', 'chemistry_qpe', 'chemistry_aimd', 'chemistry_nmr',
    'periodic_pbc_dft', 'chemistry_pbc_dft', 'plane_wave_dft',
    'embedding_offline', 'vibrational_analysis', 'qec_chemistry', 'pes',
  ]);
  if (requiresProvenance.has(kind) && provenanceSchema !== 'kubona.chemistry.provenance/v1') {
    return { ok: false, error: `${kind} result lacks provenance schema` };
  }
  const claimable = rec.claimable === true;
  const measured = rec.measured === true;
  const hardware = rec.hardware === true;
  // Fail-closed overclaim lock: no advisory/classical/offline solver kind may
  // claim claimable=true (including DMET/SQD/QSE/QPE/AIMD/NMR/PBC/plane-wave).
  const advisoryKinds = new Set<string>(CHEMISTRY_NON_CLAIMABLE_KINDS);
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

// ---------------------------------------------------------------------------
// 3D geometry/orbital view pure helpers (real coordinates/amplitudes only)
// ---------------------------------------------------------------------------

export interface ViewAngles { yawDeg: number; pitchDeg: number; }
export interface ProjectedAtom extends GeometryPoint { sx: number; sy: number; depth: number; radius: number; }
export interface ProjectedBond { a: number; b: number; x1: number; y1: number; x2: number; y2: number; depth: number; }
export interface ProjectedMolecularGeometry {
  atoms: ProjectedAtom[];
  bonds: ProjectedBond[];
  truncated: boolean;
  totalAtoms: number;
}

const COVALENT_RADII: Record<string, number> = {
  H: 0.31, He: 0.28, Li: 1.28, Be: 0.96, B: 0.84, C: 0.76, N: 0.71, O: 0.66, F: 0.57, Ne: 0.58,
  Na: 1.66, Mg: 1.41, Al: 1.21, Si: 1.11, P: 1.07, S: 1.05, Cl: 1.02, Ar: 1.06,
  K: 2.03, Ca: 1.76, Br: 1.20, I: 1.39,
};
const ATOM_RADIUS: Record<string, number> = { H: 4.2, He: 4.0, Li: 7.5, Be: 6.2, B: 6.4, C: 6.8, N: 6.5, O: 6.6, F: 6.2, Na: 8.5, Mg: 8.0, Si: 7.8, P: 7.6, S: 7.6, Cl: 7.4, Br: 8.4, I: 9.0 };

export function project3DPoint(x: number, y: number, z: number, angles: ViewAngles): { x: number; y: number; depth: number } {
  const yaw = (angles.yawDeg * Math.PI) / 180;
  const pitch = (angles.pitchDeg * Math.PI) / 180;
  const cy = Math.cos(yaw), sy = Math.sin(yaw);
  const cp = Math.cos(pitch), sp = Math.sin(pitch);
  const x1 = x * cy + z * sy;
  const z1 = -x * sy + z * cy;
  const y2 = y * cp - z1 * sp;
  const z2 = y * sp + z1 * cp;
  return { x: x1, y: -y2, depth: z2 };
}

/** Project real parsed geometry points into an SVG viewport without inventing coordinates. */
export function projectMolecularGeometry(
  points: GeometryPoint[],
  angles: ViewAngles,
  width = 260,
  height = 220,
  margin = 28,
): ProjectedMolecularGeometry {
  const all = points.filter((p) => Number.isFinite(p.x) && Number.isFinite(p.y) && Number.isFinite(p.z));
  const shown = all.slice(0, 32);
  if (shown.length === 0) return { atoms: [], bonds: [], truncated: false, totalAtoms: all.length };
  const cx = shown.reduce((s, p) => s + p.x, 0) / shown.length;
  const cy = shown.reduce((s, p) => s + p.y, 0) / shown.length;
  const cz = shown.reduce((s, p) => s + p.z, 0) / shown.length;
  const rotated = shown.map((p) => {
    const r = project3DPoint(p.x - cx, p.y - cy, p.z - cz, angles);
    return { p, ...r };
  });
  const xs = rotated.map((r) => r.x);
  const ys = rotated.map((r) => r.y);
  const spanX = Math.max(1e-6, Math.max(...xs) - Math.min(...xs));
  const spanY = Math.max(1e-6, Math.max(...ys) - Math.min(...ys));
  const scale = Math.min((width - 2 * margin) / spanX, (height - 2 * margin) / spanY);
  const midX = (Math.max(...xs) + Math.min(...xs)) / 2;
  const midY = (Math.max(...ys) + Math.min(...ys)) / 2;
  const atoms: ProjectedAtom[] = rotated.map((r) => ({
    ...r.p,
    sx: width / 2 + (r.x - midX) * scale,
    sy: height / 2 + (r.y - midY) * scale,
    depth: r.depth,
    radius: ATOM_RADIUS[r.p.symbol] ?? 6.0,
  }));
  const bonds: ProjectedBond[] = [];
  const maxBonds = 64;
  for (let i = 0; i < atoms.length && bonds.length < maxBonds; i += 1) {
    for (let j = i + 1; j < atoms.length && bonds.length < maxBonds; j += 1) {
      const d = Math.hypot(atoms[i].x - atoms[j].x, atoms[i].y - atoms[j].y, atoms[i].z - atoms[j].z);
      const r1 = COVALENT_RADII[atoms[i].symbol] ?? 0.8;
      const r2 = COVALENT_RADII[atoms[j].symbol] ?? 0.8;
      const cutoff = 1.25 * (r1 + r2);
      if (d > 0.1 && d <= cutoff) {
        bonds.push({
          a: i, b: j,
          x1: atoms[i].sx, y1: atoms[i].sy, x2: atoms[j].sx, y2: atoms[j].sy,
          depth: (atoms[i].depth + atoms[j].depth) / 2,
        });
      }
    }
  }
  bonds.sort((a, b) => a.depth - b.depth);
  return { atoms, bonds, truncated: all.length > shown.length, totalAtoms: all.length };
}

export interface ParsedOrbitalView {
  orbitalIndex: number;
  orbitalEnergyHartree: number;
  orbitalOccupation: number;
  occupied: boolean;
  gridShape: [number, number, number];
  originAngstrom: [number, number, number];
  spacingAngstrom: [number, number, number];
  maxAbsAmplitude: number;
  valuesNormalized: number[];
}

function finiteVec3(value: unknown): value is [number, number, number] {
  return Array.isArray(value) && value.length === 3 && value.every((v) => typeof v === 'number' && Number.isFinite(v));
}

/** Fail-closed validation of the backend orbital grid payload. */
export function parseOrbitalView(payload: unknown): ParsedOrbitalView | null {
  const rec = payload && typeof payload === 'object' && !Array.isArray(payload) ? payload as Record<string, unknown> : null;
  if (!rec || rec.normalized_by_max_abs !== true) return null;
  if (typeof rec.orbital_index !== 'number' || !Number.isInteger(rec.orbital_index) || rec.orbital_index < 0) return null;
  if (typeof rec.orbital_energy_hartree !== 'number' || !Number.isFinite(rec.orbital_energy_hartree)) return null;
  if (typeof rec.orbital_occupation !== 'number' || !Number.isFinite(rec.orbital_occupation) || rec.orbital_occupation < 0) return null;
  if (typeof rec.max_abs_amplitude !== 'number' || !Number.isFinite(rec.max_abs_amplitude) || rec.max_abs_amplitude <= 0) return null;
  if (!finiteVec3(rec.origin_angstrom) || !finiteVec3(rec.spacing_angstrom)) return null;
  if (rec.spacing_angstrom.some((v) => !(v > 0))) return null;
  const shape = rec.grid_shape;
  if (!Array.isArray(shape) || shape.length !== 3 || shape.some((v) => typeof v !== 'number' || !Number.isInteger(v) || v < 2 || v > 15)) return null;
  const [nx, ny, nz] = shape as [number, number, number];
  const expected = nx * ny * nz;
  if (expected > 2197) return null;
  const vals = rec.values_normalized;
  if (!Array.isArray(vals) || vals.length !== expected) return null;
  let maxAbs = 0;
  for (const v of vals) {
    if (typeof v !== 'number' || !Number.isFinite(v) || v < -1.000001 || v > 1.000001) return null;
    maxAbs = Math.max(maxAbs, Math.abs(v));
  }
  if (maxAbs <= 0 || Math.abs(maxAbs - 1) > 1e-4) return null;
  return {
    orbitalIndex: rec.orbital_index,
    orbitalEnergyHartree: rec.orbital_energy_hartree,
    orbitalOccupation: rec.orbital_occupation,
    occupied: rec.occupied === true,
    gridShape: [nx, ny, nz],
    originAngstrom: rec.origin_angstrom,
    spacingAngstrom: rec.spacing_angstrom,
    maxAbsAmplitude: rec.max_abs_amplitude,
    valuesNormalized: vals as number[],
  };
}

export interface OrbitalCloudPoint { x: number; y: number; z: number; value: number; }
/** Select the strongest real orbital-grid points for an SVG point-cloud rendering. */
export function orbitalCloudPoints(view: ParsedOrbitalView, limit = 96, minAbs = 0.05): OrbitalCloudPoint[] {
  const [ny, nz] = [view.gridShape[1], view.gridShape[2]];
  const picked: Array<{ i: number; v: number }> = [];
  for (let i = 0; i < view.valuesNormalized.length; i += 1) {
    const v = view.valuesNormalized[i];
    if (Math.abs(v) >= minAbs) picked.push({ i, v });
  }
  picked.sort((a, b) => Math.abs(b.v) - Math.abs(a.v) || a.i - b.i);
  return picked.slice(0, Math.max(1, Math.min(limit, 256))).map(({ i, v }) => {
    const ix = Math.floor(i / (ny * nz));
    const rem = i % (ny * nz);
    const iy = Math.floor(rem / nz);
    const iz = rem % nz;
    return {
      x: view.originAngstrom[0] + ix * view.spacingAngstrom[0],
      y: view.originAngstrom[1] + iy * view.spacingAngstrom[1],
      z: view.originAngstrom[2] + iz * view.spacingAngstrom[2],
      value: v,
    };
  });
}

export interface OrbitalEnergyLevel { index: number; energyHartree: number; occupation: number; occupied: boolean; }
/** Parse real canonical orbital energies/occupations from active-space diagnostics. */
export function orbitalEnergyLevels(diagnostics: unknown): OrbitalEnergyLevel[] {
  const rec = diagnostics && typeof diagnostics === 'object' && !Array.isArray(diagnostics) ? diagnostics as Record<string, unknown> : null;
  if (!rec) return [];
  const energies = rec.orbital_energies_hartree;
  const occ = rec.orbital_occupations;
  if (!Array.isArray(energies) || !Array.isArray(occ) || energies.length !== occ.length || energies.length === 0 || energies.length > 64) return [];
  const nOcc = typeof rec.n_occupied_spatial_orbitals === 'number' ? rec.n_occupied_spatial_orbitals : 0;
  const levels: OrbitalEnergyLevel[] = [];
  for (let i = 0; i < energies.length; i += 1) {
    const e = energies[i], o = occ[i];
    if (typeof e !== 'number' || !Number.isFinite(e) || typeof o !== 'number' || !Number.isFinite(o) || o < 0 || o > 2.000001) return [];
    levels.push({ index: i, energyHartree: e, occupation: o, occupied: o > 0.5 || (o === 0 && i < nOcc) });
  }
  return levels;
}

export interface ProjectedCloudPoint { sx: number; sy: number; depth: number; radius: number; value: number; }
/** Project real orbital-grid cloud points into the same SVG viewport style. */
export function projectOrbitalCloud3D(
  points: OrbitalCloudPoint[],
  angles: ViewAngles,
  width = 260,
  height = 220,
  margin = 24,
): ProjectedCloudPoint[] {
  if (points.length === 0) return [];
  const rotated = points.map((p) => ({ ...p, ...project3DPoint(p.x, p.y, p.z, angles) }));
  const xs = rotated.map((r) => r.x);
  const ys = rotated.map((r) => r.y);
  const minX = Math.min(...xs), maxX = Math.max(...xs), minY = Math.min(...ys), maxY = Math.max(...ys);
  const spanX = Math.max(1e-6, maxX - minX), spanY = Math.max(1e-6, maxY - minY);
  const scale = Math.min((width - 2 * margin) / spanX, (height - 2 * margin) / spanY);
  const midX = (minX + maxX) / 2, midY = (minY + maxY) / 2;
  return rotated.map((r) => ({
    sx: width / 2 + (r.x - midX) * scale,
    sy: height / 2 + (r.y - midY) * scale,
    depth: r.depth,
    radius: 1.6 + 4.4 * Math.abs(r.value),
    value: r.value,
  }));
}

export interface EnergyLadderPoint { index: number; energyHartree: number; occupation: number; occupied: boolean; x: number; y: number; highlight: boolean; }
export function orbitalEnergyLadder(
  levels: OrbitalEnergyLevel[],
  highlightIndex: number | null,
  width = 260,
  height = 140,
  margin = 18,
): { points: EnergyLadderPoint[]; minHartree: number; maxHartree: number } | null {
  if (levels.length === 0) return null;
  const energies = levels.map((l) => l.energyHartree);
  const minHartree = Math.min(...energies), maxHartree = Math.max(...energies);
  const span = Math.max(1e-6, maxHartree - minHartree);
  const points = levels.map((l) => ({
    index: l.index, energyHartree: l.energyHartree, occupation: l.occupation, occupied: l.occupied,
    x: width / 2,
    y: height - margin - ((l.energyHartree - minHartree) / span) * (height - 2 * margin),
    highlight: highlightIndex !== null && l.index === highlightIndex,
  }));
  return { points, minHartree, maxHartree };
}




// ---------------------------------------------------------------------------
// Periodic PBC / plane-wave DFT cell builder (fail-closed pure helpers)
// ---------------------------------------------------------------------------

export interface ParsedPeriodicCell {
  rows: [[number, number, number], [number, number, number], [number, number, number]];
  volumeAngstrom3: number;
}

function finiteToken(token: string, name: string): { ok: true; value: number } | { ok: false; error: string } {
  const trimmed = token.trim();
  if (trimmed === '') return { ok: false, error: `${name} must be a finite number` };
  const n = Number(trimmed);
  if (!Number.isFinite(n)) return { ok: false, error: `${name} must be a finite number` };
  return { ok: true, value: n };
}

function integerToken(token: string, name: string, min: number, max: number): { ok: true; value: number } | { ok: false; error: string } {
  const trimmed = token.trim();
  if (!/^-?\d+$/.test(trimmed)) return { ok: false, error: `${name} must be an integer in [${min},${max}]` };
  const n = Number(trimmed);
  if (!Number.isSafeInteger(n) || n < min || n > max) return { ok: false, error: `${name} must be an integer in [${min},${max}]` };
  return { ok: true, value: n };
}

/** Parse "ax ay az; bx by bz; cx cy cz" Angstrom cell vectors and reject singular cells. */
export function parsePeriodicCell(text: string): { ok: true; cell: ParsedPeriodicCell } | { ok: false; error: string } {
  const rowsRaw = text.split(/[\n;]+/).map((part) => part.trim()).filter(Boolean);
  if (rowsRaw.length !== 3) return { ok: false, error: 'cell must contain exactly three lattice vectors separated by ";" or newlines' };
  const rows: number[][] = [];
  for (let r = 0; r < 3; r += 1) {
    const parts = rowsRaw[r].split(/[\s,]+/).filter(Boolean);
    if (parts.length !== 3) return { ok: false, error: `cell row ${r + 1} must contain exactly three coordinates` };
    const row: number[] = [];
    for (let c = 0; c < 3; c += 1) {
      const parsed = finiteToken(parts[c], `cell[${r + 1}][${c + 1}]`);
      if (!parsed.ok) return parsed;
      row.push(parsed.value);
    }
    rows.push(row);
  }
  const a = rows[0], b = rows[1], c = rows[2];
  const det = a[0] * (b[1] * c[2] - b[2] * c[1])
    - a[1] * (b[0] * c[2] - b[2] * c[0])
    + a[2] * (b[0] * c[1] - b[1] * c[0]);
  if (!Number.isFinite(det) || Math.abs(det) <= 1e-6) {
    return { ok: false, error: 'cell lattice vectors are singular (|det| <= 1e-6 Å³)' };
  }
  return {
    ok: true,
    cell: {
      rows: [rows[0] as [number, number, number], rows[1] as [number, number, number], rows[2] as [number, number, number]],
      volumeAngstrom3: Math.abs(det),
    },
  };
}

/** Parse a 3-integer k-point mesh and enforce the lane's product/axis caps. */
export function parseKpointMesh(
  text: string,
  maxProduct: number,
  maxAxis: number,
): { ok: true; mesh: [number, number, number] } | { ok: false; error: string } {
  const cleaned = text.replace(/[\[\]()]/g, ' ').trim();
  const parts = cleaned.split(/[\s,]+/).filter(Boolean);
  if (parts.length !== 3) return { ok: false, error: 'k-point mesh must contain three integers' };
  const mesh: number[] = [];
  for (let i = 0; i < 3; i += 1) {
    const parsed = integerToken(parts[i], `k-point mesh entry ${i + 1}`, 1, maxAxis);
    if (!parsed.ok) return parsed;
    mesh.push(parsed.value);
  }
  const product = mesh[0] * mesh[1] * mesh[2];
  if (product > maxProduct) {
    return { ok: false, error: `k-point mesh product ${product} exceeds cap ${maxProduct}` };
  }
  return { ok: true, mesh: [mesh[0], mesh[1], mesh[2]] };
}

export interface PlaneWaveAtomInput {
  charge: number;
  symbol?: string;
  fractional: [number, number, number];
}

/** Parse "charge [symbol] fx fy fz" atom rows (1..4) for the plane-wave cell builder. */
export function parsePlaneWaveAtoms(text: string): { ok: true; atoms: PlaneWaveAtomInput[] } | { ok: false; error: string } {
  const rows = text.split(/[\n;]+/).map((part) => part.trim()).filter(Boolean);
  if (rows.length < 1 || rows.length > 4) return { ok: false, error: 'plane-wave cell requires 1..4 atom rows' };
  const atoms: PlaneWaveAtomInput[] = [];
  for (let i = 0; i < rows.length; i += 1) {
    const parts = rows[i].split(/[\s,]+/).filter(Boolean);
    if (parts.length !== 4 && parts.length !== 5) {
      return { ok: false, error: `atom row ${i + 1} must be "charge [symbol] fx fy fz"` };
    }
    const charge = integerToken(parts[0], `atom row ${i + 1} charge`, 1, 4);
    if (!charge.ok) return charge;
    let symbol: string | undefined;
    let coordStart = 1;
    if (parts.length === 5) {
      symbol = parts[1];
      if (!/^[A-Za-z][A-Za-z0-9]{0,2}$/.test(symbol)) {
        return { ok: false, error: `atom row ${i + 1} symbol must be 1-3 letters/digits starting with a letter` };
      }
      coordStart = 2;
    }
    const fractional: number[] = [];
    for (let c = 0; c < 3; c += 1) {
      const parsed = finiteToken(parts[coordStart + c], `atom row ${i + 1} fractional[${c + 1}]`);
      if (!parsed.ok) return parsed;
      fractional.push(parsed.value);
    }
    atoms.push({
      charge: charge.value,
      ...(symbol ? { symbol } : {}),
      fractional: [fractional[0], fractional[1], fractional[2]],
    });
  }
  return { ok: true, atoms };
}

export interface PbcDftOptions {
  cellText: string;
  meshText: string;
  driver: 'dft' | 'rhf';
  functional: string;
}

/** Build a canonical periodic Gaussian-basis PBC DFT/HF problem from the draft and cell inputs. */
export function buildPbcDftProblem(
  draft: ChemistryDraft,
  options: PbcDftOptions,
): { ok: true; spec: Record<string, unknown> } | { ok: false; error: string } {
  const built = buildChemistryProblemDraft(draft);
  if (!built.ok) return built;
  const problem = built.problem as {
    schema: string;
    system: {
      formula?: string; charge: number; spin: number;
      geometry: Record<string, unknown>;
    };
    method: { basis: string };
  };
  if (problem.system.spin !== 0) {
    return { ok: false, error: 'PBC DFT lane supports closed-shell spin=0 only' };
  }
  const cell = parsePeriodicCell(options.cellText);
  if (!cell.ok) return cell;
  const mesh = parseKpointMesh(options.meshText, 16, 6);
  if (!mesh.ok) return mesh;
  const driver = options.driver;
  if (driver !== 'dft' && driver !== 'rhf') return { ok: false, error: 'driver must be dft or rhf' };
  const functional = options.functional.trim().toLowerCase();
  if (driver === 'dft' && !['lda,vwn', 'pbe', 'b3lyp'].includes(functional)) {
    return { ok: false, error: 'periodic DFT functional must be one of lda,vwn / pbe / b3lyp' };
  }
  return {
    ok: true,
    spec: {
      schema: problem.schema,
      system: {
        ...(problem.system.formula ? { formula: problem.system.formula } : {}),
        charge: problem.system.charge,
        spin: problem.system.spin,
        geometry: problem.system.geometry,
        periodic: { cell: cell.cell.rows, pbc: [true, true, true], kpoints: { mesh: mesh.mesh } },
      },
      method: {
        driver,
        basis: problem.method.basis,
        ...(driver === 'dft' ? { functional } : {}),
      },
    },
  };
}

export interface PlaneWaveDftOptions {
  cellText: string;
  atomsText: string;
  meshText: string;
  cutoffHartree: string;
  nElectrons: string;
  spin: string;
  model: 'empty_core' | 'gaussian';
  depthHartree: string;
  sigmaBohr: string;
  coreRadiusBohr: string;
}

/** Build a bounded plane-wave Kohn-Sham DFT spec from cell/atom/pseudopotential inputs. */
export function buildPlaneWaveDftSpec(options: PlaneWaveDftOptions): { ok: true; spec: Record<string, unknown> } | { ok: false; error: string } {
  const cell = parsePeriodicCell(options.cellText);
  if (!cell.ok) return cell;
  const atoms = parsePlaneWaveAtoms(options.atomsText);
  if (!atoms.ok) return atoms;
  const mesh = parseKpointMesh(options.meshText, 8, 4);
  if (!mesh.ok) return mesh;
  const cutoff = finiteToken(options.cutoffHartree, 'cutoff_hartree');
  if (!cutoff.ok) return cutoff;
  if (cutoff.value < 0.5 || cutoff.value > 40.0) return { ok: false, error: 'cutoff_hartree must be in [0.5,40]' };
  const ne = integerToken(options.nElectrons, 'n_electrons', 1, 384);
  if (!ne.ok) return ne;
  const spin = integerToken(options.spin, 'spin (2S)', 0, 4);
  if (!spin.ok) return spin;
  if (spin.value > ne.value || (ne.value - spin.value) % 2 !== 0) {
    return { ok: false, error: 'spin must satisfy 2S <= n_electrons and matching electron parity' };
  }
  let pseudopotential: Record<string, unknown>;
  if (options.model === 'empty_core') {
    const rc = finiteToken(options.coreRadiusBohr, 'core_radius_bohr_default');
    if (!rc.ok) return rc;
    if (rc.value < 0 || rc.value > 8.0) return { ok: false, error: 'core_radius_bohr_default must be in [0,8]' };
    pseudopotential = { model: 'empty_core', core_radius_bohr_default: rc.value };
  } else if (options.model === 'gaussian') {
    const depth = finiteToken(options.depthHartree, 'depth_hartree');
    if (!depth.ok) return depth;
    if (!(depth.value > 0 && depth.value <= 50.0)) return { ok: false, error: 'depth_hartree must be in (0,50]' };
    const sigma = finiteToken(options.sigmaBohr, 'sigma_bohr');
    if (!sigma.ok) return sigma;
    if (sigma.value < 0.05 || sigma.value > 5.0) return { ok: false, error: 'sigma_bohr must be in [0.05,5]' };
    pseudopotential = { model: 'gaussian', depth_hartree: depth.value, sigma_bohr: sigma.value };
  } else {
    return { ok: false, error: 'pseudopotential model must be empty_core or gaussian' };
  }
  return {
    ok: true,
    spec: {
      cell_angstrom: cell.cell.rows,
      atoms: atoms.atoms,
      kpoints_mesh: mesh.mesh,
      cutoff_hartree: cutoff.value,
      n_electrons: ne.value,
      spin: spin.value,
      pseudopotential,
      max_iterations: 40,
      mixing: 0.35,
      tolerance: 1e-6,
    },
  };
}

export function formatEv(value: number | null): string {
  return value === null ? '—' : `${formatDecimal(value, 4)} eV`;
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


// QPE operator control bounds mirrored from the Python backend contract
// (MIN/MAX_QPE_EVALUATION_QUBITS, shots range, target_accuracy_mha range).
// The server remains authoritative; these client checks fail closed before
// dispatch and prevent silently sending an invalid/under-resolved request.
export const QPE_N_EVAL_LIMITS = { min: 3, max: 12 } as const;
export const QPE_SHOTS_LIMITS = { min: 128, max: 50000 } as const;
export const QPE_TARGET_ACCURACY_MHA_LIMITS = { min: 0.01, max: 1000 } as const;

export interface QpeControls {
  n_eval: number;
  target_accuracy_mha: number | null;
  shots: number;
  seed: number;
}

export function parseQpeControls(input: {
  nEval: string;
  targetAccuracyMha: string;
  shots: string;
  seed: string;
}): { ok: true; value: QpeControls } | { ok: false; error: string } {
  const rawN = input.nEval.trim();
  if (!/^\d+$/.test(rawN)) return { ok: false, error: 'QPE n_eval must be an integer' };
  const nEval = Number(rawN);
  if (!Number.isSafeInteger(nEval) || nEval < QPE_N_EVAL_LIMITS.min || nEval > QPE_N_EVAL_LIMITS.max) {
    return { ok: false, error: `QPE n_eval must be in [${QPE_N_EVAL_LIMITS.min},${QPE_N_EVAL_LIMITS.max}]` };
  }
  const rawTarget = input.targetAccuracyMha.trim();
  let target: number | null = null;
  if (rawTarget !== '') {
    const parsed = Number(rawTarget);
    if (!Number.isFinite(parsed) || parsed < QPE_TARGET_ACCURACY_MHA_LIMITS.min || parsed > QPE_TARGET_ACCURACY_MHA_LIMITS.max) {
      return { ok: false, error: `QPE target accuracy must be in [${QPE_TARGET_ACCURACY_MHA_LIMITS.min},${QPE_TARGET_ACCURACY_MHA_LIMITS.max}] mHa` };
    }
    target = parsed;
  }
  const rawShots = input.shots.trim();
  if (!/^\d+$/.test(rawShots)) return { ok: false, error: 'QPE shots must be an integer' };
  const shots = Number(rawShots);
  if (!Number.isSafeInteger(shots) || shots < QPE_SHOTS_LIMITS.min || shots > QPE_SHOTS_LIMITS.max) {
    return { ok: false, error: `QPE shots must be in [${QPE_SHOTS_LIMITS.min},${QPE_SHOTS_LIMITS.max}]` };
  }
  const rawSeed = input.seed.trim();
  if (!/^-?\d+$/.test(rawSeed)) return { ok: false, error: 'QPE seed must be an integer' };
  const seed = Number(rawSeed);
  if (!Number.isSafeInteger(seed)) return { ok: false, error: 'QPE seed must be a safe integer' };
  return { ok: true, value: { n_eval: nEval, target_accuracy_mha: target, shots, seed } };
}

/** Bounded chemistry POST helper (same-origin/API_BASE via apiFetch). */
export async function postChemistryJson(
  path: string,
  body: Record<string, unknown>,
  operatorToken?: string,
): Promise<{ ok: boolean; payload?: Record<string, unknown>; error?: string }> {
  try {
    // Console and bridge are separate origins in production (Next console vs
    // kubonad API); direct chemistry routes must target API_BASE like every
    // other API helper instead of the Console origin (which 404s).
    const url = path.startsWith('http') ? path : `${API_BASE}${path}`;
    const token = (operatorToken || '').trim();
    const res = await apiFetch(url, {
      method: 'POST', cache: 'no-store',
      headers: {
        ...authHeaders({ 'Content-Type': 'application/json' }),
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
      },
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
