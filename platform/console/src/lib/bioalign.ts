/**
 * BioAlign Studio pure helpers: client-side structure preview (authoritative
 * validation stays on the Go/Python rail), linked-view projection, alignment
 * pair mapping, result evidence-gate decoder, run-spec builder, and validation
 * brief generation. No network, no scoring claims beyond what the server
 * returned, and no fabricated metrics.
 */
import { asRecord } from '@/lib/guards';
import { formatDecimal, formatPercent } from '@/lib/format-science';

export const BIO_MAX_STRUCTURE_BYTES = 512 * 1024;
export const BIO_MAX_TOTAL_BYTES = 2 * 1024 * 1024;
export const BIO_MAX_TARGETS = 8;
export const BIO_MIN_CHAIN_RESIDUES = 10;
export const BIO_MAX_CHAIN_RESIDUES = 600;

export type BioMode = 'align' | 'search';
export type BioResidueConfidenceLevel = 'high' | 'medium' | 'low' | 'very-low';

export interface BioResidue {
  index: number;
  label: string;
  number: string;
  insertion: string;
  name: string;
  oneLetter: string;
  x: number;
  y: number;
  z: number;
  confidence: number | null;
}

export interface BioChain {
  id: string;
  residues: BioResidue[];
}

export type BioPreviewResult =
  | {
      ok: true;
      format: 'pdb' | 'cif';
      predicted: boolean;
      bytes: number;
      chains: BioChain[];
      warnings: string[];
    }
  | {
      ok: false;
      error: string;
      bytes: number;
      format: 'pdb' | 'cif' | null;
    };

const AA3_TO_1: Record<string, string> = {
  ALA: 'A', ARG: 'R', ASN: 'N', ASP: 'D', CYS: 'C',
  GLN: 'Q', GLU: 'E', GLY: 'G', HIS: 'H', ILE: 'I',
  LEU: 'L', LYS: 'K', MET: 'M', PHE: 'F', PRO: 'P',
  SER: 'S', THR: 'T', TRP: 'W', TYR: 'Y', VAL: 'V',
  MSE: 'M', SEC: 'U', PYL: 'O',
};

const PREDICTED_MARKERS = ['ALPHAFOLD', 'ESMFOLD', 'PLDDT', '_MA_QA_METRIC', 'PREDICTED ALIGNED ERROR'];

export function utf8Bytes(text: string): number {
  return new TextEncoder().encode(text).length;
}

function looksPredicted(text: string): boolean {
  const head = text.slice(0, 50000).toUpperCase();
  if (PREDICTED_MARKERS.some((marker) => head.includes(marker))) return true;
  return /_ENTRY\.ID\s+AF-/i.test(text.slice(0, 50000));
}

function detectFormat(text: string): 'pdb' | 'cif' | null {
  const head = text.trimStart().slice(0, 200000);
  if (text.slice(0, 200000).includes('_atom_site.') || head.startsWith('data_')) return 'cif';
  if (/^(ATOM  |HETATM|HEADER|TITLE )/m.test(text)) return 'pdb';
  return null;
}

interface RawAtom {
  chain: string;
  seq: string;
  insertion: string;
  comp: string;
  atom: string;
  alt: string;
  x: number;
  y: number;
  z: number;
  bfactor: number;
}

function chooseAltloc(candidates: RawAtom[]): RawAtom {
  const rank = (alt: string): number => {
    const clean = alt.trim();
    if (clean === '' || clean === '.' || clean === '?') return 0;
    if (clean === 'A') return 1;
    return 2;
  };
  return [...candidates].sort((a, b) => {
    const rankDiff = rank(a.alt) - rank(b.alt);
    return rankDiff !== 0 ? rankDiff : a.alt.localeCompare(b.alt);
  })[0];
}

function buildChains(atoms: RawAtom[], predicted: boolean, warnings: string[]): BioChain[] {
  const seenChains: string[] = [];
  const grouped = new Map<string, RawAtom[]>();
  for (const atom of atoms) {
    if (!grouped.has(atom.chain)) {
      grouped.set(atom.chain, []);
      seenChains.push(atom.chain);
    }
    grouped.get(atom.chain)!.push(atom);
  }
  const chains: BioChain[] = [];
  for (const chainId of seenChains) {
    const chainAtoms = grouped.get(chainId) ?? [];
    const residueOrder: string[] = [];
    const byResidue = new Map<string, RawAtom[]>();
    for (const atom of chainAtoms) {
      const key = `${atom.seq}\u0000${atom.insertion}`;
      if (!byResidue.has(key)) {
        byResidue.set(key, []);
        residueOrder.push(key);
      }
      byResidue.get(key)!.push(atom);
    }
    const residues: BioResidue[] = [];
    let missingCa = 0;
    for (const key of residueOrder) {
      const entries = byResidue.get(key) ?? [];
      const ca = entries.filter((entry) => entry.atom.toUpperCase() === 'CA');
      if (ca.length === 0) {
        missingCa += 1;
        continue;
      }
      const chosen = chooseAltloc(ca);
      const oneLetter = AA3_TO_1[chosen.comp.toUpperCase()];
      if (!oneLetter) continue;
      residues.push({
        index: residues.length,
        label: `${chosen.seq}${chosen.insertion}`.trim(),
        number: chosen.seq,
        insertion: chosen.insertion,
        name: chosen.comp.toUpperCase(),
        oneLetter,
        x: chosen.x,
        y: chosen.y,
        z: chosen.z,
        confidence: predicted ? chosen.bfactor : null,
      });
    }
    if (missingCa > 0) warnings.push(`Chain ${chainId}: skipped ${missingCa} residue(s) without a CA atom.`);
    if (residues.length > BIO_MAX_CHAIN_RESIDUES) {
      warnings.push(`Chain ${chainId} has ${residues.length} residues; limit is ${BIO_MAX_CHAIN_RESIDUES}.`);
      continue;
    }
    if (residues.length < BIO_MIN_CHAIN_RESIDUES) {
      warnings.push(`Chain ${chainId} has ${residues.length} usable residue(s); at least ${BIO_MIN_CHAIN_RESIDUES} required.`);
      continue;
    }
    chains.push({ id: chainId, residues });
  }
  return chains;
}

