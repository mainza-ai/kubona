import { afterEach, describe, expect, it, vi } from 'vitest';
import { API_BASE } from '@/lib/api';
import {
  buildChemistryProblemDraft,
  buildLegacyPesSpec,
  buildLegacyReactionSpec,
  buildPbcDftProblem,
  buildPlaneWaveDftSpec,
  formatEv,
  parseKpointMesh,
  parsePeriodicCell,
  parsePlaneWaveAtoms,
  pesChartPoints,
  claimLadder,
  compareChemistryRuns,
  decodeChemistryResult,
  emptyChemistryDraft,
  formatHartree,
  formatMha,
  orbitalCloudPoints,
  orbitalEnergyLadder,
  orbitalEnergyLevels,
  parseGeometryPreview,
  parseOrbitalView,
  parseQpeControls,
  postChemistryJson,
  projectMolecularGeometry,
  projectOrbitalCloud3D,
  sampleChemistryDraft,
} from './chemistry';
import type { ChemistryBasis } from './chemistry';

describe('chemistry studio model fail-closed contracts', () => {
  it('builds a canonical problem and refuses parity/fields errors', () => {
    expect(buildChemistryProblemDraft(emptyChemistryDraft()).ok).toBe(false);
    const built = buildChemistryProblemDraft(sampleChemistryDraft());
    expect(built.ok).toBe(true);
    if (!built.ok) return;
    const problem = built.problem as { schema: string; system: { geometry: { format: string } }; method: { active_space: unknown } };
    expect(problem.schema).toBe('kubona.chemistry.problem/v1');
    expect(problem.system.geometry.format).toBe('atom');
    expect(problem.method.active_space).toMatchObject({ ncas: 2, nelecas: 2, selection_method: 'manual' });
    expect(buildChemistryProblemDraft({ ...sampleChemistryDraft(), nelecas: '5' }).ok).toBe(false);
    expect(buildChemistryProblemDraft({ ...sampleChemistryDraft(), charge: '9' }).ok).toBe(false);
    expect(buildChemistryProblemDraft({ ...sampleChemistryDraft(), basis: 'made-up' as ChemistryBasis }).ok).toBe(false);
    expect(buildChemistryProblemDraft({ ...sampleChemistryDraft(), geometryFormat: 'smiles', geometryData: 'CCO' }).ok).toBe(true);
    expect(buildChemistryProblemDraft({ ...sampleChemistryDraft(), geometryData: 'H 0 0 0' }).ok).toBe(false);
    expect(buildChemistryProblemDraft({ ...sampleChemistryDraft(), geometryData: 'x'.repeat(20001) }).ok).toBe(false);
    expect(buildChemistryProblemDraft({ ...sampleChemistryDraft(), nelecas: '1' }).ok).toBe(false);
    expect(buildChemistryProblemDraft({ ...sampleChemistryDraft(), charge: 'abc' }).ok).toBe(false);
    expect(buildChemistryProblemDraft({ ...sampleChemistryDraft(), geometryData: '' }).ok).toBe(false);
  });

  it('rejects overclaims and decodes provenance/advisory records', () => {
    const qse = decodeChemistryResult('qse_offline', {
      success: true, kind: 'qse_offline', claimable: false, measured: false, hardware: false,
      provenance_schema: 'kubona.chemistry.provenance/v1', deterministic_result_sha256: 'a'.repeat(64),
      energy: -1.1372, delta_mha: 0.001, evidence_class: 'offline_active_space_qse',
    });
    expect(qse.ok).toBe(true);
    if (qse.ok) {
      expect(claimLadder(qse.record).find((s) => s.label === 'Claimable')?.status).toBe('fail');
      expect(claimLadder(qse.record).find((s) => s.label === 'Provenance')?.status).toBe('pass');
    }
    expect(decodeChemistryResult('qse_offline', {
      success: true, kind: 'qse_offline', claimable: true,
      provenance_schema: 'kubona.chemistry.provenance/v1',
    }).ok).toBe(false);
    expect(decodeChemistryResult('qse_offline', { success: true, kind: 'qse_offline' }).ok).toBe(false);
    expect(decodeChemistryResult('qse_offline', { success: false, error: 'refused', error_code: 'invalid_problem' }).ok).toBe(false);
    expect(decodeChemistryResult('chem_bio_lead', {
      success: true, kind: 'chem_bio_lead', claimable: false, measured: false, hardware: false,
      provenance_schema: 'kubona.chemistry.provenance/v1',
      binding_claim: 'binding_strong', binding_affinity: -9.1,
      overclaim_lock: { binding_claim: 'not_assessed', claimable: false },
    }).ok).toBe(false);
    const bio = decodeChemistryResult('chem_bio_lead', {
      success: true, kind: 'chem_bio_lead', claimable: false, measured: false, hardware: false,
      provenance_schema: 'kubona.chemistry.provenance/v1',
      binding_claim: 'not_assessed', binding_affinity: null,
      overclaim_lock: { binding_claim: 'not_assessed', claimable: false },
    });
    expect(bio.ok).toBe(true);
    expect(decodeChemistryResult('qec_chemistry', {
      success: true, kind: 'qec_chemistry', claimable: false, measured: true, hardware: true,
      provenance_schema: 'kubona.chemistry.provenance/v1',
    }).ok).toBe(false);
    // New solver kinds require provenance and reject advisory overclaims.
    for (const kind of [
      'chemistry_nmr', 'periodic_pbc_dft', 'plane_wave_dft', 'embedding_offline',
      'vibrational_analysis', 'chemistry_sqdrift', 'chemistry_aimd', 'chemistry_qpe',
      'qec_chemistry',
    ]) {
      expect(decodeChemistryResult(kind, {
        success: true, kind, claimable: false, measured: false, hardware: false,
      }).ok, `${kind} missing provenance`).toBe(false);
      expect(decodeChemistryResult(kind, {
        success: true, kind, claimable: true, measured: false, hardware: false,
        provenance_schema: 'kubona.chemistry.provenance/v1',
      }).ok, `${kind} overclaim`).toBe(false);
      const good = decodeChemistryResult(kind, {
        success: true, kind, claimable: false, measured: false, hardware: false,
        provenance_schema: 'kubona.chemistry.provenance/v1', energy: -1.0,
        deterministic_result_sha256: '9'.repeat(64),
      });
      expect(good.ok, `${kind} valid`).toBe(true);
    }
  });

  it('compares runs descriptively without claim inference', () => {
    const a = decodeChemistryResult('qse_offline', {
      success: true, kind: 'qse_offline', claimable: false, measured: false, hardware: false,
      provenance_schema: 'kubona.chemistry.provenance/v1', energy: -1.13, delta_mha: 1.5,
      deterministic_result_sha256: 'a'.repeat(64),
    });
    const b = decodeChemistryResult('qse_offline', {
      success: true, kind: 'qse_offline', claimable: false, measured: false, hardware: false,
      provenance_schema: 'kubona.chemistry.provenance/v1', energy: -1.137, delta_mha: 0.2,
      deterministic_result_sha256: 'b'.repeat(64),
    });
    if (!a.ok || !b.ok) throw new Error('decode failed');
    const cmp = compareChemistryRuns(a.record, b.record);
    expect(cmp).not.toBeNull();
    if (!cmp) throw new Error('comparison missing');
    expect(cmp.energyDeltaHartree).toBeCloseTo(-0.007);
    expect(cmp.bothClaimable).toBe(false);
    expect(String(cmp.note)).toContain('no improvement');
  });
});


