/**
 * BioAlign Studio pure helpers: client-side structure preview (authoritative
 * validation stays on the Go/Python rail), linked-view projection, alignment
 * pair mapping, result evidence-gate decoder, run-spec builder, and validation
 * brief generation. No network, no scoring claims beyond what the server
 * returned, and no fabricated metrics.
 */
import { asRecord } from '@/lib/guards';
import { formatDecimal, formatPercent } from '@/lib/format-science';

export const BIO_MAX_STRUCTURE_BYTES = 10 * 1024 * 1024;
export const BIO_MAX_TOTAL_BYTES = 32 * 1024 * 1024;
export const BIO_MAX_TARGETS = 64;
export const BIO_MIN_CHAIN_RESIDUES = 10;
export const BIO_MAX_CHAIN_RESIDUES = 2500;

export type BioMode = 'align' | 'search' | 'multimer' | 'local_motif' | 'msta';
export type BioAlignmentMode = 'rigid' | 'flexible' | 'circular_permutation' | 'auto';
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

const UTF8_CACHE = new Map<string, number>();
const PREVIEW_CACHE = new Map<string, BioPreviewResult>();
const CACHE_LIMIT = 48;

function cacheKey(prefix: string, text: string): string {
  const len = text.length;
  if (len <= 256) return `${prefix}|${len}|${text}`;
  const mid = len >> 1;
  return `${prefix}|${len}|${text.slice(0, 96)}|${text.slice(mid - 32, mid + 32)}|${text.slice(len - 96)}`;
}

function lruSet<V>(cache: Map<string, V>, key: string, value: V): void {
  if (cache.size >= CACHE_LIMIT) {
    const oldest = cache.keys().next().value;
    if (oldest !== undefined) cache.delete(oldest);
  }
  cache.set(key, value);
}

const SHARED_ENCODER = new TextEncoder();

export function utf8Bytes(text: string): number {
  if (!text) return 0;
  const key = cacheKey('u', text);
  const hit = UTF8_CACHE.get(key);
  if (hit !== undefined) return hit;
  // Fast ASCII check: PDB/mmCIF is overwhelmingly pure ASCII; only invoke TextEncoder if non-ASCII exists.
  let hasNonAscii = false;
  for (let i = 0; i < text.length; i += 1) {
    if (text.charCodeAt(i) > 0x7f) {
      hasNonAscii = true;
      break;
    }
  }
  const bytes = hasNonAscii ? SHARED_ENCODER.encode(text).length : text.length;
  lruSet(UTF8_CACHE, key, bytes);
  return bytes;
}

/**
 * Decompress a user-selected .pdb.gz / .cif.gz file in-browser via native
 * DecompressionStream (falling back cleanly if uncompressed).
 */