function finiteNumber(raw: unknown): number | null {
  const value = typeof raw === 'number' ? raw : Number(raw);
  return Number.isFinite(value) ? value : null;
}

function parsePdb(text: string, predicted: boolean, warnings: string[]): BioChain[] {
  const atoms: RawAtom[] = [];
  let seenModel = false;
  const lines = text.split(/\r?\n/);
  for (const line of lines) {
    if (line.startsWith('MODEL ')) {
      if (seenModel) break;
      seenModel = true;
      continue;
    }
    if (line.startsWith('ENDMDL') && seenModel) break;
    const record = line.slice(0, 6);
    if (record !== 'ATOM  ' && record !== 'HETATM') continue;
    if (line.length < 54) continue;
    const comp = line.slice(17, 20).trim().toUpperCase();
    if (!(comp in AA3_TO_1)) continue;
    const atom = line.slice(12, 16).trim();
    const x = finiteNumber(line.slice(30, 38).trim());
    const y = finiteNumber(line.slice(38, 46).trim());
    const z = finiteNumber(line.slice(46, 54).trim());
    if (x === null || y === null || z === null) {
      warnings.push('Skipped PDB atom row with non-finite coordinates.');
      continue;
    }
    const bRaw = line.length >= 66 ? line.slice(60, 66).trim() : '';
    const bfactor = finiteNumber(bRaw) ?? 0;
    const icode = line.slice(26, 27).trim();
    atoms.push({
      chain: line.slice(21, 22).trim() || '_',
      seq: line.slice(22, 26).trim(),
      insertion: icode === '' || icode === '?' ? '' : icode,
      comp,
      atom,
      alt: line.slice(16, 17).trim(),
      x, y, z, bfactor,
    });
  }
  return buildChains(atoms, predicted, warnings);
}

interface CifToken {
  value: string;
  quoted: boolean;
}

function tokenizeCif(text: string): CifToken[] {
  const lines = text.split(/\r?\n/);
  const tokens: CifToken[] = [];
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    if (line.startsWith(';')) {
      const parts = [line.slice(1)];
      i += 1;
      while (i < lines.length && !lines[i].startsWith(';')) {
        parts.push(lines[i]);
        i += 1;
      }
      if (i >= lines.length) throw new Error('Unterminated mmCIF semicolon text field.');
      tokens.push({ value: parts.join('\n'), quoted: true });
      i += 1;
      continue;
    }
    let pos = 0;
    while (pos < line.length) {
      const ch = line[pos];
      if (/\s/.test(ch)) {
        pos += 1;
        continue;
      }
      if (ch === '#') break;
      if (ch === "'" || ch === '"') {
        const quote = ch;
        pos += 1;
        let value = '';
        let closed = false;
        while (pos < line.length) {
          const current = line[pos];
          if (current === quote && (pos + 1 === line.length || /\s/.test(line[pos + 1]))) {
            pos += 1;
            closed = true;
            break;
          }
          value += current;
          pos += 1;
        }
        tokens.push({ value: closed ? value : value || line.slice(pos), quoted: true });
        continue;
      }
      const start = pos;
      while (pos < line.length && !/\s/.test(line[pos]) && line[pos] !== '#') pos += 1;
      tokens.push({ value: line.slice(start, pos), quoted: false });
    }
    i += 1;
  }
  return tokens;
}

function findAtomSiteLoop(tokens: CifToken[]): { columns: string[]; rows: string[][] } | null {
  let index = 0;
  while (index < tokens.length) {
    const token = tokens[index];
    if (!token.quoted && token.value === 'loop_') {
      index += 1;
      const columns: string[] = [];
      while (index < tokens.length) {
        const head = tokens[index];
        if (!head.quoted && head.value.startsWith('_') && head.value.includes('.')) {
          columns.push(head.value);
          index += 1;
        } else {
          break;
        }
      }
      if (columns.length === 0) throw new Error('mmCIF loop_ is missing column names.');
      const isAtomSite = columns.some((col) => col.startsWith('_atom_site.'));
      if (isAtomSite) {
        const rows: string[][] = [];
        let row: string[] = [];
        while (index < tokens.length) {
          const cell = tokens[index];
          if (!cell.quoted && (
            cell.value === 'loop_' ||
            cell.value.startsWith('_') ||
            cell.value.startsWith('data_') ||
            cell.value.startsWith('save_')
          )) break;
          row.push(cell.value);
          index += 1;
          if (row.length === columns.length) {
            rows.push(row);
            row = [];
          }
        }
        if (row.length > 0) throw new Error(`mmCIF _atom_site loop has a truncated row (${row.length} of ${columns.length}).`);
        return { columns, rows };
      }
      while (index < tokens.length) {
        const cell = tokens[index];
        if (!cell.quoted && (
          cell.value === 'loop_' ||
          cell.value.startsWith('_') ||
          cell.value.startsWith('data_') ||
          cell.value.startsWith('save_')
        )) break;
        index += 1;
      }
      continue;
    }
    index += 1;
  }
  return null;
}

function cellValue(value: string | undefined): string {
  if (value === undefined || value === '.' || value === '?') return '';
  return value.trim();
}