describe('chemistry geometry preview', () => {
  it('parses real atom/xyz coordinates and never fabricates SMILES coordinates', () => {
    const atom = parseGeometryPreview(sampleChemistryDraft());
    expect(atom.points).toHaveLength(2);
    expect(atom.points[1]).toMatchObject({ symbol: 'H', z: 0.7414 });
    const xyz = parseGeometryPreview({ ...sampleChemistryDraft(), geometryFormat: 'xyz', geometryData: '2\ncomment\nO 0 0 0\nH 0 0 0.96' });
    expect(xyz.points).toHaveLength(2);
    const smi = parseGeometryPreview({ ...sampleChemistryDraft(), geometryFormat: 'smiles', geometryData: 'CCO' });
    expect(smi.points).toHaveLength(0);
    expect(smi.note).toContain('no client-side coordinates');
  });
});


describe('chemistry decoder branches and formatters', () => {
  it('covers malformed payloads, kind mismatch, skqd provenance, energy fallbacks and ladder branches', () => {
    expect(decodeChemistryResult('qse_offline', null).ok).toBe(false);
    expect(decodeChemistryResult('qse_offline', []).ok).toBe(false);
    expect(decodeChemistryResult('qse_offline', { success: true, kind: 'other' }).ok).toBe(false);
    expect(decodeChemistryResult('chemistry_skqd', { success: true, kind: 'chemistry_skqd', claimable: false }).ok).toBe(false);
    expect(decodeChemistryResult('chemistry_skqd', {
      success: true, kind: 'chemistry_skqd', claimable: true, measured: true, hardware: false,
      provenance_schema: 'kubona.chemistry.provenance/v1', energy: -1.1, delta_mha: 0.1,
      evidence_class: 'skqd_circuit_sampling', deterministic_result_sha256: 'f'.repeat(64),
    }).ok).toBe(false);
    const skqd = decodeChemistryResult('chemistry_skqd', {
      success: true, kind: 'chemistry_skqd', claimable: false, measured: true, hardware: false,
      provenance_schema: 'kubona.chemistry.provenance/v1', energy: -1.1, delta_mha: 0.1,
      evidence_class: 'skqd_circuit_sampling', deterministic_result_sha256: 'f'.repeat(64),
    });
    expect(skqd.ok).toBe(true);
    if (skqd.ok) {
      const ladder = claimLadder(skqd.record);
      expect(ladder.find((s) => s.label === 'Measured')?.status).toBe('pass');
      expect(ladder.find((s) => s.label === 'Claimable')?.status).toBe('fail');
    }
    expect(decodeChemistryResult('sqd_offline', {
      success: true, kind: 'sqd_offline', claimable: true, measured: true, hardware: false,
      provenance_schema: 'kubona.chemistry.provenance/v1',
      energy: -1.1372, active_space_fci_energy: -1.13727, deterministic_result_sha256: 'e'.repeat(64),
    }).ok).toBe(false);
    const bioLocked = decodeChemistryResult('chem_bio_lead', {
      success: true, kind: 'chem_bio_lead', claimable: false, measured: false, hardware: false,
      provenance_schema: 'kubona.chemistry.provenance/v1', binding_claim: 'not_assessed', binding_affinity: null,
    });
    expect(bioLocked.ok).toBe(false);
    for (const field of ['ground_energy', 'primary_energy_hartree', 'reaction_energy']) {
      const out = decodeChemistryResult('qse_offline', {
        success: true, kind: 'qse_offline', claimable: false, measured: false, hardware: false,
        provenance_schema: 'kubona.chemistry.provenance/v1', [field]: -0.5,
      });
      expect(out.ok).toBe(true);
      if (out.ok) expect(out.record.energyHartree).toBe(-0.5);
    }
    expect(formatHartree(null)).toBe('—');
    expect(formatMha(null)).toBe('—');
    expect(formatHartree(-1.5)).toBe('-1.500000 Ha');
    expect(formatMha(1.2345)).toBe('1.234 mHa');
    const badA = decodeChemistryResult('qse_offline', { success: false, error: 'x' });
    const goodB = decodeChemistryResult('qse_offline', {
      success: true, kind: 'qse_offline', claimable: false, measured: false, hardware: false,
      provenance_schema: 'kubona.chemistry.provenance/v1',
    });
    expect(badA.ok).toBe(false);
    if (goodB.ok) expect(compareChemistryRuns({ ...goodB.record, success: false }, goodB.record)).toBeNull();
    if (goodB.ok) {
      const cmp = compareChemistryRuns(goodB.record, goodB.record) as Record<string, unknown>;
      expect(cmp.energyDeltaHartree).toBeNull();
      expect(cmp.deltaMhaDelta).toBeNull();
    }
  });
});


