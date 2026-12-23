import { describe, expect, it } from 'vitest';
import {
  BIO_MAX_STRUCTURE_BYTES,
  buildAlignedFasta,
  buildBioAlignSpec,
  buildBioRoCrateJson,
  buildBioValidationBrief,
  confidenceLevel,
  decodeBioAlignResult,
  defaultBioFalsifier,
  hydrateBioInputsFromJobParams,
  mapBioAlignment,
  parseBioStructurePreview,
  projectBioCloud,
  roundTripBytesLabel,
  sampleBioPdb,
  summarizeBioConfidence,
  transformBioPoint,
  utf8Bytes,
} from './bioalign';

function predictedPdb(bfactors: number[]): string {
  const lines = ['TITLE     ALPHAFOLD PREDICTED MODEL'];
  bfactors.forEach((bfactor, index) => {
    const x = String(index * 1.5);
    const serial = String(index + 1).padStart(5, ' ');
    const seq = String(index + 1).padStart(4, ' ');
    const b = String(bfactor).padStart(6, ' ');
    lines.push(`ATOM  ${serial}  CA  ALA A${seq}    ${x.padStart(8, ' ')}${'0'.padStart(8, ' ')}${'0'.padStart(8, ' ')}  1.00${b}           C`);
  });
  lines.push('END');
  return `${lines.join('\n')}\n`;
}

function sampleCif(): string {
  const rows = [];
  for (let index = 0; index < 12; index += 1) {
    const x = String(index * 1.4);
    rows.push(`ATOM ${index + 1} C CA . ALA A 1 ${index + 1} ? ${x} 0 0 1.00 90.00 ${index + 1} ALA A CA 1`);
  }
  return [
    'data_test',
    '_entry.id AF-TEST-F1',
    'loop_',
    '_atom_site.group_PDB',
    '_atom_site.id',
    '_atom_site.type_symbol',
    '_atom_site.label_atom_id',
    '_atom_site.label_alt_id',
    '_atom_site.label_comp_id',
    '_atom_site.label_asym_id',
    '_atom_site.label_entity_id',
    '_atom_site.label_seq_id',
    '_atom_site.pdbx_PDB_ins_code',
    '_atom_site.Cartn_x',
    '_atom_site.Cartn_y',
    '_atom_site.Cartn_z',
    '_atom_site.occupancy',
    '_atom_site.B_iso_or_equiv',
    '_atom_site.auth_seq_id',
    '_atom_site.auth_comp_id',
    '_atom_site.auth_asym_id',
    '_atom_site.auth_atom_id',
    '_atom_site.pdbx_PDB_model_num',
    ...rows,
  ].join('\n');
}

function validResult() {
  const hit = {
    rank: 1,
    query_id: 'query',
    target_id: 'target-1',
    tm_score: 0.79,
    tm_score_target: 0.82,
    rmsd: 1.98,
    aligned_residues: 12,
    sequence_identity: 0.5,
    coverage: 0.92,
    query_coverage: 0.92,
    target_coverage: 0.95,
    query_length: 18,
    target_length: 18,
    query_range: { start: '2', end: '15' },
    target_range: { start: '1', end: '13' },
    rotation: [[1, 0, 0], [0, 1, 0], [0, 0, 1]],
    translation: [0, 0, 0],
    pairs: [{ query: '2', target: '1' }, { query: '3', target: '2' }],
    blocks: [],
    iterations: 3,
    descriptor: 'kubona-tmalign-style-v1',
  };
  return {
    success: true,
    kind: 'bio_align',
    mode: 'align',
    algorithm: {
      name: 'kubona-bioalign-tmalign-style',
      version: '1.0.0',
      deterministic: true,
      z_score: null,
      z_score_note: 'No Z-score reported.',
      tm_d0_formula: 'd0',
      tm_score_normalization: 'query',
    },
    evidence_class: 'computational_structure_alignment',
    experimental_validation: 'not_assessed',
    claimable: false,
    measured: false,
    hardware: false,
    discovery_claim: false,
    epistemic_note: 'Computational lead, not a discovery.',
    query: { id: 'query', format: 'pdb', chain: 'A', residues_total: 18, residues_considered: 18, predicted_model: false, source_sha256: 'qhash', warnings: [] },
    targets: [{ id: 'target-1', format: 'pdb', chain: 'B', residues_total: 18, residues_considered: 18, predicted_model: false, source_sha256: 'thash', warnings: [] }],
    hits: [hit],
    best: hit,
    hit_count_total: 1,
    top_k: 8,
    input_sha256: 'inputhash',
    limitations: ['C-alpha only.'],
  };
}