function parseCif(text: string, predicted: boolean, warnings: string[]): BioChain[] {
  const { columns, rows } = findAtomSiteLoop(tokenizeCif(text)) ?? { columns: [], rows: [] };
  if (columns.length === 0) throw new Error('mmCIF input contains no _atom_site loop.');
  const col = (names: string[]): number => {
    for (const name of names) {
      const found = columns.indexOf(name);
      if (found >= 0) return found;
    }
    return -1;
  };
  const idx = {
    atom: col(['_atom_site.label_atom_id', '_atom_site.auth_atom_id']),
    alt: col(['_atom_site.label_alt_id', '_atom_site.auth_alt_id']),
    comp: col(['_atom_site.label_comp_id', '_atom_site.auth_comp_id']),
    labelChain: col(['_atom_site.label_asym_id']),
    authChain: col(['_atom_site.auth_asym_id']),
    seq: col(['_atom_site.auth_seq_id', '_atom_site.label_seq_id']),
    ins: col(['_atom_site.pdbx_PDB_ins_code']),
    x: col(['_atom_site.Cartn_x']),
    y: col(['_atom_site.Cartn_y']),
    z: col(['_atom_site.Cartn_z']),
    b: col(['_atom_site.B_iso_or_equiv']),
    model: col(['_atom_site.pdbx_PDB_model_num']),
  };
  for (const key of ['atom', 'comp', 'seq', 'x', 'y', 'z'] as const) {
    if (idx[key] < 0) throw new Error(`mmCIF _atom_site loop is missing a required ${key} column.`);
  }
  const atoms: RawAtom[] = [];
  let selectedModel: string | null = null;
  for (const row of rows) {
    if (idx.model >= 0) {
      const model = cellValue(row[idx.model]);
      if (selectedModel === null) selectedModel = model;
      if (model !== selectedModel) continue;
    }
    const comp = cellValue(row[idx.comp]).toUpperCase();
    if (!(comp in AA3_TO_1)) continue;
    const x = finiteNumber(cellValue(row[idx.x]));
    const y = finiteNumber(cellValue(row[idx.y]));
    const z = finiteNumber(cellValue(row[idx.z]));
    if (x === null || y === null || z === null) {
      warnings.push('Skipped mmCIF atom row with non-finite coordinates.');
      continue;
    }
    const authChain = idx.authChain >= 0 ? cellValue(row[idx.authChain]) : '';
    const labelChain = idx.labelChain >= 0 ? cellValue(row[idx.labelChain]) : '';
    const bRaw = idx.b >= 0 ? cellValue(row[idx.b]) : '';
    atoms.push({
      chain: authChain || labelChain || '_',
      seq: cellValue(row[idx.seq]),
      insertion: idx.ins >= 0 ? cellValue(row[idx.ins]) : '',
      comp,
      atom: cellValue(row[idx.atom]),
      alt: idx.alt >= 0 ? cellValue(row[idx.alt]) : '',
      x, y, z,
      bfactor: finiteNumber(bRaw) ?? 0,
    });
  }
  return buildChains(atoms, predicted, warnings);
}

export function parseBioStructurePreview(text: string, format: 'auto' | 'pdb' | 'cif' = 'auto'): BioPreviewResult {
  const bytes = utf8Bytes(text);
  if (!text.trim()) {
    return { ok: false, error: 'Structure text is empty.', bytes, format: null };
  }
  if (bytes > BIO_MAX_STRUCTURE_BYTES) {
    return { ok: false, error: `Structure is ${bytes} bytes; limit is ${BIO_MAX_STRUCTURE_BYTES}.`, bytes, format: null };
  }
  const detected = format === 'auto' ? detectFormat(text) : format;
  if (detected !== 'pdb' && detected !== 'cif') {
    return { ok: false, error: 'Unrecognized structure format: paste first-model PDB or mmCIF text.', bytes, format: null };
  }
  if (detected === 'cif' && format === 'pdb') {
    return { ok: false, error: 'PDB format was requested but no PDB records were found.', bytes, format: 'cif' };
  }
  const predicted = looksPredicted(text);
  const warnings: string[] = [];
  try {
    const chains = detected === 'cif' ? parseCif(text, predicted, warnings) : parsePdb(text, predicted, warnings);
    if (chains.length === 0) {
      const detail = warnings.length > 0 ? ` ${warnings[0]}` : '';
      return {
        ok: false,
        error: `No usable protein chain (>=${BIO_MIN_CHAIN_RESIDUES} standard residues with C-alpha atoms).${detail}`,
        bytes,
        format: detected,
      };
    }
    return { ok: true, format: detected, predicted, bytes, chains, warnings };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : 'Could not parse structure preview.', bytes, format: detected };
  }
}

export function resolvePreviewChain(preview: BioPreviewResult, requestedChain?: string | null): BioChain | null {
  if (!preview.ok) return null;
  const wanted = (requestedChain ?? '').trim();
  if (wanted) {
    return preview.chains.find((chain) => chain.id === wanted) ?? null;
  }
  return preview.chains[0] ?? null;
}

export interface BioConfidenceSegment {
  from: number;
  to: number;
  level: BioResidueConfidenceLevel;
}

export interface BioConfidenceSummary {
  available: boolean;
  mean: number | null;
  min: number | null;
  lowCount: number;
  total: number;
  segments: BioConfidenceSegment[];
}

export function confidenceLevel(value: number): BioResidueConfidenceLevel {
  if (value >= 90) return 'high';
  if (value >= 70) return 'medium';
  if (value >= 50) return 'low';
  return 'very-low';
}