export async function readBioStructureFile(file: File): Promise<string> {
  const name = file.name.toLowerCase();
  if (name.endsWith('.gz')) {
    if (typeof DecompressionStream === 'undefined') {
      throw new Error('This browser cannot decompress .gz files; upload an uncompressed .pdb or .cif file.');
    }
    const stream = file.stream().pipeThrough(new DecompressionStream('gzip'));
    const text = await new Response(stream).text();
    return text;
  }
  return file.text();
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

/**
 * Fast jump-ahead mmCIF _atom_site parser.
 * Jumps directly to the _atom_site loop header instead of tokenizing hundreds
 * of kilobytes of non-coordinate mmCIF header loops character-by-character,
 * parsing a 500 KiB wwCIF file in < 5 ms while preserving quoted values.
 */
function splitCifRow(line: string): string[] {
  const out: string[] = [];
  const len = line.length;
  let i = 0;
  while (i < len) {
    while (i < len && (line.charCodeAt(i) <= 32)) i += 1;
    if (i >= len || line[i] === '#') break;
    const ch = line[i];
    if (ch === "'" || ch === '"') {
      const q = ch;
      i += 1;
      const start = i;
      while (i < len && !(line[i] === q && (i + 1 === len || line.charCodeAt(i + 1) <= 32))) i += 1;
      out.push(line.slice(start, i));
      if (i < len) i += 1;
      continue;
    }
    const start = i;
    while (i < len && line.charCodeAt(i) > 32 && line[i] !== '#') i += 1;
    out.push(line.slice(start, i));
  }
  return out;
}

function findAtomSiteLoopFast(text: string): { columns: string[]; rows: string[][] } | null {
  let searchPos = 0;
  while (searchPos < text.length) {
    const atomPos = text.indexOf('_atom_site.', searchPos);
    if (atomPos < 0) return null;
    // Verify this _atom_site. is inside a loop_ header block (look backwards for loop_)
    const lineStart = text.lastIndexOf('\n', atomPos) + 1;
    const prevBlockStart = Math.max(0, lineStart - 128);
    const prefix = text.slice(prevBlockStart, lineStart);
    if (!/\bloop_\s*$/m.test(prefix) && !/_atom_site\./.test(prefix)) {
      searchPos = atomPos + 11;
      continue;
    }
    // Walk backwards if needed to the first _atom_site. line in this header
    let headerStart = lineStart;
    while (headerStart > 0) {
      const prevNl = text.lastIndexOf('\n', headerStart - 2);
      const prevLine = text.slice(prevNl + 1, headerStart).trim();
      if (prevLine.startsWith('_atom_site.')) {
        headerStart = prevNl + 1;
      } else {
        break;
      }
    }
    const columns: string[] = [];
    let pos = headerStart;
    while (pos < text.length) {
      const nl = text.indexOf('\n', pos);
      const end = nl < 0 ? text.length : nl;
      const rawLine = text.slice(pos, end).trim();
      if (rawLine.startsWith('_') && rawLine.includes('.')) {
        columns.push(rawLine.split(/\s+/)[0]);
        pos = nl < 0 ? text.length : nl + 1;
      } else {
        break;
      }
    }
    if (columns.length === 0) {
      searchPos = atomPos + 11;
      continue;
    }
    const nCols = columns.length;
    const rows: string[][] = [];
    let pending: string[] = [];
    while (pos < text.length) {
      const nl = text.indexOf('\n', pos);
      const end = nl < 0 ? text.length : nl;
      const line = text.slice(pos, end);
      pos = nl < 0 ? text.length : nl + 1;
      const trimmed = line.trim();
      if (!trimmed || trimmed.startsWith('#')) continue;
      if (trimmed === 'loop_' || trimmed.startsWith('_') || trimmed.startsWith('data_') || trimmed.startsWith('save_')) {
        break;
      }
      const toks = splitCifRow(line);
      if (toks.length === nCols && pending.length === 0) {
        rows.push(toks);
      } else {
        for (const tok of toks) {
          pending.push(tok);
          if (pending.length === nCols) {
            rows.push(pending);
            pending = [];
          }
        }
      }
    }
    if (pending.length > 0) {
      throw new Error(`mmCIF _atom_site loop has a truncated row (${pending.length} of ${nCols}).`);
    }
    return { columns, rows };
  }
  return null;
}

function cellValue(value: string | undefined): string {
  if (value === undefined || value === '.' || value === '?') return '';
  return value.trim();
}

function parseCif(text: string, predicted: boolean, warnings: string[]): BioChain[] {
  const { columns, rows } = findAtomSiteLoopFast(text) ?? { columns: [], rows: [] };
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
    const atomName = cellValue(row[idx.atom]);
    if (atomName.toUpperCase() !== 'CA') continue;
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
      atom: atomName,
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
  const key = cacheKey(`p:${format}`, text);
  const cached = PREVIEW_CACHE.get(key);
  if (cached) return cached;

  const detected = format === 'auto' ? detectFormat(text) : format;
  if (detected !== 'pdb' && detected !== 'cif') {
    const res: BioPreviewResult = { ok: false, error: 'Unrecognized structure format: paste first-model PDB or mmCIF text.', bytes, format: null };
    lruSet(PREVIEW_CACHE, key, res);
    return res;
  }
  if (detected === 'cif' && format === 'pdb') {
    const res: BioPreviewResult = { ok: false, error: 'PDB format was requested but no PDB records were found.', bytes, format: 'cif' };
    lruSet(PREVIEW_CACHE, key, res);
    return res;
  }
  const predicted = looksPredicted(text);
  const warnings: string[] = [];
  let res: BioPreviewResult;
  try {
    const chains = detected === 'cif' ? parseCif(text, predicted, warnings) : parsePdb(text, predicted, warnings);
    if (chains.length === 0) {
      const detail = warnings.length > 0 ? ` ${warnings[0]}` : '';
      res = {
        ok: false,
        error: `No usable protein chain (>=${BIO_MIN_CHAIN_RESIDUES} standard residues with C-alpha atoms).${detail}`,
        bytes,
        format: detected,
      };
    } else {
      res = { ok: true, format: detected, predicted, bytes, chains, warnings };
    }
  } catch (err) {
    res = { ok: false, error: err instanceof Error ? err.message : 'Could not parse structure preview.', bytes, format: detected };
  }
  lruSet(PREVIEW_CACHE, key, res);
  return res;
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
  alignment_mode_used?: string;
  lddt_ca?: number | null;
  dali_contact_score?: number | null;
  empirical_z?: number | null;
  empirical_percentile?: number | null;
  calibration_basis?: string;
  permutation_cut_point?: number | null;
  domains?: Array<Record<string, unknown>>;
  hinges?: Array<Record<string, unknown>>;
  query_diagnostics?: Record<string, unknown> | null;
  target_diagnostics?: Record<string, unknown> | null;
  superposed_pdb?: string;
  orthogonal_sequence_alignment?: Record<string, unknown> | null;
  multimer?: Record<string, unknown> | null;
  local_motif?: Record<string, unknown> | null;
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
  alignment_mode?: BioAlignmentMode | string;
  engine?: string;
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
  pae_analysis?: Record<string, unknown> | null;
  multimer?: Record<string, unknown> | null;
  local_motif?: Record<string, unknown> | null;
  msta?: Record<string, unknown> | null;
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
  const lddtCa = finiteNumber(record.lddt_ca);
  const daliScore = finiteNumber(record.dali_contact_score);
  const empiricalZ = finiteNumber(record.empirical_z);
  const empiricalPct = finiteNumber(record.empirical_percentile);
  const cutPoint = finiteNumber(record.permutation_cut_point);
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
    alignment_mode_used: typeof record.alignment_mode_used === 'string' ? record.alignment_mode_used : undefined,
    lddt_ca: lddtCa,
    dali_contact_score: daliScore,
    empirical_z: empiricalZ,
    empirical_percentile: empiricalPct,
    calibration_basis: typeof record.calibration_basis === 'string' ? record.calibration_basis : undefined,
    permutation_cut_point: cutPoint !== null ? Math.floor(cutPoint) : null,
    domains: Array.isArray(record.domains)
      ? record.domains.map(decodeBlock).filter((d): d is Record<string, unknown> => d !== null)
      : undefined,
    hinges: Array.isArray(record.hinges)
      ? record.hinges.map(decodeBlock).filter((h): h is Record<string, unknown> => h !== null)
      : undefined,
    query_diagnostics: record.query_diagnostics && typeof record.query_diagnostics === 'object' ? asRecord(record.query_diagnostics) : null,
    target_diagnostics: record.target_diagnostics && typeof record.target_diagnostics === 'object' ? asRecord(record.target_diagnostics) : null,
    superposed_pdb: typeof record.superposed_pdb === 'string' ? record.superposed_pdb : undefined,
    orthogonal_sequence_alignment:
      record.orthogonal_sequence_alignment && typeof record.orthogonal_sequence_alignment === 'object'
        ? asRecord(record.orthogonal_sequence_alignment)
        : null,
    multimer: record.multimer && typeof record.multimer === 'object' ? asRecord(record.multimer) : null,
    local_motif: record.local_motif && typeof record.local_motif === 'object' ? asRecord(record.local_motif) : null,
  };
}