describe('BioAlign client preview parser', () => {
  it('parses a synthetic PDB helix and preserves label/order', () => {
    const preview = parseBioStructurePreview(sampleBioPdb('A', 0, 18, 0));
    expect(preview.ok).toBe(true);
    if (!preview.ok) return;
    expect(preview.format).toBe('pdb');
    expect(preview.predicted).toBe(false);
    expect(preview.chains).toHaveLength(1);
    expect(preview.chains[0].id).toBe('A');
    expect(preview.chains[0].residues).toHaveLength(18);
    expect(preview.chains[0].residues[0].label).toBe('1');
    expect(preview.chains[0].residues[17].label).toBe('18');
    expect(preview.chains[0].residues[0].confidence).toBeNull();
  });

  it('parses predicted mmCIF first model with pLDDT confidence', () => {
    const preview = parseBioStructurePreview(sampleCif());
    expect(preview.ok).toBe(true);
    if (!preview.ok) return;
    expect(preview.format).toBe('cif');
    expect(preview.predicted).toBe(true);
    expect(preview.chains[0].id).toBe('A');
    expect(preview.chains[0].residues).toHaveLength(12);
    expect(preview.chains[0].residues[0].confidence).toBe(90);
    const summary = summarizeBioConfidence(preview.chains[0]);
    expect(summary.available).toBe(true);
    expect(summary.mean).toBe(90);
    expect(summary.lowCount).toBe(0);
    expect(summary.segments).toHaveLength(1);
  });

  it('grades pLDDT bins and summarizes low-confidence stretches', () => {
    expect(confidenceLevel(95)).toBe('high');
    expect(confidenceLevel(75)).toBe('medium');
    expect(confidenceLevel(55)).toBe('low');
    expect(confidenceLevel(20)).toBe('very-low');
    const preview = parseBioStructurePreview(predictedPdb([95, 95, 95, 75, 75, 55, 55, 20, 20, 20]));
    expect(preview.ok).toBe(true);
    if (!preview.ok) return;
    const summary = summarizeBioConfidence(preview.chains[0]);
    expect(summary.available).toBe(true);
    expect(summary.lowCount).toBe(5);
    expect(summary.total).toBe(10);
    expect(summary.segments.map((segment) => segment.level)).toEqual(['high', 'medium', 'low', 'very-low']);
  });

  it('fails closed on empty, unrecognized, short, and oversized previews', () => {
    expect(parseBioStructurePreview('').ok).toBe(false);
    expect(parseBioStructurePreview('not a structure file').ok).toBe(false);
    expect(parseBioStructurePreview(sampleBioPdb('A', 0, 4)).ok).toBe(false);
    const oversized = `${sampleBioPdb('A')}\n${'#'.repeat(BIO_MAX_STRUCTURE_BYTES)}`;
    expect(parseBioStructurePreview(oversized).ok).toBe(false);
  });
});