export function summarizeBioConfidence(chain: BioChain): BioConfidenceSummary {
  const values = chain.residues.map((residue) => residue.confidence);
  const finite = values.filter((value): value is number => value !== null && Number.isFinite(value));
  if (finite.length === 0) {
    return { available: false, mean: null, min: null, lowCount: 0, total: chain.residues.length, segments: [] };
  }
  const mean = finite.reduce((sum, value) => sum + value, 0) / finite.length;
  const min = Math.min(...finite);
  const lowCount = finite.filter((value) => value < 70).length;
  const segments: BioConfidenceSegment[] = [];
  let segmentStart = 0;
  let previousLevel: BioResidueConfidenceLevel | null = null;
  values.forEach((value, index) => {
    if (value === null || !Number.isFinite(value)) return;
    const level = confidenceLevel(value);
    if (previousLevel === null) {
      segmentStart = index;
      previousLevel = level;
    } else if (level !== previousLevel) {
      segments.push({ from: segmentStart, to: index, level: previousLevel });
      segmentStart = index;
      previousLevel = level;
    }
  });
  if (previousLevel !== null) {
    segments.push({ from: segmentStart, to: values.length, level: previousLevel });
  }
  return { available: true, mean, min, lowCount, total: finite.length, segments };
}

export type BioPoint = [number, number, number];

export interface BioProjectedPoint {
  x: number;
  y: number;
  depth: number;
}

export interface BioProjection {
  points: BioProjectedPoint[];
  center: BioPoint;
  radius: number;
  scale: number;
}

export function transformBioPoint(point: BioPoint, rotation: number[][], translation: number[]): BioPoint {
  const [x, y, z] = point;
  const tx = Array.isArray(translation) ? translation : [0, 0, 0];
  const r = Array.isArray(rotation) ? rotation : [];
  const row = (index: number): number[] => (Array.isArray(r[index]) ? r[index] : index === 0 ? [1, 0, 0] : index === 1 ? [0, 1, 0] : [0, 0, 1]);
  const [r0, r1, r2] = [row(0), row(1), row(2)];
  return [
    r0[0] * x + r0[1] * y + r0[2] * z + (tx[0] ?? 0),
    r1[0] * x + r1[1] * y + r1[2] * z + (tx[1] ?? 0),
    r2[0] * x + r2[1] * y + r2[2] * z + (tx[2] ?? 0),
  ];
}

export function projectBioCloud(
  points: ReadonlyArray<BioPoint>,
  width: number,
  height: number,
  yaw: number,
  pitch: number,
  zoom = 1,
): BioProjection {
  if (points.length === 0) {
    return { points: [], center: [0, 0, 0], radius: 0, scale: 1 };
  }
  const min: BioPoint = [Infinity, Infinity, Infinity];
  const max: BioPoint = [-Infinity, -Infinity, -Infinity];
  for (const point of points) {
    for (let axis = 0; axis < 3; axis += 1) {
      min[axis] = Math.min(min[axis], point[axis]);
      max[axis] = Math.max(max[axis], point[axis]);
    }
  }
  const center: BioPoint = [(min[0] + max[0]) / 2, (min[1] + max[1]) / 2, (min[2] + max[2]) / 2];
  let radius = 0;
  for (const point of points) {
    const dx = point[0] - center[0];
    const dy = point[1] - center[1];
    const dz = point[2] - center[2];
    radius = Math.max(radius, Math.hypot(dx, dy, dz));
  }
  const safeRadius = Math.max(radius, 1);
  const safeZoom = Number.isFinite(zoom) && zoom > 0 ? zoom : 1;
  const padding = Math.min(width, height) * 0.13;
  const scale = ((Math.min(width, height) / 2 - padding) * safeZoom) / safeRadius;
  const cy = Math.cos(yaw);
  const sy = Math.sin(yaw);
  const cp = Math.cos(pitch);
  const sp = Math.sin(pitch);
  const projected = points.map((point): BioProjectedPoint => {
    const x = point[0] - center[0];
    const y = point[1] - center[1];
    const z = point[2] - center[2];
    // Yaw around Y then pitch around X; orthographic projection preserves
    // scale links across the sequence mosaic and the evidence ledger.
    const x1 = x * cy + z * sy;
    const z1 = -x * sy + z * cy;
    const y2 = y * cp - z1 * sp;
    const z2 = y * sp + z1 * cp;
    return { x: width / 2 + x1 * scale, y: height / 2 - y2 * scale, depth: z2 };
  });
  return { points: projected, center, radius, scale };
}

export interface BioPair {
  query: string;
  target: string;
}

export interface BioMappedPair {
  qIdx: number;
  tIdx: number;
  qLabel: string;
  tLabel: string;
}

export interface BioMappedBlock {
  pairs: BioMappedPair[];
  qStart: number;
  qEnd: number;
  tStart: number;
  tEnd: number;
}

export interface BioAlignmentMapping {
  pairs: BioMappedPair[];
  blocks: BioMappedBlock[];
  unmatched: number;
}