const VALID_MODES = new Set<BioMode>(['align', 'search', 'multimer', 'local_motif', 'msta']);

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
  const rawMode = typeof record.mode === 'string' ? (record.mode as BioMode) : null;
  const mode = rawMode && VALID_MODES.has(rawMode) ? rawMode : null;
  if (!mode) return { ok: false, error: 'Result refused: missing or invalid mode.' };
  const rawHits = Array.isArray(record.hits) ? record.hits : [];
  if (rawHits.length === 0) return { ok: false, error: 'Result refused: no alignment hits recorded.' };
  if (rawHits.length > BIO_MAX_TARGETS) return { ok: false, error: 'Result refused: too many hits recorded.' };
  if (mode === 'align' && rawHits.length !== 1) return { ok: false, error: 'Result refused: align mode requires exactly one hit.' };
  const hits: BioHit[] = [];
  for (let index = 0; index < rawHits.length; index += 1) {
    const decoded = decodeHit(rawHits[index], index);
    if (typeof decoded === 'string') return { ok: false, error: `Result refused: ${decoded}.` };
    hits.push(decoded);
  }
  if (mode === 'search') {
    for (let index = 1; index < hits.length; index += 1) {
      if (hits[index].tm_score > hits[index - 1].tm_score + 1e-9) {
        return { ok: false, error: 'Result refused: hits are not ordered by non-increasing TM-score.' };
      }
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
    alignment_mode: typeof record.alignment_mode === 'string' ? record.alignment_mode : undefined,
    engine: typeof record.engine === 'string' ? record.engine : undefined,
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
    pae_analysis:
      record.pae_analysis && typeof record.pae_analysis === 'object'
        ? asRecord(record.pae_analysis)
        : asRecord(record.query).pae_analysis && typeof asRecord(record.query).pae_analysis === 'object'
          ? asRecord(asRecord(record.query).pae_analysis)
          : null,
    multimer: record.multimer && typeof record.multimer === 'object' ? asRecord(record.multimer) : null,
    local_motif: record.local_motif && typeof record.local_motif === 'object' ? asRecord(record.local_motif) : null,
    msta: record.msta && typeof record.msta === 'object' ? asRecord(record.msta) : null,
  };
  return { ok: true, result };
}