afterEach(() => vi.unstubAllGlobals());

describe('postChemistryJson response branches', () => {
  it('returns payload, message/error/HTTP refusals and transport errors', async () => {
    let calledUrl = '';
    vi.stubGlobal('fetch', async (url: string) => { calledUrl = String(url); return { ok: true, status: 200, text: async () => JSON.stringify({ success: true }) }; });
    expect(await postChemistryJson('/api/chemistry/x', { a: 1 })).toEqual({ ok: true, payload: { success: true } });
    expect(calledUrl).toBe(`${API_BASE}/api/chemistry/x`);
    vi.stubGlobal('fetch', async () => ({ ok: false, status: 400, text: async () => JSON.stringify({ message: 'bad input' }) }));
    expect((await postChemistryJson('/api/chemistry/x', {})).error).toBe('bad input');
    vi.stubGlobal('fetch', async () => ({ ok: false, status: 409, text: async () => JSON.stringify({ error: 'conflict' }) }));
    expect((await postChemistryJson('/api/chemistry/x', {})).error).toBe('conflict');
    vi.stubGlobal('fetch', async () => ({ ok: false, status: 502, text: async () => '<html>bad gateway</html>' }));
    expect((await postChemistryJson('/api/chemistry/x', {})).ok).toBe(false);
    vi.stubGlobal('fetch', async () => ({ ok: true, status: 200, text: async () => '' }));
    expect((await postChemistryJson('/api/chemistry/x', {})).payload).toEqual({});
    vi.stubGlobal('fetch', async () => { throw new Error('network down'); });
    expect((await postChemistryJson('/api/chemistry/x', {})).error).toContain('network down');
  });
});