export function mapBioAlignment(pairs: BioPair[], queryChain: BioChain, targetChain: BioChain): BioAlignmentMapping {
  const qByLabel = new Map<string, number>();
  const tByLabel = new Map<string, number>();
  queryChain.residues.forEach((residue, index) => qByLabel.set(residue.label, index));
  targetChain.residues.forEach((residue, index) => tByLabel.set(residue.label, index));
  const mapped: BioMappedPair[] = [];
  let unmatched = 0;
  for (const pair of pairs) {
    const qIdx = qByLabel.get(pair.query);
    const tIdx = tByLabel.get(pair.target);
    if (qIdx === undefined || tIdx === undefined) {
      unmatched += 1;
      continue;
    }
    mapped.push({ qIdx, tIdx, qLabel: pair.query, tLabel: pair.target });
  }
  mapped.sort((a, b) => (a.qIdx !== b.qIdx ? a.qIdx - b.qIdx : a.tIdx - b.tIdx));
  const blocks: BioMappedBlock[] = [];
  let current: BioMappedPair[] = [];
  const flush = () => {
    if (current.length === 0) return;
    blocks.push({
      pairs: current,
      qStart: current[0].qIdx,
      qEnd: current[current.length - 1].qIdx,
      tStart: current[0].tIdx,
      tEnd: current[current.length - 1].tIdx,
    });
    current = [];
  };
  for (const pair of mapped) {
    const previous = current[current.length - 1];
    if (previous && (pair.qIdx !== previous.qIdx + 1 || pair.tIdx !== previous.tIdx + 1)) {
      flush();
    }
    current.push(pair);
  }
  flush();
  return { pairs: mapped, blocks, unmatched };
}

export interface BioRange {
  start: string | null;
  end: string | null;
}

export interface BioHit {
  rank: number;
  query_id: string;
  target_id: string;
  tm_score: number;
  tm_score_query: number;
  tm_score_target: number;
  rmsd: number;
  aligned_residues: number;
  sequence_identity: number;
  coverage: number;
  query_coverage: number;
  target_coverage: number;
  query_length: number;
  target_length: number;
  query_range: BioRange;
  target_range: BioRange;
  rotation: number[][];
  translation: number[];
  pairs: BioPair[];
  blocks: Record<string, unknown>[];
  iterations: number;
  descriptor: string;
}

export interface BioStructureMeta {
  id: string;
  format: string;
  chain: string;
  residues_total: number | null;
  residues_considered: number | null;
  predicted_model: boolean;
  source_sha256: string;
  warnings: string[];
  confidence_mask: Record<string, unknown>;
}

export interface BioAlgorithmInfo {
  name: string;
  version: string;
  deterministic: boolean;
  z_score: null;
  note: string;
  tm_d0_formula: string;
  tm_score_normalization: string;
}

export interface BioAlignResult {
  success: true;
  kind: 'bio_align';
  mode: BioMode;
  algorithm: BioAlgorithmInfo;
  evidence_class: 'computational_structure_alignment';
  experimental_validation: 'not_assessed';
  claimable: false;
  measured: false;
  hardware: false;
  discovery_claim: false;
  epistemic_note: string;
  query: BioStructureMeta | null;
  targets: BioStructureMeta[];
  hits: BioHit[];
  best: BioHit;
  hit_count_total: number;
  top_k: number;
  input_sha256: string;
  limitations: string[];
}

function rangeFrom(raw: unknown): BioRange {
  const record = asRecord(raw);
  const start = typeof record.start === 'string' ? record.start : null;
  const end = typeof record.end === 'string' ? record.end : null;
  return { start, end };
}

function structureMetaFrom(raw: unknown, fallbackId: string): BioStructureMeta | null {
  if (!raw || typeof raw !== 'object') return null;
  const record = asRecord(raw);
  return {
    id: typeof record.id === 'string' ? record.id : fallbackId,
    format: typeof record.format === 'string' ? record.format : '',
    chain: typeof record.chain === 'string' ? record.chain : '',
    residues_total: typeof record.residues_total === 'number' && Number.isFinite(record.residues_total) ? record.residues_total : null,
    residues_considered: typeof record.residues_considered === 'number' && Number.isFinite(record.residues_considered) ? record.residues_considered : null,
    predicted_model: record.predicted_model === true,
    source_sha256: typeof record.source_sha256 === 'string' ? record.source_sha256 : '',
    warnings: Array.isArray(record.warnings) ? record.warnings.filter((item): item is string => typeof item === 'string') : [],
    confidence_mask: asRecord(record.confidence_mask),
  };
}

function decodeRotation(raw: unknown): number[][] | null {
  if (!Array.isArray(raw) || raw.length !== 3) return null;
  const out: number[][] = [];
  for (const row of raw) {
    if (!Array.isArray(row) || row.length !== 3) return null;
    if (row.some((value) => typeof value !== 'number' || !Number.isFinite(value))) return null;
    out.push(row as number[]);
  }
  return out;
}

function decodeTranslation(raw: unknown): number[] | null {
  if (!Array.isArray(raw) || raw.length !== 3) return null;
  if (raw.some((value) => typeof value !== 'number' || !Number.isFinite(value))) return null;
  return raw as number[];
}

function decodePairs(raw: unknown): BioPair[] {
  if (!Array.isArray(raw)) return [];
  const out: BioPair[] = [];
  for (const item of raw) {
    const record = asRecord(item);
    if (typeof record.query === 'string' && typeof record.target === 'string') {
      out.push({ query: record.query, target: record.target });
    }
  }
  return out;
}

function decodeBlock(raw: unknown): Record<string, unknown> | null {
  if (!raw || typeof raw !== 'object') return null;
  return asRecord(raw);
}