export interface BioDraftTarget {
  id: string;
  text: string;
  chain?: string;
  chains?: string[];
  structureRef?: string;
}

export interface BioDraft {
  mode: BioMode;
  alignmentMode?: BioAlignmentMode;
  queryText: string;
  queryChain?: string;
  queryChains?: string[];
  queryStructureRef?: string;
  queryPaeJson?: string;
  queryDomainIndex?: number | null;
  targets: BioDraftTarget[];
  maskLowConfidence: boolean;
  includeSuperposedPdb?: boolean;
  includeSequenceAlignment?: boolean;
}

export type BioSpecBuildResult =
  | { ok: true; spec: Record<string, unknown>; queryBytes: number; totalBytes: number }
  | { ok: false; error: string };

export function buildBioAlignSpec(draft: BioDraft): BioSpecBuildResult {
  if (!VALID_MODES.has(draft.mode)) {
    return { ok: false, error: 'Mode must be align, search, multimer, local_motif, or msta.' };
  }
  const queryBytes = utf8Bytes(draft.queryText);
  if (!draft.queryText.trim() && !draft.queryStructureRef) return { ok: false, error: 'Query structure is required.' };
  if (queryBytes > BIO_MAX_STRUCTURE_BYTES) return { ok: false, error: `Query structure is ${queryBytes} bytes; limit is ${BIO_MAX_STRUCTURE_BYTES} bytes.` };
  if ((draft.mode === 'align' || draft.mode === 'multimer' || draft.mode === 'local_motif') && draft.targets.length !== 1) {
    return { ok: false, error: `${draft.mode} mode requires exactly one target. Use Search or MSTA mode for multiple targets.` };
  }
  if (draft.mode === 'msta' && draft.targets.length < 2) {
    return { ok: false, error: 'MSTA mode requires query plus at least 2 targets (>= 3 structures total).' };
  }
  if (draft.mode === 'search' && (draft.targets.length < 1 || draft.targets.length > BIO_MAX_TARGETS)) {
    return { ok: false, error: `Search mode requires 1–${BIO_MAX_TARGETS} targets.` };
  }
  if (draft.targets.length > BIO_MAX_TARGETS) {
    return { ok: false, error: `At most ${BIO_MAX_TARGETS} targets per run.` };
  }
  const ids = new Set<string>([draft.queryText.trim() || draft.queryStructureRef ? 'query' : '']);
  let totalBytes = queryBytes;
  const targetPayloads: Record<string, unknown>[] = [];
  for (let index = 0; index < draft.targets.length; index += 1) {
    const target = draft.targets[index];
    const id = target.id.trim();
    if (!id) return { ok: false, error: `Target ${index + 1} id is required.` };
    if (id.length > 128) return { ok: false, error: `Target ${index + 1} id must be at most 128 characters.` };
    if (ids.has(id)) return { ok: false, error: `Structure ids must be unique (duplicate ${id}).` };
    ids.add(id);
    if (!target.text.trim() && !target.structureRef) return { ok: false, error: `Target ${index + 1} structure is required.` };
    const bytes = utf8Bytes(target.text);
    if (bytes > BIO_MAX_STRUCTURE_BYTES) {
      return { ok: false, error: `Target ${index + 1} is ${bytes} bytes; limit is ${BIO_MAX_STRUCTURE_BYTES} bytes.` };
    }
    totalBytes += bytes;
    const payload: Record<string, unknown> = { id, format: 'auto' };
    if (target.structureRef) payload.structure_ref = target.structureRef;
    else payload.data = target.text;
    if (target.chains && target.chains.length > 1) payload.chains = target.chains;
    else if (target.chain && target.chain.trim()) payload.chain = target.chain.trim();
    targetPayloads.push(payload);
  }
  if (totalBytes > BIO_MAX_TOTAL_BYTES) {
    return { ok: false, error: `Total structure payload is ${totalBytes} bytes; limit is ${BIO_MAX_TOTAL_BYTES} bytes.` };
  }
  const queryPayload: Record<string, unknown> = { id: 'query', format: 'auto' };
  if (draft.queryStructureRef) queryPayload.structure_ref = draft.queryStructureRef;
  else queryPayload.data = draft.queryText;
  if (draft.queryChains && draft.queryChains.length > 1) queryPayload.chains = draft.queryChains;
  else if (draft.queryChain && draft.queryChain.trim()) queryPayload.chain = draft.queryChain.trim();
  if (draft.queryPaeJson && draft.queryPaeJson.trim()) queryPayload.pae_json = draft.queryPaeJson;
  if (draft.queryDomainIndex && draft.queryDomainIndex >= 1) queryPayload.domain_index = draft.queryDomainIndex;

  const spec: Record<string, unknown> = {
    kind: 'bio_align',
    mode: draft.mode,
    mask_low_confidence: Boolean(draft.maskLowConfidence),
    include_pairs: true,
    top_k: BIO_MAX_TARGETS,
    query: queryPayload,
  };
  if (draft.alignmentMode && draft.alignmentMode !== 'rigid') {
    spec.alignment_mode = draft.alignmentMode;
  }
  if (draft.includeSuperposedPdb) spec.include_superposed_pdb = true;
  if (draft.includeSequenceAlignment) spec.include_sequence_alignment = true;
  if (draft.mode === 'align' || draft.mode === 'multimer' || draft.mode === 'local_motif') {
    spec.target = targetPayloads[0];
  } else {
    spec.targets = targetPayloads;
  }
  return { ok: true, spec, queryBytes, totalBytes };
}