describe('chemistry frontier legacy specs and PES chart', () => {
  it('builds governing PES/reaction specs from a diatomic draft and refuses invalid inputs', () => {
    const draft = sampleChemistryDraft();
    const pes = buildLegacyPesSpec(draft, '0.6', '2.0', '3');
    expect(pes.ok).toBe(true);
    if (pes.ok) {
      expect(pes.spec.atom).toBe('H 0 0 0; H 0 0 {r}');
      expect(pes.spec.r_min).toBe(0.6);
      expect(pes.spec.ncas).toBe(2);
    }
    expect(buildLegacyPesSpec({ ...draft, geometryData: 'H 0 0 0' }, '0.6', '2.0', '3').ok).toBe(false);
    expect(buildLegacyPesSpec({ ...draft, geometryData: 'H 0 0 0; H 0 0 1; H 1 0 0' }, '0.6', '2.0', '3').ok).toBe(false);
    expect(buildLegacyPesSpec({ ...draft, geometryFormat: 'xyz' }, '0.6', '2.0', '3').ok).toBe(false);
    expect(buildLegacyPesSpec(draft, '2.0', '0.6', '3').ok).toBe(false);
    expect(buildLegacyPesSpec(draft, '0.6', '2.0', '1').ok).toBe(false);
    expect(buildLegacyPesSpec({ ...draft, nelecas: '5' }, '0.6', '2.0', '3').ok).toBe(false);
    const reaction = buildLegacyReactionSpec(draft, '2.0');
    expect(reaction.ok).toBe(true);
    if (reaction.ok) {
      expect(reaction.spec.reactant_atom).toContain('0.741400');
      expect(reaction.spec.product_atom).toContain('2.000000');
    }
    expect(buildLegacyReactionSpec(draft, '0.1').ok).toBe(false);
    expect(buildLegacyReactionSpec(draft, 'abc').ok).toBe(false);
    expect(buildLegacyReactionSpec({ ...draft, geometryData: 'H 0 0 0; H 0 0 20' }, '2.0').ok).toBe(false);
    expect(buildLegacyReactionSpec({ ...draft, geometryFormat: 'xyz' }, '2.0').ok).toBe(false);
    expect(buildLegacyReactionSpec({ ...draft, geometryData: 'H 0 0 0' }, '2.0').ok).toBe(false);
    expect(pesChartPoints([{ bond_distance: 0.6, energy: -1.0 }, { bond_distance: 2.0, energy: -0.8 }])).toContain('190.0,10.0');
    expect(pesChartPoints([{ bond_distance: 0.6, energy: -1.0 }])).toBe('');
    expect(pesChartPoints([{ bond_distance: 0.6, energy: 'bad' }, { bond_distance: 2.0, energy: -0.8 }])).toBe('');
    // Same-value range uses the fallback denominators without NaN.
    expect(pesChartPoints([{ bond_distance: 0.6, energy: -1.0 }, { bond_distance: 0.6, energy: -1.0 }])).not.toContain('NaN');
  });
});