describe('BioAlign geometry and alignment mapping', () => {
  it('transforms points with the server rigid fit (row-vector convention)', () => {
    expect(transformBioPoint([1, 2, 3], [[1, 0, 0], [0, 1, 0], [0, 0, 1]], [0, 0, 0])).toEqual([1, 2, 3]);
    expect(transformBioPoint([1, 0, 0], [[0, -1, 0], [1, 0, 0], [0, 0, 1]], [5, -2, 1])).toEqual([5, -1, 1]);
  });

  it('projects a cloud deterministically inside the viewport', () => {
    const cloud: Array<[number, number, number]> = [[0, 0, 0], [3, 1, 2], [-2, 4, 1], [1, -3, 5]];
    const first = projectBioCloud(cloud, 720, 420, 0.4, 0.25, 1);
    const second = projectBioCloud(cloud, 720, 420, 0.4, 0.25, 1);
    expect(first.points).toEqual(second.points);
    for (const point of first.points) {
      expect(point.x).toBeGreaterThanOrEqual(0);
      expect(point.x).toBeLessThanOrEqual(720);
      expect(point.y).toBeGreaterThanOrEqual(0);
      expect(point.y).toBeLessThanOrEqual(420);
    }
    const zoomed = projectBioCloud(cloud, 720, 420, 0.4, 0.25, 1.5);
    expect(zoomed.scale).toBeGreaterThan(first.scale);
  });

  it('maps residue pairs into contiguous blocks and counts unmatched pairs', () => {
    const preview = parseBioStructurePreview(sampleBioPdb('A', 0, 18));
    expect(preview.ok).toBe(true);
    if (!preview.ok) return;
    const chain = preview.chains[0];
    const mapping = mapBioAlignment(
      [
        { query: '1', target: '1' },
        { query: '2', target: '2' },
        { query: '3', target: '3' },
        { query: '5', target: '8' },
        { query: '6', target: '9' },
        { query: 'missing', target: '1' },
      ],
      chain,
      { ...chain, id: 'B' },
    );
    expect(mapping.pairs).toHaveLength(5);
    expect(mapping.unmatched).toBe(1);
    expect(mapping.blocks).toHaveLength(2);
    expect(mapping.blocks[0].qStart).toBe(0);
    expect(mapping.blocks[0].qEnd).toBe(2);
    expect(mapping.blocks[1].qStart).toBe(4);
    expect(mapping.blocks[1].tStart).toBe(7);
  });
});

describe('BioAlign run-spec builder', () => {
  it('builds an align request with explicit bounds and include_pairs', () => {
    const built = buildBioAlignSpec({
      mode: 'align',
      queryText: sampleBioPdb('A'),
      queryChain: 'A',
      targets: [{ id: 'target-1', text: sampleBioPdb('B', 0, 18, 3), chain: 'B' }],
      maskLowConfidence: true,
    });
    expect(built.ok).toBe(true);
    if (!built.ok) return;
    expect(built.spec.kind).toBe('bio_align');
    expect(built.spec.mode).toBe('align');
    expect(built.spec.include_pairs).toBe(true);
    expect(built.spec.mask_low_confidence).toBe(true);
    expect(built.spec.kind).not.toBe('vqe');
    expect((built.spec.query as Record<string, unknown>).id).toBe('query');
    expect((built.spec.query as Record<string, unknown>).chain).toBe('A');
    expect((built.spec.target as Record<string, unknown>).id).toBe('target-1');
  });

  it('builds a search request with targets array', () => {
    const built = buildBioAlignSpec({
      mode: 'search',
      queryText: sampleBioPdb('A'),
      targets: [
        { id: 't1', text: sampleBioPdb('B') },
        { id: 't2', text: sampleBioPdb('C') },
      ],
      maskLowConfidence: false,
    });
    expect(built.ok).toBe(true);
    if (!built.ok) return;
    expect(built.spec.mode).toBe('search');
    expect(Array.isArray(built.spec.targets)).toBe(true);
    expect((built.spec.targets as unknown[]).length).toBe(2);
    expect(built.spec.mask_low_confidence).toBe(false);
  });

  it('refuses empty, duplicate, oversized, and mis-counted drafts', async () => {
    expect(buildBioAlignSpec({ mode: 'align', queryText: '', targets: [{ id: 't1', text: 'x' }], maskLowConfidence: true }).ok).toBe(false);
    expect(buildBioAlignSpec({ mode: 'align', queryText: 'x', targets: [{ id: 'query', text: 'x' }], maskLowConfidence: true }).ok).toBe(false);
    expect(buildBioAlignSpec({ mode: 'align', queryText: 'x', targets: [{ id: 'a', text: 'x' }, { id: 'b', text: 'x' }], maskLowConfidence: true }).ok).toBe(false);
    const huge = 'x'.repeat(BIO_MAX_STRUCTURE_BYTES + 1);
    const oversized = buildBioAlignSpec({ mode: 'align', queryText: huge, targets: [{ id: 't1', text: 'x' }], maskLowConfidence: true });
    expect(oversized.ok).toBe(false);
    if (!oversized.ok) expect(oversized.error).toContain(`limit is ${BIO_MAX_STRUCTURE_BYTES} bytes`);
  });

  it('builds v2 flexible, multimer, local_motif, msta, PAE, and export payloads', () => {
    const flex = buildBioAlignSpec({
      mode: 'align',
      alignmentMode: 'flexible',
      queryText: sampleBioPdb('A'),
      queryPaeJson: '{"predicted_aligned_error": [[1]]}',
      queryDomainIndex: 1,
      includeSuperposedPdb: true,
      includeSequenceAlignment: true,
      targets: [{ id: 't1', text: sampleBioPdb('B') }],
      maskLowConfidence: true,
    });
    expect(flex.ok).toBe(true);
    if (flex.ok) {
      expect(flex.spec.alignment_mode).toBe('flexible');
      expect(flex.spec.include_superposed_pdb).toBe(true);
      expect((flex.spec.query as Record<string, unknown>).domain_index).toBe(1);
    }
    const mstaBad = buildBioAlignSpec({
      mode: 'msta',
      queryText: sampleBioPdb('A'),
      targets: [{ id: 't1', text: sampleBioPdb('B') }],
      maskLowConfidence: true,
    });
    expect(mstaBad.ok).toBe(false);
    const mstaOk = buildBioAlignSpec({
      mode: 'msta',
      queryText: sampleBioPdb('A'),
      targets: [{ id: 't1', text: sampleBioPdb('B') }, { id: 't2', text: sampleBioPdb('C') }],
      maskLowConfidence: true,
    });
    expect(mstaOk.ok).toBe(true);
  });
});

