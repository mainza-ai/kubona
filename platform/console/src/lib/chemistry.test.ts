import { describe, expect, it } from 'vitest';
import {
  buildChemistryProblemDraft,
  claimLadder,
  compareChemistryRuns,
  decodeChemistryResult,
  emptyChemistryDraft,
  parseGeometryPreview,
  sampleChemistryDraft,
} from './chemistry';

describe('chemistry studio model fail-closed contracts', () => {
  it('builds a canonical problem and refuses parity/fields errors', () => {
    expect(buildChemistryProblemDraft(emptyChemistryDraft()).ok).toBe(false);
    const built = buildChemistryProblemDraft(sampleChemistryDraft());
    expect(built.ok).toBe(true);
    if (!built.ok) return;
    const problem = built.problem as Record<string, any>;
    expect(problem.schema).toBe('kubona.chemistry.problem/v1');
    expect(problem.system.geometry.format).toBe('atom');
    expect(problem.method.active_space).toMatchObject({ ncas: 2, nelecas: 2, selection_method: 'manual' });
    expect(buildChemistryProblemDraft({ ...sampleChemistryDraft(), nelecas: '5' }).ok).toBe(false);
    expect(buildChemistryProblemDraft({ ...sampleChemistryDraft(), charge: '9' }).ok).toBe(false);
    expect(buildChemistryProblemDraft({ ...sampleChemistryDraft(), basis: 'made-up' as any }).ok).toBe(false);
    expect(buildChemistryProblemDraft({ ...sampleChemistryDraft(), geometryFormat: 'smiles', geometryData: 'CCO' }).ok).toBe(true);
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
    const cmp = compareChemistryRuns(a.record, b.record) as Record<string, any>;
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