describe('chemistry 3D geometry and orbital view helpers', () => {
  const viewPayload = {
    orbital_index: 1, orbital_energy_hartree: -0.5, orbital_occupation: 2.0, occupied: true,
    grid_shape: [2, 2, 2], grid_points: 8,
    origin_angstrom: [-1, -1, -1], upper_angstrom: [1, 1, 1], spacing_angstrom: [2, 2, 2],
    normalized_by_max_abs: true, max_abs_amplitude: 0.25,
    values_normalized: [0, 0.25, -0.5, 0.1, 0.75, -1, 0.2, -0.4],
  };

  it('projects real geometry points and builds bonds/depths without inventing atoms', () => {
    const geom = projectMolecularGeometry([
      { symbol: 'O', x: 0, y: 0, z: 0 },
      { symbol: 'H', x: 0.757, y: 0.586, z: 0 },
      { symbol: 'H', x: -0.757, y: 0.586, z: 0 },
    ], { yawDeg: 0, pitchDeg: 0 });
    expect(geom.atoms).toHaveLength(3);
    expect(geom.bonds).toHaveLength(2);
    expect(geom.truncated).toBe(false);
    expect(geom.atoms.every((a) => Number.isFinite(a.sx) && Number.isFinite(a.sy) && Number.isFinite(a.depth))).toBe(true);
    const rotated = projectMolecularGeometry([
      { symbol: 'O', x: 0, y: 0, z: 0 },
      { symbol: 'H', x: 0.757, y: 0.586, z: 0 },
      { symbol: 'H', x: -0.757, y: 0.586, z: 0 },
    ], { yawDeg: 90, pitchDeg: 20 });
    expect(rotated.atoms[1].sx).not.toBeCloseTo(geom.atoms[1].sx, 3);
    expect(projectMolecularGeometry([], { yawDeg: 0, pitchDeg: 0 })).toEqual({ atoms: [], bonds: [], truncated: false, totalAtoms: 0 });
    const many = Array.from({ length: 40 }, (_, i) => ({ symbol: 'H', x: i * 0.01, y: 0, z: 0 }));
    const truncated = projectMolecularGeometry(many, { yawDeg: 0, pitchDeg: 0 });
    expect(truncated.atoms).toHaveLength(32);
    expect(truncated.truncated).toBe(true);
    expect(truncated.totalAtoms).toBe(40);
  });

  it('validates real orbital grids fail-closed and extracts cloud/levels deterministically', () => {
    const parsed = parseOrbitalView(viewPayload);
    expect(parsed).not.toBeNull();
    if (!parsed) return;
    expect(parsed.gridShape).toEqual([2, 2, 2]);
    expect(parseOrbitalView({ ...viewPayload, normalized_by_max_abs: false })).toBeNull();
    expect(parseOrbitalView({ ...viewPayload, max_abs_amplitude: 0 })).toBeNull();
    expect(parseOrbitalView({ ...viewPayload, grid_shape: [2, 2, 3] })).toBeNull();
    expect(parseOrbitalView({ ...viewPayload, grid_shape: [2, 2, 22] })).toBeNull();
    expect(parseOrbitalView({ ...viewPayload, values_normalized: viewPayload.values_normalized.map((v) => v * 2) })).toBeNull();
    expect(parseOrbitalView({ ...viewPayload, values_normalized: [0, 0, 0, 0, 0, 0, 0, 0] })).toBeNull();
    expect(parseOrbitalView({ ...viewPayload, spacing_angstrom: [2, 0, 2] })).toBeNull();
    expect(parseOrbitalView({ ...viewPayload, orbital_index: -1 })).toBeNull();
    expect(parseOrbitalView(null)).toBeNull();
    const cloud = orbitalCloudPoints(parsed, 3, 0.05);
    expect(cloud).toHaveLength(3);
    expect(cloud[0].value).toBe(-1);
    expect(cloud[1].value).toBe(0.75);
    expect(cloud[2].value).toBe(-0.5);
    // Flat index 5 in [2,2,2] = (ix=1, iy=0, iz=1): origin(-1,-1,-1) + (2,0,2) = (1,-1,1).
    expect(cloud[0]).toEqual({ x: 1, y: -1, z: 1, value: -1 });
    const projected = projectOrbitalCloud3D(cloud, { yawDeg: 30, pitchDeg: -20 });
    expect(projected).toHaveLength(3);
    expect(projected[0].radius).toBeGreaterThan(projected[2].radius);
    expect(projectOrbitalCloud3D([], { yawDeg: 0, pitchDeg: 0 })).toEqual([]);

    const levels = orbitalEnergyLevels({
      orbital_energies_hartree: [-1.0, -0.5, 0.2], orbital_occupations: [2, 2, 0],
      n_occupied_spatial_orbitals: 2,
    });
    expect(levels).toEqual([
      { index: 0, energyHartree: -1, occupation: 2, occupied: true },
      { index: 1, energyHartree: -0.5, occupation: 2, occupied: true },
      { index: 2, energyHartree: 0.2, occupation: 0, occupied: false },
    ]);
    expect(orbitalEnergyLevels({ orbital_energies_hartree: [-1], orbital_occupations: [] })).toEqual([]);
    expect(orbitalEnergyLevels({ orbital_energies_hartree: ['x'], orbital_occupations: [2] })).toEqual([]);
    expect(orbitalEnergyLevels(null)).toEqual([]);
    const ladder = orbitalEnergyLadder(levels, 1);
    expect(ladder).not.toBeNull();
    if (ladder) {
      expect(ladder.minHartree).toBe(-1);
      expect(ladder.maxHartree).toBe(0.2);
      expect(ladder.points[1].highlight).toBe(true);
      expect(ladder.points[2].y).toBeLessThan(ladder.points[0].y);
    }
    expect(orbitalEnergyLadder([], null)).toBeNull();
    const flatLadder = orbitalEnergyLadder([
      { index: 0, energyHartree: 0, occupation: 2, occupied: true },
      { index: 1, energyHartree: 0, occupation: 2, occupied: true },
    ], null);
    expect(flatLadder?.points.every((p) => Number.isFinite(p.y))).toBe(true);
  });
});