function decodeHit(raw: unknown, index: number): BioHit | string {
  const record = asRecord(raw);
  const targetId = typeof record.target_id === 'string' ? record.target_id.trim() : '';
  if (!targetId) return `hit ${index + 1} is missing target_id`;
  const tmScore = finiteNumber(record.tm_score);
  if (tmScore === null || tmScore < 0 || tmScore > 1) return `hit ${index + 1} has invalid tm_score`;
  const rmsd = finiteNumber(record.rmsd);
  if (rmsd === null || rmsd < 0) return `hit ${index + 1} has invalid rmsd`;
  const aligned = finiteNumber(record.aligned_residues);
  if (aligned === null || aligned < 1 || aligned !== Math.floor(aligned)) return `hit ${index + 1} has invalid aligned_residues`;
  const rotation = decodeRotation(record.rotation);
  if (!rotation) return `hit ${index + 1} is missing a valid 3x3 rotation`;
  const translation = decodeTranslation(record.translation);
  if (!translation) return `hit ${index + 1} is missing a valid translation`;
  const identity = finiteNumber(record.sequence_identity);
  const coverage = finiteNumber(record.coverage);
  const queryCoverage = finiteNumber(record.query_coverage);
  const targetCoverage = finiteNumber(record.target_coverage);
  const queryLength = finiteNumber(record.query_length);
  const targetLength = finiteNumber(record.target_length);
  const tmTarget = finiteNumber(record.tm_score_target);
  const rank = finiteNumber(record.rank);
  const iterations = finiteNumber(record.iterations);
  return {
    rank: rank !== null && rank >= 1 ? Math.floor(rank) : index + 1,
    query_id: typeof record.query_id === 'string' ? record.query_id : 'query',
    target_id: targetId,
    tm_score: tmScore,
    tm_score_query: tmScore,
    tm_score_target: tmTarget !== null && tmTarget >= 0 && tmTarget <= 1 ? tmTarget : tmScore,
    rmsd,
    aligned_residues: Math.floor(aligned),
    sequence_identity: identity !== null && identity >= 0 && identity <= 1 ? identity : 0,
    coverage: coverage !== null && coverage >= 0 && coverage <= 1 ? coverage : 0,
    query_coverage: queryCoverage !== null && queryCoverage >= 0 && queryCoverage <= 1 ? queryCoverage : 0,
    target_coverage: targetCoverage !== null && targetCoverage >= 0 && targetCoverage <= 1 ? targetCoverage : 0,
    query_length: queryLength !== null && queryLength >= 0 ? Math.floor(queryLength) : 0,
    target_length: targetLength !== null && targetLength >= 0 ? Math.floor(targetLength) : 0,
    query_range: rangeFrom(record.query_range),
    target_range: rangeFrom(record.target_range),
    rotation,
    translation,
    pairs: decodePairs(record.pairs),
    blocks: Array.isArray(record.blocks)
      ? record.blocks.map(decodeBlock).filter((block): block is Record<string, unknown> => block !== null)
      : [],
    iterations: iterations !== null && iterations >= 0 ? Math.floor(iterations) : 0,
    descriptor: typeof record.descriptor === 'string' ? record.descriptor : '',
  };
}

/**
 * Decode a persisted/streamed BioAlign result and enforce the computational-only
 * evidence gate viewer-side. A malformed or overclaiming payload is refused
 * rather than rendered as if it were a valid observation.
 */
export function decodeBioAlignResult(raw: unknown): { ok: true; result: BioAlignResult } | { ok: false; error: string } {
  const record = asRecord(raw);
  if (record.success !== true) return { ok: false, error: 'Result is not a successful experiment record.' };
  if (record.kind !== 'bio_align') return { ok: false, error: 'Result is not a bio_align observation.' };
  if (
    record.claimable !== false ||
    record.measured !== false ||
    record.hardware !== false ||
    record.discovery_claim !== false
  ) {
    return {
      ok: false,
      error: 'Result refused: computational BioAlign output must carry claimable=false, measured=false, hardware=false, discovery_claim=false.',
    };
  }
  if (record.experimental_validation !== 'not_assessed' || record.evidence_class !== 'computational_structure_alignment') {
    return {
      ok: false,
      error: 'Result refused: missing computational-only evidence gate (experimental_validation=not_assessed, evidence_class=computational_structure_alignment).',
    };
  }
  const algorithm = asRecord(record.algorithm);
  if (algorithm.z_score !== null && algorithm.z_score !== undefined) {
    return { ok: false, error: 'Result refused: a Z-score is not part of the current BioAlign contract.' };
  }
  const mode = record.mode === 'align' || record.mode === 'search' ? record.mode : null;
  if (!mode) return { ok: false, error: 'Result refused: missing or invalid mode.' };
  const rawHits = Array.isArray(record.hits) ? record.hits : [];
  if (rawHits.length === 0) return { ok: false, error: 'Result refused: no alignment hits recorded.' };
  if (rawHits.length > 50) return { ok: false, error: 'Result refused: too many hits recorded.' };
  if (mode === 'align' && rawHits.length !== 1) return { ok: false, error: 'Result refused: align mode requires exactly one hit.' };
  const hits: BioHit[] = [];
  for (let index = 0; index < rawHits.length; index += 1) {
    const decoded = decodeHit(rawHits[index], index);
    if (typeof decoded === 'string') return { ok: false, error: `Result refused: ${decoded}.` };
    hits.push(decoded);
  }
  for (let index = 1; index < hits.length; index += 1) {
    if (hits[index].tm_score > hits[index - 1].tm_score + 1e-9) {
      return { ok: false, error: 'Result refused: hits are not ordered by non-increasing TM-score.' };
    }
  }
  const rawTargets = Array.isArray(record.targets) ? record.targets : [];
  const targets = rawTargets
    .map((item) => structureMetaFrom(item, ''))
    .filter((item): item is BioStructureMeta => item !== null);
  const limitations = Array.isArray(record.limitations)
    ? record.limitations.filter((item): item is string => typeof item === 'string')
    : [];
  const result: BioAlignResult = {
    success: true,
    kind: 'bio_align',
    mode,
    algorithm: {
      name: typeof algorithm.name === 'string' ? algorithm.name : 'kubona-bioalign',
      version: typeof algorithm.version === 'string' ? algorithm.version : 'unknown',
      deterministic: algorithm.deterministic === true,
      z_score: null,
      note: typeof algorithm.z_score_note === 'string' ? algorithm.z_score_note : 'No Z-score or statistical significance is reported.',
      tm_d0_formula: typeof algorithm.tm_d0_formula === 'string' ? algorithm.tm_d0_formula : '',
      tm_score_normalization: typeof algorithm.tm_score_normalization === 'string' ? algorithm.tm_score_normalization : 'query',
    },
    evidence_class: 'computational_structure_alignment',
    experimental_validation: 'not_assessed',
    claimable: false,
    measured: false,
    hardware: false,
    discovery_claim: false,
    epistemic_note: typeof record.epistemic_note === 'string'
      ? record.epistemic_note
      : 'A structure-similarity hit is a computational lead, not an experimentally confirmed discovery.',
    query: structureMetaFrom(record.query, 'query'),
    targets,
    hits,
    best: hits[0],
    hit_count_total: typeof record.hit_count_total === 'number' && Number.isFinite(record.hit_count_total) ? record.hit_count_total : hits.length,
    top_k: typeof record.top_k === 'number' && Number.isFinite(record.top_k) ? record.top_k : hits.length,
    input_sha256: typeof record.input_sha256 === 'string' ? record.input_sha256 : '',
    limitations,
  };
  return { ok: true, result };
}

