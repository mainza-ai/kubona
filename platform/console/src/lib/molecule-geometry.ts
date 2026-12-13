/**
 * Shared molecule geometry for the 2D workbench and the 3D observatory.
 *
 * Coordinates come from: an explicit XYZ block, a recorded optimized geometry,
 * RDKit 2D coordinates served by the chemistry bridge, or a small built-in set
 * of exact experimental geometries. Unknown non-chemical targets REFUSE — no
 * silent H2 substitution.
 */

export interface MoleculeAtom {
  element: string;
  x: number;
  y: number;
  z?: number;
}

export interface MoleculeGeometry {
  atoms: MoleculeAtom[];
  bonds: Array<[number, number]>;
  source: 'builtin' | 'xyz' | 'recorded' | 'rdkit';
  label: string;
}

const BUILTINS: Record<string, { atoms: Array<[string, number, number, number]>; bonds: Array<[number, number]> }> = {
  H2: {
    atoms: [['H', -0.37, 0, 0], ['H', 0.37, 0, 0]],
    bonds: [[0, 1]],
  },
  H2O: {
    atoms: [
      ['O', 0, 0, 0],
      ['H', 0.756, 0.585, 0],
      ['H', -0.756, 0.585, 0],
    ],
    bonds: [[0, 1], [0, 2]],
  },
  LIH: {
    atoms: [['Li', -0.8, 0, 0], ['H', 0.8, 0, 0]],
    bonds: [[0, 1]],
  },
  BEH2: {
    atoms: [['Be', 0, 0, 0], ['H', -1.3, 0, 0], ['H', 1.3, 0, 0]],
    bonds: [[0, 1], [0, 2]],
  },
  CH4: {
    atoms: [
      ['C', 0, 0, 0], ['H', 0.63, 0.63, 0.63], ['H', -0.63, -0.63, 0.63],
      ['H', -0.63, 0.63, -0.63], ['H', 0.63, -0.63, -0.63],
    ],
    bonds: [[0, 1], [0, 2], [0, 3], [0, 4]],
  },
  NH3: {
    atoms: [['N', 0, 0.1, 0], ['H', 0.94, -0.35, 0], ['H', -0.47, -0.35, 0.81], ['H', -0.47, -0.35, -0.81]],
    bonds: [[0, 1], [0, 2], [0, 3]],
  },
  CO2: {
    atoms: [['C', 0, 0, 0], ['O', -1.16, 0, 0], ['O', 1.16, 0, 0]],
    bonds: [[0, 1], [0, 2]],
  },
  N2: {
    atoms: [['N', -0.55, 0, 0], ['N', 0.55, 0, 0]],
    bonds: [[0, 1]],
  },
  HF: {
    atoms: [['H', -0.46, 0, 0], ['F', 0.46, 0, 0]],
    bonds: [[0, 1]],
  },
};

/** Normalize a campaign target to a builtin key, or null when unknown. */
export function builtinKey(system: string | undefined, molecule?: string | undefined): string | null {
  const raw = `${molecule ?? ''} ${system ?? ''}`.toUpperCase();
  for (const key of Object.keys(BUILTINS)) {
    if (new RegExp(`(^|[^A-Z0-9])${key}([^A-Z0-9]|$)`).test(raw)) return key;
  }
  if (raw.includes('WATER')) return 'H2O';
  if (raw.includes('HYDROGEN')) return 'H2';
  if (raw.includes('LITHIUM')) return 'LIH';
  if (raw.includes('BERYLLIUM')) return 'BEH2';
  if (raw.includes('AMMONIA')) return 'NH3';
  if (raw.includes('METHANE')) return 'CH4';
  if (raw.includes('NITROGEN')) return 'N2';
  if (raw.includes('CARBON DIOXIDE')) return 'CO2';
  return null;
}

export function builtinGeometry(key: string): MoleculeGeometry | null {
  const b = BUILTINS[key];
  if (!b) return null;
  return {
    atoms: b.atoms.map(([element, x, y, z]) => ({ element, x, y, z })),
    bonds: b.bonds,
    source: 'builtin',
    label: key,
  };
}

/** Parse a plain XYZ block (count/comment lines optional). */
export function parseXyz(text: string): MoleculeGeometry | null {
  const lines = text.split(/\r?\n/).map((l) => l.trim()).filter(Boolean);
  if (lines.length === 0) return null;
  let start = 0;
  const declared = Number(lines[0]);
  if (Number.isInteger(declared) && declared >= 1) {
    start = 1;
    if (lines[1] && /[A-Za-z]/.test(lines[1]) && lines[1].split(/\s+/).length < 4) start = 2;
  }
  const atoms: MoleculeAtom[] = [];
  for (const line of lines.slice(start)) {
    const parts = line.split(/\s+/);
    if (parts.length < 4) continue;
    const element = parts[0];
    const x = Number(parts[1]);
    const y = Number(parts[2]);
    const z = Number(parts[3]);
    if (!/^[A-Z][a-z]?$/.test(element) || ![x, y, z].every(Number.isFinite)) continue;
    atoms.push({ element, x, y, z });
  }
  if (atoms.length === 0) return null;
  // Bond by covalent-radius distance; good enough for the visual scaffold and
  // honest about being inferred rather than a quantum chemistry bond order.
  const radii: Record<string, number> = { H: 0.31, Li: 1.28, Be: 0.96, B: 0.84, C: 0.76, N: 0.71, O: 0.66, F: 0.57, P: 1.07, S: 1.05, Cl: 1.02, Br: 1.2, I: 1.39 };
  const bonds: Array<[number, number]> = [];
  for (let i = 0; i < atoms.length; i += 1) {
    for (let j = i + 1; j < atoms.length; j += 1) {
      const d = Math.hypot(atoms[i].x - atoms[j].x, atoms[i].y - atoms[j].y, (atoms[i].z ?? 0) - (atoms[j].z ?? 0));
      const limit = (radii[atoms[i].element] ?? 0.8) + (radii[atoms[j].element] ?? 0.8) + 0.45;
      if (d > 0.1 && d <= limit) bonds.push([i, j]);
    }
  }
  return { atoms, bonds, source: 'xyz', label: 'XYZ geometry' };
}