describe('periodic PBC and plane-wave cell helpers', () => {
  it('parses cells, k-point meshes and plane-wave atoms fail-closed', () => {
    const cell = parsePeriodicCell('4 0 0; 0 4 0; 0 0 4');
    expect(cell.ok).toBe(true);
    if (cell.ok) {
      expect(cell.cell.rows).toEqual([[4, 0, 0], [0, 4, 0], [0, 0, 4]]);
      expect(cell.cell.volumeAngstrom3).toBeCloseTo(64, 10);
    }
    expect(parsePeriodicCell('4 0 0; 0 4 0').ok).toBe(false);
    expect(parsePeriodicCell('4 0 0; 0 4 0; 0 0').ok).toBe(false);
    expect(parsePeriodicCell('1 0 0; 2 0 0; 0 0 4').ok).toBe(false);
    expect(parsePeriodicCell('4 0 0; 0 nan 0; 0 0 4').ok).toBe(false);
    const mesh = parseKpointMesh('[2, 1, 1]', 8, 4);
    expect(mesh).toEqual({ ok: true, mesh: [2, 1, 1] });
    expect(parseKpointMesh('3 2 2', 8, 4).ok).toBe(false);
    expect(parseKpointMesh('0 1 1', 8, 4).ok).toBe(false);
    expect(parseKpointMesh('1.5 1 1', 8, 4).ok).toBe(false);
    expect(parseKpointMesh('1 5 1', 8, 4).ok).toBe(false);
    const atoms = parsePlaneWaveAtoms('1 H 0 0 0; 2 He 0.5 0 0.25');
    expect(atoms.ok).toBe(true);
    if (atoms.ok) {
      expect(atoms.atoms).toHaveLength(2);
      expect(atoms.atoms[0]).toEqual({ charge: 1, symbol: 'H', fractional: [0, 0, 0] });
      expect(atoms.atoms[1]).toEqual({ charge: 2, symbol: 'He', fractional: [0.5, 0, 0.25] });
    }
    expect(parsePlaneWaveAtoms('1 H 0 0').ok).toBe(false);
    expect(parsePlaneWaveAtoms('5 H 0 0 0').ok).toBe(false);
    expect(parsePlaneWaveAtoms('1 HH77 0 0 0').ok).toBe(false);
    expect(parsePlaneWaveAtoms('1 H 0 inf 0').ok).toBe(false);
    expect(parsePlaneWaveAtoms('').ok).toBe(false);
    expect(parsePlaneWaveAtoms('1 H 0 0 0; 1 H 0 0 0; 1 H 0 0 0; 1 H 0 0 0; 1 H 0 0 0').ok).toBe(false);
  });

  it('builds PBC canonical problems and plane-wave specs with bounded validation', () => {
    const draft = sampleChemistryDraft();
    const pbc = buildPbcDftProblem(draft, { cellText: '4 0 0; 0 4 0; 0 0 4', meshText: '2, 1, 1', driver: 'dft', functional: 'pbe' });
    expect(pbc.ok).toBe(true);
    if (pbc.ok) {
      const system = pbc.spec.system as Record<string, unknown>;
      const method = pbc.spec.method as Record<string, unknown>;
      expect(system.periodic).toEqual({ cell: [[4, 0, 0], [0, 4, 0], [0, 0, 4]], pbc: [true, true, true], kpoints: { mesh: [2, 1, 1] } });
      expect(system.spin).toBe(0);
      expect(method).toEqual({ driver: 'dft', basis: 'sto-3g', functional: 'pbe' });
    }
    const rhf = buildPbcDftProblem(draft, { cellText: '4 0 0; 0 4 0; 0 0 4', meshText: '1 1 1', driver: 'rhf', functional: 'pbe' });
    expect(rhf.ok).toBe(true);
    if (rhf.ok) expect(rhf.spec.method).toEqual({ driver: 'rhf', basis: 'sto-3g' });
    expect(buildPbcDftProblem(draft, { cellText: '1 0 0; 2 0 0; 0 0 4', meshText: '1 1 1', driver: 'dft', functional: 'pbe' }).ok).toBe(false);
    expect(buildPbcDftProblem(draft, { cellText: '4 0 0; 0 4 0; 0 0 4', meshText: '5 2 2', driver: 'dft', functional: 'pbe' }).ok).toBe(false);
    expect(buildPbcDftProblem(draft, { cellText: '4 0 0; 0 4 0; 0 0 4', meshText: '1 1 1', driver: 'dft', functional: 'made-up' }).ok).toBe(false);
    expect(buildPbcDftProblem({ ...draft, spin: '1' }, { cellText: '4 0 0; 0 4 0; 0 0 4', meshText: '1 1 1', driver: 'dft', functional: 'lda,vwn' }).ok).toBe(false);
    expect(buildPbcDftProblem({ ...draft, geometryData: 'H 0 0 0' }, { cellText: '4 0 0; 0 4 0; 0 0 4', meshText: '1 1 1', driver: 'rhf', functional: 'lda,vwn' }).ok).toBe(false);

    const basePw = {
      cellText: '4 0 0; 0 4 0; 0 0 4', atomsText: '1 H 0 0 0; 1 H 0 0 0.25',
      meshText: '1, 1, 1', cutoffHartree: '3.0', nElectrons: '2', spin: '0',
      model: 'gaussian' as const, depthHartree: '0.5', sigmaBohr: '0.8', coreRadiusBohr: '1.0',
    };
    const pw = buildPlaneWaveDftSpec(basePw);
    expect(pw.ok).toBe(true);
    if (pw.ok) {
      expect(pw.spec.cell_angstrom).toEqual([[4, 0, 0], [0, 4, 0], [0, 0, 4]]);
      expect(pw.spec.atoms).toEqual([
        { charge: 1, symbol: 'H', fractional: [0, 0, 0] },
        { charge: 1, symbol: 'H', fractional: [0, 0, 0.25] },
      ]);
      expect(pw.spec.pseudopotential).toEqual({ model: 'gaussian', depth_hartree: 0.5, sigma_bohr: 0.8 });
      expect(pw.spec.cutoff_hartree).toBe(3);
      expect(pw.spec.n_electrons).toBe(2);
      expect(pw.spec.spin).toBe(0);
    }
    const emptyCore = buildPlaneWaveDftSpec({ ...basePw, model: 'empty_core', coreRadiusBohr: '1.2' });
    expect(emptyCore.ok).toBe(true);
    if (emptyCore.ok) expect(emptyCore.spec.pseudopotential).toEqual({ model: 'empty_core', core_radius_bohr_default: 1.2 });
    expect(buildPlaneWaveDftSpec({ ...basePw, cutoffHartree: '0.2' }).ok).toBe(false);
    expect(buildPlaneWaveDftSpec({ ...basePw, cutoffHartree: 'abc' }).ok).toBe(false);
    expect(buildPlaneWaveDftSpec({ ...basePw, meshText: '3 2 2' }).ok).toBe(false);
    expect(buildPlaneWaveDftSpec({ ...basePw, nElectrons: '3', spin: '0' }).ok).toBe(false);
    expect(buildPlaneWaveDftSpec({ ...basePw, nElectrons: '2', spin: '1' }).ok).toBe(false);
    expect(buildPlaneWaveDftSpec({ ...basePw, nElectrons: '1', spin: '1' }).ok).toBe(true);
    expect(buildPlaneWaveDftSpec({ ...basePw, depthHartree: '0' }).ok).toBe(false);
    expect(buildPlaneWaveDftSpec({ ...basePw, sigmaBohr: '9' }).ok).toBe(false);
    expect(buildPlaneWaveDftSpec({ ...basePw, model: 'empty_core', coreRadiusBohr: '9' }).ok).toBe(false);
    expect(buildPlaneWaveDftSpec({ ...basePw, atomsText: '' }).ok).toBe(false);
    expect(formatEv(null)).toBe('—');
    expect(formatEv(1.3606)).toBe('1.3606 eV');
  });
});