export interface BioDraftTarget {
  id: string;
  text: string;
  chain?: string;
}

export interface BioDraft {
  mode: BioMode;
  queryText: string;
  queryChain?: string;
  targets: BioDraftTarget[];
  maskLowConfidence: boolean;
}

export type BioSpecBuildResult =
  | { ok: true; spec: Record<string, unknown>; queryBytes: number; totalBytes: number }
  | { ok: false; error: string };

export function buildBioAlignSpec(draft: BioDraft): BioSpecBuildResult {
  const mode: BioMode = draft.mode === 'search' ? 'search' : draft.mode === 'align' ? 'align' : 'align';
  if (mode !== draft.mode) return { ok: false, error: 'Mode must be align or search.' };
  const queryBytes = utf8Bytes(draft.queryText);
  if (!draft.queryText.trim()) return { ok: false, error: 'Query structure is required.' };
  if (queryBytes > BIO_MAX_STRUCTURE_BYTES) return { ok: false, error: `Query structure is ${queryBytes} bytes; limit is ${BIO_MAX_STRUCTURE_BYTES} bytes.` };
  if (draft.mode === 'align' && draft.targets.length !== 1) {
    return { ok: false, error: 'Align mode requires exactly one target. Use Search mode for multiple targets.' };
  }
  if (draft.mode === 'search' && (draft.targets.length < 1 || draft.targets.length > BIO_MAX_TARGETS)) {
    return { ok: false, error: `Search mode requires 1–${BIO_MAX_TARGETS} targets.` };
  }
  if (draft.targets.length > BIO_MAX_TARGETS) {
    return { ok: false, error: `At most ${BIO_MAX_TARGETS} targets per run.` };
  }
  const ids = new Set<string>([draft.queryText.trim() ? 'query' : '']);
  let totalBytes = queryBytes;
  const targetPayloads: Record<string, unknown>[] = [];
  for (let index = 0; index < draft.targets.length; index += 1) {
    const target = draft.targets[index];
    const id = target.id.trim();
    if (!id) return { ok: false, error: `Target ${index + 1} id is required.` };
    if (id.length > 128) return { ok: false, error: `Target ${index + 1} id must be at most 128 characters.` };
    if (ids.has(id)) return { ok: false, error: `Structure ids must be unique (duplicate ${id}).` };
    ids.add(id);
    if (!target.text.trim()) return { ok: false, error: `Target ${index + 1} structure is required.` };
    const bytes = utf8Bytes(target.text);
    if (bytes > BIO_MAX_STRUCTURE_BYTES) {
      return { ok: false, error: `Target ${index + 1} is ${bytes} bytes; limit is ${BIO_MAX_STRUCTURE_BYTES} bytes.` };
    }
    totalBytes += bytes;
    const payload: Record<string, unknown> = { id, format: 'auto', data: target.text };
    if (target.chain && target.chain.trim()) payload.chain = target.chain.trim();
    targetPayloads.push(payload);
  }
  if (totalBytes > BIO_MAX_TOTAL_BYTES) {
    return { ok: false, error: `Total structure payload is ${totalBytes} bytes; limit is ${BIO_MAX_TOTAL_BYTES} bytes.` };
  }
  const queryPayload: Record<string, unknown> = { id: 'query', format: 'auto', data: draft.queryText };
  if (draft.queryChain && draft.queryChain.trim()) queryPayload.chain = draft.queryChain.trim();
  const spec: Record<string, unknown> = {
    kind: 'bio_align',
    mode: draft.mode,
    mask_low_confidence: Boolean(draft.maskLowConfidence),
    include_pairs: true,
    top_k: BIO_MAX_TARGETS,
    query: queryPayload,
  };
  if (draft.mode === 'align') {
    spec.target = targetPayloads[0];
  } else {
    spec.targets = targetPayloads;
  }
  return { ok: true, spec, queryBytes, totalBytes };
}

export interface BioValidationBriefInput {
  result: BioAlignResult;
  hit: BioHit;
  falsifier: string;
  generatedAt: string;
  jobId?: string;
}

export function defaultBioFalsifier(result: BioAlignResult, hit: BioHit): string {
  const queryId = hit.query_id || result.query?.id || 'query';
  return (
    `Design an independent experiment that tests the function or interaction suggested by the structural ` +
    `similarity between ${queryId} and ${hit.target_id}. State a pre-registered prediction; if the predicted ` +
    `activity or interface is absent under those conditions (with a negative control), the conjectured ` +
    `relationship is refuted.`
  );
}