describe('BioAlign result gate decoder and validation brief', () => {
  it('accepts a properly gated computational-only result', () => {
    const decoded = decodeBioAlignResult(validResult());
    expect(decoded.ok).toBe(true);
    if (!decoded.ok) return;
    expect(decoded.result.claimable).toBe(false);
    expect(decoded.result.algorithm.z_score).toBeNull();
    expect(decoded.result.hits[0].aligned_residues).toBe(12);
  });

  it('refuses overclaiming or structurally invalid result payloads', () => {
    const claimable = { ...validResult(), claimable: true };
    expect(decodeBioAlignResult(claimable).ok).toBe(false);
    const discovery = { ...validResult(), discovery_claim: true };
    expect(decodeBioAlignResult(discovery).ok).toBe(false);
    const measured = { ...validResult(), measured: true };
    expect(decodeBioAlignResult(measured).ok).toBe(false);
    const z = { ...validResult(), algorithm: { ...validResult().algorithm, z_score: 17.45 } };
    expect(decodeBioAlignResult(z).ok).toBe(false);
    const mismatch = { ...validResult(), kind: 'vqe' };
    expect(decodeBioAlignResult(mismatch).ok).toBe(false);
    const unsorted = {
      ...validResult(),
      mode: 'search',
      hits: [
        { ...validResult().hits[0], tm_score: 0.4, target_id: 'a' },
        { ...validResult().hits[0], tm_score: 0.9, target_id: 'b' },
      ],
    };
    expect(decodeBioAlignResult(unsorted).ok).toBe(false);
    const badRotation = { ...validResult(), hits: [{ ...validResult().hits[0], rotation: null }] };
    expect(decodeBioAlignResult(badRotation).ok).toBe(false);
  });

  it('builds a validation brief with explicit gates, metrics, falsifier, and limits', () => {
    const decoded = decodeBioAlignResult(validResult());
    expect(decoded.ok).toBe(true);
    if (!decoded.ok) return;
    const hit = decoded.result.hits[0];
    const falsifier = defaultBioFalsifier(decoded.result, hit);
    expect(falsifier).toContain('target-1');
    const brief = buildBioValidationBrief({
      result: decoded.result,
      hit,
      falsifier,
      generatedAt: '2026-12-18T00:00:00.000Z',
      jobId: 'job-1234567890',
    });
    expect(brief).toContain('NOT A DISCOVERY');
    expect(brief).toContain('claimable=false');
    expect(brief).toContain('experimental_validation=not_assessed');
    expect(brief).toContain('0.7900');
    expect(brief).toContain('1.980 Å');
    expect(brief).toContain('No Z-score');
    expect(brief).toContain('target-1');
    expect(brief).toContain('C-alpha only.');
  });

  it('hydrates editor inputs from a saved job spec and labels byte counts', () => {
    const hydrated = hydrateBioInputsFromJobParams({
      spec: {
        kind: 'bio_align',
        mode: 'search',
        mask_low_confidence: false,
        query: { id: 'query', data: sampleBioPdb('A'), chain: 'A' },
        targets: [{ id: 't1', data: sampleBioPdb('B'), chain: 'B' }],
      },
    });
    expect(hydrated).not.toBeNull();
    expect(hydrated?.mode).toBe('search');
    expect(hydrated?.maskLowConfidence).toBe(false);
    expect(hydrated?.queryChain).toBe('A');
    expect(hydrated?.targets[0]).toMatchObject({ id: 't1', chain: 'B' });
    expect(hydrateBioInputsFromJobParams({ query: { data: '' } })).toBeNull();
    expect(roundTripBytesLabel(512)).toBe('512 B');
    expect(roundTripBytesLabel(2048)).toBe('2.0 KiB');
    expect(utf8Bytes('Cα')).toBe(3);
  });

  it('decodes v2 metrics, diagnostics, PAE/multimer/motif/MSTA and exports aligned FASTA + RO-Crate', () => {
    const base = validResult();
    const v2 = {
      ...base,
      alignment_mode: 'flexible',
      engine: 'kubona-bioalign-rust-v2',
      query: { ...base.query, pae_analysis: { domain_count: 2, domains: [{ domain_index: 1, start_index: 1, end_index: 10, length: 10, mean_intra_pae: 2.5 }] } },
      multimer: { mm_tm_score_query: 0.98, complex_rmsd: 0.9, chain_pairs: [{ query_chain: 'A', target_chain: 'C', tm_score_query: 0.98, quaternary_shift_deg: 1.9 }] },
      local_motif: { found: true, motif_rmsd: 1.32, aligned_residues: 18 },
      msta: { structure_count: 3, anchor_id: 'query', aligned_fasta: '>query\nACDE\n>t1\nACDE\n' },
      hits: [{
        ...base.hits[0],
        alignment_mode_used: 'flexible',
        lddt_ca: 0.81,
        dali_contact_score: 1120.5,
        empirical_z: 13.4,
        empirical_percentile: 99.9,
        calibration_basis: 'empirical_nonredundant_pdb_v1',
        permutation_cut_point: 75,
        domains: [{ q_start: '1', q_end: '10', t_start: '1', t_end: '10', rmsd: 1.1 }],
        hinges: [{ query_residue: '10', rotation_deg: 120.5 }],
        query_diagnostics: { chirality_status: 'l_protein_normal' },
        target_diagnostics: { chirality_status: 'd_mirror_suspected', chirality_warning: 'D-mirror detected' },
        superposed_pdb: 'REMARK 1 KUBONA BIOALIGN SUPERPOSED\nEND\n',
        orthogonal_sequence_alignment: { method: 'needleman_wunsch_orthogonal_v1', aligned_query: 'ACDE', aligned_target: 'ACDF' },
      }],
    };
    const decoded = decodeBioAlignResult(v2);
    expect(decoded.ok).toBe(true);
    if (!decoded.ok) return;
    const hit = decoded.result.hits[0];
    expect(hit.lddt_ca).toBe(0.81);
    expect(hit.dali_contact_score).toBe(1120.5);
    expect(hit.empirical_z).toBe(13.4);
    expect(hit.permutation_cut_point).toBe(75);
    expect(decoded.result.pae_analysis?.domain_count).toBe(2);
    expect(buildAlignedFasta(decoded.result, hit)).toContain('>query');
    const noMsta = { ...decoded.result, msta: null };
    expect(buildAlignedFasta(noMsta, hit)).toContain('ACDF');
    const crate = JSON.parse(buildBioRoCrateJson(decoded.result, hit, 'job-v2')) as { '@graph': unknown[] };
    expect(crate['@graph']).toHaveLength(2);
  });
});