describe('QPE control parsing', () => {
  it('validates n_eval, optional target accuracy, shots and seed bounds', () => {
    const ok = parseQpeControls({ nEval: '10', targetAccuracyMha: '1.6', shots: '1024', seed: '7' });
    expect(ok).toEqual({ ok: true, value: { n_eval: 10, target_accuracy_mha: 1.6, shots: 1024, seed: 7 } });
    const noTarget = parseQpeControls({ nEval: '8', targetAccuracyMha: '', shots: '512', seed: '-3' });
    expect(noTarget.ok).toBe(true);
    if (noTarget.ok) expect(noTarget.value.target_accuracy_mha).toBeNull();
    for (const nEval of ['2', '13', '1.5', 'x']) {
      expect(parseQpeControls({ nEval, targetAccuracyMha: '', shots: '512', seed: '7' }).ok).toBe(false);
    }
    for (const target of ['0', '-1', '1001', 'NaN', 'abc']) {
      expect(parseQpeControls({ nEval: '8', targetAccuracyMha: target, shots: '512', seed: '7' }).ok).toBe(false);
    }
    for (const shots of ['127', '50001', '1.5', 'x']) {
      expect(parseQpeControls({ nEval: '8', targetAccuracyMha: '', shots, seed: '7' }).ok).toBe(false);
    }
    expect(parseQpeControls({ nEval: '8', targetAccuracyMha: '', shots: '512', seed: 'abc' }).ok).toBe(false);
  });
});