/** Normalize a recorded optimized geometry. */
export function recordedGeometry(raw: unknown): MoleculeGeometry | null {
  if (!Array.isArray(raw) || raw.length === 0) return null;
  const atoms: MoleculeAtom[] = [];
  for (const item of raw) {
    const r = item as Record<string, unknown>;
    const element = typeof r.symbol === 'string' ? r.symbol : typeof r.element === 'string' ? r.element : '';
    const x = Number(r.x); const y = Number(r.y); const z = Number(r.z ?? 0);
    if (!element || ![x, y, z].every(Number.isFinite)) continue;
    atoms.push({ element, x, y, z });
  }
  if (atoms.length === 0) return null;
  return { atoms, bonds: inferBonds(atoms), source: 'recorded', label: 'Recorded optimized geometry' };
}

/** Normalize the RDKit geometry served in the ADMET payload. */
export function admetGeometry(payload: Record<string, unknown> | null | undefined): MoleculeGeometry | null {
  if (!payload || !Array.isArray(payload.atoms) || payload.atoms.length === 0) return null;
  const atoms: MoleculeAtom[] = [];
  for (const item of payload.atoms) {
    const r = item as Record<string, unknown>;
    const element = typeof r.element === 'string' ? r.element : '';
    const x = Number(r.x); const y = Number(r.y); const z = Number(r.z ?? 0);
    if (!element || ![x, y, z].every(Number.isFinite)) continue;
    atoms.push({ element, x, y, z });
  }
  if (atoms.length === 0) return null;
  const bonds: Array<[number, number]> = [];
  if (Array.isArray(payload.bonds)) {
    for (const b of payload.bonds) {
      if (Array.isArray(b) && b.length >= 2 && b.every((n) => Number.isInteger(n) && n >= 0 && n < atoms.length)) {
        bonds.push([Number(b[0]), Number(b[1])]);
      }
    }
  }
  return { atoms, bonds: bonds.length > 0 ? bonds : inferBonds(atoms), source: 'rdkit', label: String(payload.smiles ?? 'SMILES geometry') };
}

function inferBonds(atoms: MoleculeAtom[]): Array<[number, number]> {
  const radii: Record<string, number> = { H: 0.31, Li: 1.28, Be: 0.96, B: 0.84, C: 0.76, N: 0.71, O: 0.66, F: 0.57, P: 1.07, S: 1.05, Cl: 1.02, Br: 1.2, I: 1.39 };
  const bonds: Array<[number, number]> = [];
  for (let i = 0; i < atoms.length; i += 1) {
    for (let j = i + 1; j < atoms.length; j += 1) {
      const d = Math.hypot(atoms[i].x - atoms[j].x, atoms[i].y - atoms[j].y, (atoms[i].z ?? 0) - (atoms[j].z ?? 0));
      const limit = (radii[atoms[i].element] ?? 0.8) + (radii[atoms[j].element] ?? 0.8) + 0.45;
      if (d > 0.1 && d <= limit) bonds.push([i, j]);
    }
  }
  return bonds;
}

/** Project 3D coordinates into a centered 2D viewbox. */
export function project2D(geometry: MoleculeGeometry, width: number, height: number, padding = 24) {
  const xs = geometry.atoms.map((a) => a.x);
  const ys = geometry.atoms.map((a) => a.y);
  const minX = Math.min(...xs); const maxX = Math.max(...xs);
  const minY = Math.min(...ys); const maxY = Math.max(...ys);
  const spanX = Math.max(maxX - minX, 1e-6); const spanY = Math.max(maxY - minY, 1e-6);
  const scale = Math.min((width - 2 * padding) / spanX, (height - 2 * padding) / spanY);
  const cx = (minX + maxX) / 2; const cy = (minY + maxY) / 2;
  return geometry.atoms.map((a) => ({
    ...a,
    px: width / 2 + (a.x - cx) * scale,
    py: height / 2 - (a.y - cy) * scale,
  }));
}

/** Angle in degrees at `b` for atoms a-b-c. */
export function bondAngle(geometry: MoleculeGeometry, a: number, b: number, c: number): number | null {
  const A = geometry.atoms[a]; const B = geometry.atoms[b]; const C = geometry.atoms[c];
  if (!A || !B || !C) return null;
  const v1 = [A.x - B.x, A.y - B.y, (A.z ?? 0) - (B.z ?? 0)];
  const v2 = [C.x - B.x, C.y - B.y, (C.z ?? 0) - (B.z ?? 0)];
  const dot = v1[0] * v2[0] + v1[1] * v2[1] + v1[2] * v2[2];
  const n1 = Math.hypot(...v1); const n2 = Math.hypot(...v2);
  if (n1 === 0 || n2 === 0) return null;
  return (Math.acos(Math.max(-1, Math.min(1, dot / (n1 * n2)))) * 180) / Math.PI;
}