export function buildBioValidationBrief(input: BioValidationBriefInput): string {
  const { result, hit, falsifier, generatedAt, jobId } = input;
  const lines = [
    '# BioAlign validation brief — COMPUTATIONAL LEAD, NOT A DISCOVERY',
    '',
    `Generated: ${generatedAt}`,
    `Job: ${jobId ? jobId : 'not supplied'}`,
    `Evidence class: ${result.evidence_class}`,
    `Evidence gate: claimable=false · measured=false · hardware=false · experimental_validation=${result.experimental_validation}`,
    '',
    `Query: ${hit.query_id || result.query?.id || 'query'} (chain ${result.query?.chain || '—'}, length ${hit.query_length || '—'})`,
    `Lead target: ${hit.target_id} (chain ${result.targets.find((target) => target.id === hit.target_id)?.chain || '—'}, length ${hit.target_length || '—'})`,
    `Algorithm: ${result.algorithm.name} v${result.algorithm.version}`,
    '',
    '## Computation observation',
    `- TM-score (query-normalised): ${formatDecimal(hit.tm_score, 4)}`,
    `- TM-score (target-normalised): ${formatDecimal(hit.tm_score_target, 4)}`,
    `- C-alpha RMSD: ${formatDecimal(hit.rmsd, 3)} Å`,
    `- Aligned residues: ${hit.aligned_residues}`,
    `- Sequence identity: ${formatPercent(hit.sequence_identity, 1)}`,
    `- Coverage: ${formatPercent(hit.coverage, 1)}`,
    `- Z-score / E-value: not reported (${result.algorithm.note})`,
    `- Input SHA-256: ${result.input_sha256 || 'not recorded'}`,
    '',
    '## Proposed falsifying test (draft — not yet recorded)',
    falsifier.trim() || '(falsifier draft is empty — write a test that could fail)',
    '',
    '## Required stance',
    result.epistemic_note,
    'Structure similarity is computational evidence only. Do not promote this lead to a claim or discovery without independent experimental validation; preserve and publish negative results.',
    '',
    '## Limitations',
    ...(result.limitations.length > 0 ? result.limitations.map((line) => `- ${line}`) : ['- No additional limitations were recorded.']),
    '',
  ];
  return lines.join('\n');
}

export interface BioHydratedJob {
  queryText: string;
  queryChain: string;
  targets: BioDraftTarget[];
  mode: BioMode;
  maskLowConfidence: boolean;
}

export function hydrateBioInputsFromJobParams(paramsRaw: unknown): BioHydratedJob | null {
  const params = asRecord(paramsRaw);
  const spec = asRecord(params.spec ?? params);
  const query = asRecord(spec.query);
  const queryText = typeof query.data === 'string' ? query.data : '';
  if (!queryText.trim()) return null;
  const queryChain = typeof query.chain === 'string' ? query.chain : '';
  const mode: BioMode = spec.mode === 'search' ? 'search' : 'align';
  const rawTargets = spec.mode === 'search'
    ? (Array.isArray(spec.targets) ? spec.targets : [])
    : (spec.target ? [spec.target] : []);
  const targets: BioDraftTarget[] = [];
  rawTargets.forEach((rawTarget, index) => {
    const target = asRecord(rawTarget);
    const data = typeof target.data === 'string' ? target.data : '';
    if (!data.trim()) return;
    targets.push({
      id: typeof target.id === 'string' && target.id.trim() ? target.id.trim() : `target-${index + 1}`,
      text: data,
      chain: typeof target.chain === 'string' ? target.chain : undefined,
    });
  });
  if (targets.length === 0) return null;
  return {
    queryText,
    queryChain,
    targets,
    mode,
    maskLowConfidence: spec.mask_low_confidence !== false,
  };
}

export function roundTripBytesLabel(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '—';
  if (bytes < 1024) return `${Math.round(bytes)} B`;
  return `${formatDecimal(bytes / 1024, 1)} KiB`;
}

/**
 * Deterministic synthetic helix used only by the explicit "Load synthetic
 * helix demo" action and tests. Clearly labelled in the UI as synthetic.
 */
export function sampleBioPdb(chain = 'A', phase = 0, length = 18, nameOffset = 0): string {
  const resnames = ['ALA', 'GLY', 'SER', 'LEU', 'VAL', 'GLU', 'LYS', 'PHE'];
  const lines: string[] = [
    'TITLE     KUBONA SYNTHETIC HELIX DEMO (NOT A REAL PROTEIN ENTRY)',
  ];
  const rounded = (value: number): string => String(Math.round(value * 1000) / 1000);
  for (let index = 0; index < length; index += 1) {
    const angle = ((index + phase) * 100 * Math.PI) / 180;
    const x = 2.3 * Math.cos(angle);
    const y = 2.3 * Math.sin(angle);
    const z = 1.5 * index;
    const resname = resnames[(index + nameOffset) % resnames.length];
    const serial = String(index + 1).padStart(5, ' ');
    const resseq = String(index + 1).padStart(4, ' ');
    const xField = rounded(x).padStart(8, ' ');
    const yField = rounded(y).padStart(8, ' ');
    const zField = rounded(z).padStart(8, ' ');
    const bfactor = String(20 + index).padStart(6, ' ');
    lines.push(
      `ATOM  ${serial}  CA  ${resname} ${chain}${resseq}    ${xField}${yField}${zField}  1.00${bfactor}           C`,
    );
  }
  lines.push('END');
  return `${lines.join('\n')}\n`;
}