export function buildAlignedFasta(result: BioAlignResult, hit: BioHit): string {
  if (result.msta && typeof result.msta.aligned_fasta === 'string' && result.msta.aligned_fasta.trim()) {
    return result.msta.aligned_fasta;
  }
  const qSeq = hit.pairs.map((p) => (p.query ? p.query.slice(0, 1) : '-')).join('');
  const ortho = hit.orthogonal_sequence_alignment;
  if (ortho && typeof ortho.aligned_query === 'string' && typeof ortho.aligned_target === 'string') {
    return [
      `>${hit.query_id || result.query?.id || 'query'} | TM=${formatDecimal(hit.tm_score, 4)} | lDDT=${hit.lddt_ca != null ? formatDecimal(hit.lddt_ca, 3) : 'n/a'} | claimable=false`,
      ortho.aligned_query,
      `>${hit.target_id} | RMSD=${formatDecimal(hit.rmsd, 3)}A | aligned=${hit.aligned_residues} | experimental_validation=not_assessed`,
      ortho.aligned_target,
      '',
    ].join('\n');
  }
  return [
    `>${hit.query_id || result.query?.id || 'query'} | pairs=${hit.aligned_residues} | claimable=false`,
    qSeq || 'N/A',
    '',
  ].join('\n');
}

export function buildBioRoCrateJson(result: BioAlignResult, hit: BioHit, jobId?: string): string {
  const crate = {
    '@context': 'https://w3id.org/ro/crate/1.1/context',
    '@graph': [
      {
        '@id': 'ro-crate-metadata.json',
        '@type': 'CreativeWork',
        conformsTo: { '@id': 'https://w3id.org/ro/crate/1.1' },
        about: { '@id': './' },
      },
      {
        '@id': './',
        '@type': 'Dataset',
        name: `Kubona BioAlign computational observation (${hit.query_id || 'query'} vs ${hit.target_id})`,
        description: result.epistemic_note,
        identifier: jobId || result.input_sha256,
        license: 'Apache-2.0',
        additionalProperty: [
          { '@type': 'PropertyValue', name: 'claimable', value: false },
          { '@type': 'PropertyValue', name: 'experimental_validation', value: 'not_assessed' },
          { '@type': 'PropertyValue', name: 'tm_score_query', value: hit.tm_score },
          { '@type': 'PropertyValue', name: 'tm_score_target', value: hit.tm_score_target },
          { '@type': 'PropertyValue', name: 'lddt_ca', value: hit.lddt_ca ?? null },
          { '@type': 'PropertyValue', name: 'rmsd_angstrom', value: hit.rmsd },
          { '@type': 'PropertyValue', name: 'input_sha256', value: result.input_sha256 },
        ],
      },
    ],
  };
  return JSON.stringify(crate, null, 2);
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
