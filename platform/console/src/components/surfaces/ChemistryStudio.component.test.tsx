import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { ChemistryStudio } from './ChemistryStudio';

type Call = { method: string; path: string; body?: Record<string, unknown> };

function json(payload: unknown, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    statusText: status === 200 ? 'OK' : 'Error',
    json: async () => payload,
    text: async () => JSON.stringify(payload),
    headers: new Headers({ 'Content-Type': 'application/json' }),
  };
}

afterEach(() => vi.unstubAllGlobals());

function installFetch(handler: (call: Call) => ReturnType<typeof json>) {
  const calls: Call[] = [];
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    const parsed = new URL(String(url), 'http://localhost');
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
    const call = { method, path: parsed.pathname, body };
    calls.push(call);
    return handler(call);
  });
  return calls;
}

function qsePayload(overrides: Record<string, unknown> = {}) {
  return {
    success: true, kind: 'qse_offline', measured: false, hardware: false, claimable: false,
    provenance_schema: 'kubona.chemistry.provenance/v1',
    deterministic_result_sha256: 'a'.repeat(64),
    ground_energy: -1.13727, gap_hartree: 0.62,
    exact_energies_hartree: [-1.13727, -0.517], root_errors_mha: [0.0001, 0.002],
    active_space: { ncas: 2, nelecas: 2, full_space: false },
    evidence_class: 'offline_active_space_qse', ...overrides,
  };
}

describe('ChemistryStudio in a real browser', () => {
  it('starts empty, validates canonical problem, runs QSE/export and exposes fail-closed claim ladder', async () => {
    let qseCallCount = 0;
    const calls = installFetch((call) => {
      if (call.method === 'POST' && call.path === '/api/chemistry/qse') {
        qseCallCount += 1;
        return json(qsePayload());
      }
      if (call.method === 'POST' && call.path === '/api/chemistry/skqd') {
        return json({
          success: true, kind: 'chemistry_skqd', measured: true, simulated: true, hardware: false, claimable: false,
          provenance_schema: 'kubona.chemistry.provenance/v1', deterministic_result_sha256: 'e'.repeat(64),
          energy: -1.137270, energy_exact: -1.137270, delta_mha: 0.0004,
          time_values: [0.4, 1.0], unique_sampled_bitstrings: 2,
          active_space: { ncas: 2, nelecas: 2, full_space: false },
          evidence_class: 'skqd_circuit_sampling',
        });
      }
      if (call.method === 'POST' && call.path === '/api/chemistry/export') {
        return json({
          success: true, kind: 'chemistry_export', format: 'qcschema', size_bytes: 123,
          content: '{"schema_name":"qcschema"}', content_sha256: 'c'.repeat(64),
          measured: false, hardware: false, claimable: false,
        });
      }
      if (call.method === 'POST' && call.path === '/api/chemistry/publication/build') {
        return json({
          success: true, kind: 'chemistry_publication_build', signed: false, verified: true,
          self_verified: true, signature_verified: false, bundle_sha256: 'a'.repeat(64),
          bundle: {
            schema: 'kubona.chemistry.publication_bundle/v1', bundle_sha256: 'a'.repeat(64), title: 'Bundle',
            ro_crate: { '@context': 'https://w3id.org/ro/crate/1.2/context', '@graph': [
              { '@id': './', '@type': 'Dataset', license: 'https://creativecommons.org/licenses/by/4.0/' },
            ] },
          },
        });
      }
      if (call.method === 'POST' && call.path === '/api/chemistry/publication/verify') {
        const signed = call.body?.signed_bundle as Record<string, unknown> | undefined;
        if (signed) {
          const inner = signed.bundle as Record<string, unknown>;
          if (!String(inner.title || '').includes('tampered')) {
            return json({
              success: true, kind: 'chemistry_publication_verify', ok: true, verified: true,
              signature_verified: true, bundle_verified: true, bundle_sha256: 'a'.repeat(64),
              signature_domain: 'kubona.chemistry.publication.v1:test',
            });
          }
          return json({ message: 'bundle_sha256 mismatch (tampered)' }, 409);
        }
        return json({
          success: true, kind: 'chemistry_publication_verify', ok: true, verified: true,
          signature_verified: false, bundle_verified: true, bundle_sha256: 'a'.repeat(64),
        });
      }
      if (call.method === 'POST' && call.path === '/api/chemistry/publication/sign') {
        return json({
          success: true, kind: 'chemistry_signed_publication_bundle', signed: true, verified: true,
          self_verified: true, signature_verified: true, bundle_sha256: 'a'.repeat(64),
          bundle: call.body?.bundle, signed_bundle: { schema: 'kubona.chemistry.signed_publication_bundle/v1', signed: true, bundle: call.body?.bundle, bundle_sha256: 'a'.repeat(64), signature_domain: 'kubona.chemistry.publication.v1:test' },
          signature_domain: 'kubona.chemistry.publication.v1:test', kid: 'ed25519:test', ledger_event_id: 5,
        });
      }
      if (call.method === 'POST' && call.path === '/api/chemistry/chem-bio') {
        return json({
          success: true, kind: 'chem_bio_lead', measured: false, hardware: false, claimable: false,
          provenance_schema: 'kubona.chemistry.provenance/v1', deterministic_result_sha256: 'd'.repeat(64),
          contact_count: 2, contact_atom_set: 'pdb_heavy_atoms', binding_claim: 'not_assessed',
          binding_affinity: null, contact_residues: ['A:ALA1'],
          overclaim_lock: { binding_claim: 'not_assessed', claimable: false },
          evidence_class: 'chem_bio_computational_lead',
        });
      }
      return json({ message: 'not found' }, 404);
    });
    const screen = await render(<ChemistryStudio sessionId="s1" />);
    expect(screen.container.textContent ?? '').toContain('No chemistry result yet');

    await screen.getByRole('button', { name: /Load H2 example/ }).click();
    const textarea = screen.getByLabelText('Geometry data').element() as HTMLTextAreaElement;
    expect(textarea.value).toContain('H 0 0 0; H 0 0 0.7414');
    expect(screen.container.textContent ?? '').toContain('2 atoms parsed from atom string');

    await screen.getByRole('tab', { name: /QSE spectrum/ }).click();
    await screen.getByRole('button', { name: /Run QSE spectrum/ }).click();
    await expect.poll(() => calls.some((c) => c.method === 'POST' && c.path === '/api/chemistry/qse')).toBe(true);
    const qseCall = calls.find((c) => c.path === '/api/chemistry/qse');
    expect(qseCall?.body?.schema).toBe('kubona.chemistry.problem/v1');
    expect((qseCall?.body?.method as Record<string, unknown>).basis).toBe('sto-3g');
    expect(qseCall?.body?.n_roots).toBe(4);
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('-1.137270 Ha');
    const txt = screen.container.textContent ?? '';
    expect(txt).toContain('0.0001');
    expect(txt).toContain('Claimable: claimable=false (not a claim)');
    expect(txt).toContain('Provenance: kubona.chemistry.provenance/v1');
    expect(txt).not.toContain('No chemistry result yet');
    expect(screen.container.textContent ?? '').toContain('Provenance: kubona.chemistry.provenance/v1');

    // E-17: RO-Crate 1.2 build/verify/sign/tampered-verify UI state.
    await screen.getByRole('tab', { name: /Export & provenance/ }).click();
    await screen.getByRole('button', { name: 'Build publication bundle' }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('Built RO-Crate 1.2 publication bundle');
    const summaryAfterBuild = screen.container.querySelector('[data-testid="publication-summary"]')?.textContent ?? '';
    expect(summaryAfterBuild).toContain('RO-Crate 1.2');
    expect(summaryAfterBuild).toContain('License');
    expect(summaryAfterBuild).toContain('https://creativecommons.org/licenses/by/4.0/');
    expect(summaryAfterBuild).toContain('unsigned (operator bearer required)');
    await screen.getByRole('button', { name: 'Verify publication bundle' }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('Verified bundle');
    await screen.getByLabelText('Operator token (signing only; kept in memory)').fill('op-token');
    await screen.getByRole('button', { name: 'Sign publication bundle' }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('Signed bundle');
    expect(screen.container.querySelector('[data-testid="publication-summary"]')?.textContent ?? '').toContain('ed25519:test');
    expect(screen.container.querySelector('[data-testid="publication-summary"]')?.textContent ?? '').toContain('5');
    const signedCall = calls.find((c) => c.path === '/api/chemistry/publication/sign');
    expect(signedCall?.body?.bundle).toBeTruthy();
    await screen.getByRole('button', { name: 'Verify signed publication', exact: true }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('Signed publication verified: signature_verified=true');
    await screen.getByRole('button', { name: /Verify tampered publication/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('Signed verify failed (tampered)');
    expect(screen.container.textContent ?? '').toContain('Signed publication verify failed (tampered bundle refused)');

    await screen.getByRole('tab', { name: /QSE spectrum/ }).click();
    await screen.getByRole('button', { name: /Run SKQD sampling/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('unique bitstrings 2');
    const skqdCall = calls.find((c) => c.path === '/api/chemistry/skqd');
    expect(skqdCall?.body?.shots).toBe(256);
    expect(skqdCall?.body?.time_values).toEqual([0.4, 1.0]);
    expect(screen.container.textContent ?? '').toContain('simulator only');

    await screen.getByRole('tab', { name: /Export & provenance/ }).click();
    await screen.getByRole('button', { name: /Export QCSchema projection/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('cccccccccccc');
    expect(screen.container.textContent ?? '').toContain('Format: qcschema · size 123 bytes');
    expect((screen.getByRole('button', { name: 'Download qcschema' }).element() as HTMLButtonElement).disabled).toBe(false);
    expect(screen.container.textContent ?? '').toContain('content sha256: cccccccccccc');
    // WP-05: exporting changed the selected projection; building still uses
    // the latest provenanced computational result (SKQD), never the export.
    await screen.getByRole('button', { name: 'Build publication bundle' }).click();
    await expect.poll(() => calls.filter((c) => c.path === '/api/chemistry/publication/build').length, { timeout: 5000 }).toBe(2);
    const secondBuild = calls.filter((c) => c.path === '/api/chemistry/publication/build').at(-1);
    expect((secondBuild?.body?.result as Record<string, unknown> | undefined)?.kind).toBe('chemistry_skqd');
    expect(screen.container.textContent ?? '').toContain('Built RO-Crate 1.2 publication bundle');

    await screen.getByRole('tab', { name: /Chem-bio lead/ }).click();
    const pdb = 'ATOM      1  CA  ALA A   1       1.000   0.000   0.000  1.00 20.00           C\nEND\n';
    const structArea = screen.getByLabelText('Protein PDB/mmCIF').element() as HTMLTextAreaElement;
    await screen.getByLabelText('Protein PDB/mmCIF').fill(pdb);
    await screen.getByLabelText('Ligand SMILES').fill('CCO');
    await screen.getByRole('button', { name: /Run chem-bio contact/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('Binding: not_assessed');
    expect(screen.container.textContent ?? '').toContain('Contacts: 2 (pdb_heavy_atoms)');
    expect(structArea.value).toContain('ATOM');
    expect(qseCallCount).toBe(1);
  });

  it('rejects overclaimed responses and refuses invalid problem drafts before dispatch', async () => {
    const calls = installFetch((call) => {
      if (call.method === 'POST' && call.path === '/api/chemistry/qse') {
        return json(qsePayload({ claimable: true }));
      }
      return json({ message: 'not found' }, 404);
    });
    const screen = await render(<ChemistryStudio sessionId="s1" />);
    await screen.getByRole('tab', { name: /QSE spectrum/ }).click();
    await screen.getByRole('tab', { name: /Export & provenance/ }).click();
    expect((screen.getByRole('button', { name: 'Build publication bundle' }).element() as HTMLButtonElement).disabled).toBe(true);
    expect(screen.container.textContent ?? '').toContain('exports and projections are not publications');
    await screen.getByRole('tab', { name: /QSE spectrum/ }).click();
    // Empty geometry: button disabled and no request dispatched.
    expect((screen.getByRole('button', { name: /Run QSE spectrum/ }).element() as HTMLButtonElement).disabled).toBe(true);
    await screen.getByRole('button', { name: /Load H2 example/ }).click();
    await screen.getByRole('button', { name: /Run QSE spectrum/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('overclaim rejected');
    expect(screen.container.textContent ?? '').toContain('No chemistry result yet');
    // Invalid parity disables actions with a visible validation issue.
    await screen.getByLabelText('ncas').fill('4');
    await screen.getByLabelText('nelecas').fill('5');
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('electron parity error');
    expect((screen.getByRole('button', { name: /Run QSE spectrum/ }).element() as HTMLButtonElement).disabled).toBe(true);
    expect(calls.filter((c) => c.path === '/api/chemistry/qse').length).toBe(1);
  });


  it('runs PES, reaction, QPE and AIMD frontier views with fail-closed validation', async () => {
    const calls: Call[] = [];
    let pollIndex = 0;
    const experiments: Array<Record<string, unknown>> = [];
    const qpePayload = {
      success: true, kind: 'chemistry_qpe', measured: false, simulated: true, hardware: false, claimable: false,
      provenance_schema: 'kubona.chemistry.provenance/v1', deterministic_result_sha256: '1'.repeat(64),
      energy_estimate_hartree: -1.137, casci_anchor_hartree: -1.1374, delta_mha: 0.4,
      phase_bits: '0001001010', modal_probability: 0.86, evidence_class: 'qpe_circuit_simulation',
      resolution_mha: 8.6644, accuracy_bound_mha: 4.3322, n_evaluation_qubits: 8,
      min_n_eval_for_chemical_accuracy: 10, meets_chemical_accuracy_resolution: false,
      accuracy_warning: 'requested n_eval=8 yields phase-bin accuracy bound 4.3322 mHa, above the 1.6 mHa chemical-accuracy limit; use n_eval>=10',
    };
    const aimdPayload = {
      success: true, kind: 'chemistry_aimd', measured: false, hardware: false, claimable: false,
      provenance_schema: 'kubona.chemistry.provenance/v1', deterministic_result_sha256: '2'.repeat(64),
      total_energy_drift_mha: 0.012, temperature_final_kelvin: 127.5, steps: 2,
      evidence_class: 'born_oppenheimer_aimd_rhf_gradients',
    };
    const pesPayload = {
      success: true, kind: 'pes', measured: true, hardware: false, claimable: false,
      provenance_schema: 'kubona.chemistry.provenance/v1',
      points: [{ bond_distance: 0.6, energy: -1.08, delta_mha: 2.1 }, { bond_distance: 2.0, energy: -0.93, delta_mha: 1.3 }],
    };
    const reactionPayload = {
      success: true, kind: 'reaction', measured: true, hardware: false, claimable: false,
      provenance_schema: 'kubona.chemistry.provenance/v1',
      reaction_energy: 0.15, reaction_energy_exact: 0.149,
    };
    const jobFor = (id: string, kind: string, result: Record<string, unknown>) => ({
      id, session_id: 's1', status: 'completed', job_type: kind, params_json: {},
      result_json: result, created_at: '', completed_at: '',
    });
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      const parsed = new URL(String(url), 'http://localhost');
      const method = (init?.method ?? 'GET').toUpperCase();
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
      calls.push({ method, path: parsed.pathname, body });
      if (method === 'POST' && parsed.pathname === '/api/chemistry/qpe') return json(qpePayload);
      if (method === 'POST' && parsed.pathname === '/api/chemistry/aimd') return json(aimdPayload);
      if (method === 'POST' && parsed.pathname === '/api/experiments') {
        const spec = (body?.spec ?? {}) as Record<string, unknown>;
        experiments.push(spec);
        const kind = String(spec.kind || '');
        const id = kind === 'pes' ? 'pes-1' : 'rxn-1';
        return json({ job: { id, session_id: 's1', status: 'QUEUED', job_type: kind, params_json: {} } });
      }
      if (method === 'GET' && parsed.pathname.startsWith('/api/jobs/')) {
        pollIndex += 1;
        const id = parsed.pathname.split('/').pop() ?? '';
        const isPes = id === 'pes-1';
        return json({ job: jobFor(id, isPes ? 'pes' : 'reaction', isPes ? pesPayload : reactionPayload) });
      }
      return json({ message: 'not found' }, 404);
    });
    const screen = await render(<ChemistryStudio sessionId="s1" />);
    await screen.getByRole('button', { name: /Load H2 example/ }).click();
    await screen.getByRole('tab', { name: /PES · reaction · frontier/ }).click();
    // PES invalid range refuses without dispatching an experiment.
    await screen.getByLabelText('PES r max (Å)').fill('0.5');
    await screen.getByRole('button', { name: /Run PES scan/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('0.3 <= r min < r max <= 10');
    expect(experiments).toHaveLength(0);
    await screen.getByLabelText('PES r max (Å)').fill('2.0');
    await screen.getByRole('button', { name: /Run PES scan/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('R 0.6000 Å');
    expect(screen.getByLabelText('PES profile')).toBeTruthy();
    expect(screen.container.textContent ?? '').not.toContain('ended completed');
    expect(screen.container.textContent ?? '').toContain('R 0.6000 Å');
    expect(String(experiments[0]?.atom)).toContain('{r}');
    expect(experiments[0]?.r_min).toBe(0.6);
    expect(experiments[0]?.ncas).toBe(2);
    // Reaction invalid product distance refuses; valid submits endpoints.
    await screen.getByLabelText('Product distance (Å)').fill('0.1');
    await screen.getByRole('button', { name: /Run reaction energy/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('product distance must be in [0.3,10]');
    expect(experiments).toHaveLength(1);
    await screen.getByLabelText('Product distance (Å)').fill('2.0');
    await screen.getByRole('button', { name: /Run reaction energy/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('Reaction ΔE');
    expect(experiments).toHaveLength(2);
    expect(String(experiments[1]?.reactant_atom)).toContain('0.741400');
    expect(String(experiments[1]?.product_atom)).toContain('2.000000');
    // Direct QPE and AIMD routes expose bounded frontier results.
    await screen.getByRole('button', { name: /Run QPE circuit/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('phase bits 0001001010');
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('Resolution 8.664 mHa');
    expect(screen.container.textContent ?? '').toContain('min n_eval 10');
    expect(screen.container.textContent ?? '').toContain('below chemical-accuracy resolution');
    expect((screen.container.querySelector('[data-testid="qpe-accuracy-warning"]') as HTMLElement | null)?.textContent ?? '').toContain('use n_eval>=10');
    expect(calls.find((c) => c.path === '/api/chemistry/qpe')?.body?.n_eval).toBe(8);
    await screen.getByRole('button', { name: /Run AIMD NVE/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('AIMD drift');
    expect(calls.find((c) => c.path === '/api/chemistry/aimd')?.body?.steps).toBe(2);
    expect(pollIndex).toBeGreaterThan(0);
  });


  it('renders 3D geometry and validated orbital grid/energy ladder from an active-space result', async () => {
    const calls: Call[] = [];
    const experiments: Array<Record<string, unknown>> = [];
    const values = Array<number>(125).fill(0);
    values[0] = 1; values[63] = -0.8; values[124] = 0.4;
    const result = {
      success: true, kind: 'chemistry_active_space', measured: false, hardware: false, claimable: false,
      provenance_schema: 'kubona.chemistry.provenance/v1', deterministic_result_sha256: 'e'.repeat(64),
      suggested_active_space: { ncas: 2, nelecas: 2, selection_method: 'canonical_frontier' },
      diagnostics: {
        orbital_energies_hartree: [-1.0, -0.5, 0.2],
        orbital_occupations: [2, 2, 0],
        n_occupied_spatial_orbitals: 2,
      },
      orbital_view: {
        orbital_index: 1, orbital_energy_hartree: -0.5, orbital_occupation: 2, occupied: true,
        spin: 0, basis: 'sto-3g', grid_shape: [5, 5, 5], grid_points: 125,
        origin_angstrom: [-2.5, -2.5, -2.5], upper_angstrom: [2.5, 2.5, 2.5],
        spacing_angstrom: [1.25, 1.25, 1.25], bounds_margin_angstrom: 2,
        normalized_by_max_abs: true, max_abs_amplitude: 0.42,
        values_normalized: values,
      },
    };
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      const parsed = new URL(String(url), 'http://localhost');
      const method = (init?.method ?? 'GET').toUpperCase();
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
      calls.push({ method, path: parsed.pathname, body });
      if (method === 'POST' && parsed.pathname === '/api/experiments') {
        const spec = (body?.spec ?? {}) as Record<string, unknown>;
        experiments.push(spec);
        return json({ job: { id: 'orb-1', session_id: 's1', status: 'QUEUED', job_type: 'chemistry_active_space', params_json: {} } });
      }
      if (method === 'GET' && parsed.pathname === '/api/jobs/orb-1') {
        return json({
          job: {
            id: 'orb-1', session_id: 's1', status: 'completed', job_type: 'chemistry_active_space',
            params_json: {}, result_json: result, created_at: '', completed_at: '',
          },
        });
      }
      return json({ message: 'not found' }, 404);
    });
    const screen = await render(<ChemistryStudio sessionId="s1" />);
    await screen.getByRole('button', { name: /Load H2 example/ }).click();
    await screen.getByRole('tab', { name: /3D & orbitals/ }).click();
    const geometry = screen.container.querySelector('svg[aria-label="3D projected molecular geometry"]');
    expect(geometry).toBeTruthy();
    expect(geometry!.querySelectorAll('circle')).toHaveLength(2);
    expect(geometry!.querySelectorAll('line')).toHaveLength(1);
    expect(screen.container.textContent ?? '').toContain('yaw 24° · pitch -16°');
    await screen.getByRole('button', { name: /Rotate yaw \+30°/ }).click();
    expect(screen.container.textContent ?? '').toContain('yaw 54° · pitch -16°');
    await screen.getByRole('button', { name: /Reset view/ }).click();
    expect(screen.container.textContent ?? '').toContain('yaw 24° · pitch -16°');
    expect(screen.container.textContent ?? '').toContain('No orbital grid loaded');

    await screen.getByRole('button', { name: /Run active-space orbital view/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('MO 1');
    expect(experiments).toHaveLength(1);
    expect(experiments[0]?.kind).toBe('chemistry_active_space');
    expect(experiments[0]?.include_orbital_grid).toBe(true);
    expect(experiments[0]?.orbital_grid_dim).toBe(9);
    expect(experiments[0]?.orbital_index).toBeUndefined();
    const cloud = screen.container.querySelector('svg[aria-label="Real orbital 1 normalized grid point cloud"]');
    expect(cloud).toBeTruthy();
    expect(cloud!.querySelectorAll('circle')).toHaveLength(3);
    expect(screen.container.textContent ?? '').toContain('max|ψ| 0.4200');
    expect(screen.getByRole('img', { name: /Canonical orbital energy ladder/ })).toBeTruthy();
    expect(screen.container.textContent ?? '').toContain('Canonical orbital energies from solver diagnostics');

    // Invalid orbital index refuses before dispatching.
    await screen.getByLabelText('Orbital index (blank = HOMO)').fill('-1');
    await screen.getByRole('button', { name: /Run active-space orbital view/ }).click();
    expect(screen.container.textContent ?? '').toContain('orbital_index must be a non-negative integer');
    expect(experiments).toHaveLength(1);
    await screen.getByLabelText('Orbital index (blank = HOMO)').fill('2');
    await screen.getByRole('button', { name: /Run active-space orbital view/ }).click();
    await expect.poll(() => experiments.length, { timeout: 5000 }).toBe(2);
    expect(experiments[1]?.orbital_index).toBe(2);
    expect(experiments[1]?.orbital_grid_dim).toBe(9);
  });


  it('runs DMET embedding and GIAO-RHF NMR direct flows with fail-closed validation', async () => {
    const calls: Call[] = [];
    const calls2 = installFetch((call) => {
      if (call.method === 'POST' && call.path === '/api/chemistry/embedding') {
        calls.push(call);
        return json({
          success: true, kind: 'embedding_offline', measured: false, hardware: false, claimable: false,
          provenance_schema: 'kubona.chemistry.provenance/v1', deterministic_result_sha256: '7'.repeat(64),
          embedding_scheme: 'dmet_oneshot_fci_v1', solver: 'exact_fci_impurity',
          total_energy_hartree: -1.13727, delta_vs_full_fci_mha: 0.001,
        });
      }
      if (call.method === 'POST' && call.path === '/api/chemistry/nmr') {
        calls.push(call);
        return json({
          success: true, kind: 'chemistry_nmr', measured: false, hardware: false, claimable: false,
          provenance_schema: 'kubona.chemistry.provenance/v1', deterministic_result_sha256: '8'.repeat(64),
          shielding_isotropic_ppm: [25.1, -3.2], cphf_converged: true,
        });
      }
      return json({ message: 'not found' }, 404);
    });
    const screen = await render(<ChemistryStudio sessionId="s1" />);
    await screen.getByRole('button', { name: /Load H2 example/ }).click();
    await screen.getByLabelText('Fragment atom indices').fill('bad');
    await screen.getByRole('button', { name: /Run DMET embedding/ }).click();
    expect(screen.container.textContent ?? '').toContain('Fragment atom indices must be comma-separated non-negative integers');
    expect(calls).toHaveLength(0);
    await screen.getByLabelText('Fragment atom indices').fill('0');
    await screen.getByRole('button', { name: /Run DMET embedding/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('DMET dmet_oneshot_fci_v1');
    expect(screen.container.textContent ?? '').toContain('1.137270 Ha');
    expect(screen.container.textContent ?? '').toContain('0.001 mHa');
    expect(calls.find((c) => c.path === '/api/chemistry/embedding')?.body?.fragment_atoms).toEqual([0]);
    expect(calls.find((c) => c.path === '/api/chemistry/embedding')?.body?.embedding_scheme).toBe('dmet');

    await screen.getByRole('tab', { name: /Export & provenance/ }).click();
    await screen.getByRole('button', { name: /GIAO-RHF NMR shielding/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('25.100, -3.200');
    expect(screen.container.textContent ?? '').toContain('absolute shielding is not a chemical shift');
    expect(calls2.filter((c) => c.path === '/api/chemistry/nmr')).toHaveLength(1);
  });


  it('runs periodic Gaussian PBC DFT and plane-wave DFT builders with fail-closed validation', async () => {
    const calls2 = installFetch((call) => {
      if (call.method === 'POST' && call.path === '/api/chemistry/pbc-dft') {
        return json({
          success: true, kind: 'periodic_pbc_dft', measured: false, hardware: false, claimable: false,
          provenance_schema: 'kubona.chemistry.provenance/v1', deterministic_result_sha256: 'b'.repeat(64),
          band_gap_hartree: 0.05, band_gap_ev: 1.3606,
          direct_band_gap_hartree: 0.05, direct_band_gap_ev: 1.3606,
          gap_type: 'direct', basis_kind: 'atom_centered_gaussian', plane_wave: false,
          n_electrons: 2, n_kpoints: 1, total_energy_hartree: -1.2,
        });
      }
      if (call.method === 'POST' && call.path === '/api/chemistry/plane-wave-dft') {
        return json({
          success: true, kind: 'plane_wave_dft', measured: false, hardware: false, claimable: false,
          provenance_schema: 'kubona.chemistry.provenance/v1', deterministic_result_sha256: 'c'.repeat(64),
          band_gap_hartree: 0.2, band_gap_ev: 5.4423,
          direct_band_gap_hartree: 0.2, direct_band_gap_ev: 5.4423,
          gap_type: 'direct', n_kpoints: 1, plane_wave_basis_max: 27,
          total_energy_hartree: null, total_energy_refusal: 'neutral cell required',
          pseudopotential: { model: 'gaussian' }, nonlocal_projector_count: 0,
        });
      }
      return json({ message: 'not found' }, 404);
    });
    const screen = await render(<ChemistryStudio sessionId="s1" />);
    await screen.getByRole('button', { name: /Load H2 example/ }).click();
    await screen.getByRole('tab', { name: /PBC & plane wave/ }).click();
    expect(screen.container.textContent ?? '').toContain('Cell parsed; volume 64.0000 Å³');

    const cellLabel = 'Cell vectors (Å): ax ay az; bx by bz; cx cy cz';
    await screen.getByLabelText(cellLabel).fill('1 0 0; 2 0 0; 0 0 4');
    expect(screen.container.textContent ?? '').toContain('Cell input issue: cell lattice vectors are singular');
    expect((screen.getByRole('button', { name: /Run Gaussian PBC DFT\/HF/ }).element() as HTMLButtonElement).disabled).toBe(true);
    expect(calls2.filter((c) => c.path === '/api/chemistry/pbc-dft')).toHaveLength(0);

    await screen.getByLabelText(cellLabel).fill('4 0 0; 0 4 0; 0 0 4');
    await screen.getByLabelText('PBC k-point mesh').fill('2, 1, 1');
    await screen.getByLabelText('PBC functional').selectOptions('pbe');
    await screen.getByRole('button', { name: /Run Gaussian PBC DFT\/HF/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('Band gap: 0.050000 Ha');
    expect(screen.container.textContent ?? '').toContain('1.3606 eV');
    expect(screen.container.textContent ?? '').toContain('Basis: atom_centered_gaussian');
    expect(screen.container.textContent ?? '').toContain('plane_wave=false');
    // Direct-route run history titles couple to the active system/formula label.
    expect(screen.container.textContent ?? '').toContain('Gaussian PBC DFT/HF · H2');
    const pbcCall = calls2.find((c) => c.path === '/api/chemistry/pbc-dft');
    expect((pbcCall?.body?.system as Record<string, unknown>)?.periodic).toEqual({
      cell: [[4, 0, 0], [0, 4, 0], [0, 0, 4]], pbc: [true, true, true], kpoints: { mesh: [2, 1, 1] },
    });
    expect(pbcCall?.body?.method).toEqual({ driver: 'dft', basis: 'sto-3g', functional: 'pbe' });

    // Plane-wave builder: invalid atom rows and cutoff refuse before dispatch.
    const atomLabel = 'Plane-wave atoms: charge [symbol] fx fy fz';
    await screen.getByLabelText(atomLabel).fill('1 H 0 0');
    await screen.getByRole('button', { name: /Run plane-wave DFT/ }).click();
    expect(screen.container.textContent ?? '').toContain('Atom input issue: atom row 1');
    expect(calls2.filter((c) => c.path === '/api/chemistry/plane-wave-dft')).toHaveLength(0);
    await screen.getByLabelText(atomLabel).fill('1 H 0 0 0; 1 H 0 0 0.25');
    await screen.getByLabelText('Plane-wave cutoff (Ha)').fill('100');
    await screen.getByRole('button', { name: /Run plane-wave DFT/ }).click();
    expect(screen.container.textContent ?? '').toContain('cutoff_hartree must be in [0.5,40]');
    expect(calls2.filter((c) => c.path === '/api/chemistry/plane-wave-dft')).toHaveLength(0);
    await screen.getByLabelText('Plane-wave cutoff (Ha)').fill('3.0');
    await screen.getByRole('button', { name: /Run plane-wave DFT/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('refused (neutral cell required)');
    expect(screen.container.textContent ?? '').toContain('0.200000 Ha');
    expect(screen.container.textContent ?? '').toContain('5.4423 eV');
    expect(screen.container.textContent ?? '').toContain('Pseudopotential: gaussian');
    const pwCall = calls2.find((c) => c.path === '/api/chemistry/plane-wave-dft');
    expect(pwCall?.body?.cutoff_hartree).toBe(3);
    expect(pwCall?.body?.pseudopotential).toEqual({ model: 'gaussian', depth_hartree: 0.5, sigma_bohr: 0.8 });
    expect(pwCall?.body?.atoms).toEqual([
      { charge: 1, symbol: 'H', fractional: [0, 0, 0] },
      { charge: 1, symbol: 'H', fractional: [0, 0, 0.25] },
    ]);

    // Empty-core pseudopotential variant sends its core radius field.
    await screen.getByLabelText('Plane-wave pseudopotential').selectOptions('empty_core');
    await screen.getByLabelText('Empty-core radius (bohr)').fill('1.2');
    await screen.getByRole('button', { name: /Run plane-wave DFT/ }).click();
    await expect.poll(() => calls2.filter((c) => c.path === '/api/chemistry/plane-wave-dft').length, { timeout: 5000 }).toBe(2);
    const pwCalls = calls2.filter((c) => c.path === '/api/chemistry/plane-wave-dft');
    expect(pwCalls[1]?.body?.pseudopotential).toEqual({ model: 'empty_core', core_radius_bohr_default: 1.2 });
  });

  it('exposes QPE n_eval/target accuracy controls and preflight-gated recommendation', async () => {
    const calls: Call[] = [];
    const preflightPayload = {
      success: true, ok: true, kind: 'chemistry_qpe', preflight: true,
      n_evaluation_qubits: 8, resolution_mha: 8.6644, accuracy_bound_mha: 4.3322,
      min_n_eval_for_chemical_accuracy: 10, min_n_eval_for_target_accuracy: 10,
      target_accuracy_mha: 1.6, target_accuracy_met: false,
      meets_chemical_accuracy_resolution: false,
      accuracy_warning: 'requested n_eval=8 yields phase-bin accuracy bound 4.3322 mHa, above target_accuracy_mha=1.6; use n_eval>=10',
      evidence_class: 'qpe_preflight_resolution_estimate',
      claimable: false, measured: false, hardware: false,
    };
    const qpePayload = {
      success: true, kind: 'chemistry_qpe', measured: false, simulated: true, hardware: false, claimable: false,
      provenance_schema: 'kubona.chemistry.provenance/v1', deterministic_result_sha256: '1'.repeat(64),
      energy_estimate_hartree: -1.137, casci_anchor_hartree: -1.1374, delta_mha: 0.4,
      phase_bits: '0010100000', modal_probability: 0.86, evidence_class: 'qpe_circuit_simulation',
      resolution_mha: 2.1661, accuracy_bound_mha: 1.0831, n_evaluation_qubits: 10,
      min_n_eval_for_chemical_accuracy: 10, target_accuracy_mha: 1.6, target_accuracy_met: true,
      meets_chemical_accuracy_resolution: true, accuracy_warning: null,
    };
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      const parsed = new URL(String(url), 'http://localhost');
      const method = (init?.method ?? 'GET').toUpperCase();
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
      const call = { method, path: parsed.pathname, body };
      calls.push(call);
      if (method === 'POST' && parsed.pathname === '/api/chemistry/qpe') {
        if (body?.preflight === true) return json(preflightPayload);
        return json({ ...qpePayload, n_evaluation_qubits: Number(body?.n_eval ?? 10) });
      }
      return json({ message: 'not found' }, 404);
    });
    const screen = await render(<ChemistryStudio sessionId="s1" />);
    await screen.getByRole('button', { name: /Load H2 example/ }).click();
    await screen.getByRole('tab', { name: /PES · reaction · frontier/ }).click();
    const nEval = screen.getByLabelText('QPE n_eval (3–12)').element() as HTMLInputElement;
    await userEvent.fill(nEval, '2');
    expect(screen.container.textContent ?? '').toContain('QPE n_eval must be in [3,12]');
    expect((screen.getByRole('button', { name: /Run QPE circuit/ }).element() as HTMLButtonElement).disabled).toBe(true);
    await userEvent.fill(nEval, '8');
    await userEvent.fill(screen.getByLabelText('QPE target accuracy (mHa, optional)').element() as HTMLInputElement, '1.6');
    await userEvent.click(screen.getByRole('button', { name: /Check QPE resolution/ }).element() as HTMLButtonElement);
    await expect.poll(() => screen.container.querySelector('[data-testid="qpe-preflight"]')?.textContent ?? '', { timeout: 5000 }).toContain('target accuracy not met');
    const preCall = calls.find((c) => c.path === '/api/chemistry/qpe' && c.body?.preflight === true);
    expect(preCall?.body?.n_eval).toBe(8);
    expect(preCall?.body?.target_accuracy_mha).toBe(1.6);
    expect(screen.container.querySelector('[data-testid="qpe-preflight-block"]')?.textContent ?? '').toContain('Use n_eval>=10');
    expect((screen.getByRole('button', { name: /Run QPE circuit/ }).element() as HTMLButtonElement).disabled).toBe(true);
    await userEvent.click(screen.getByRole('button', { name: /Use recommended n_eval=10/ }).element() as HTMLButtonElement);
    expect(nEval.value).toBe('10');
    expect((screen.getByRole('button', { name: /Run QPE circuit/ }).element() as HTMLButtonElement).disabled).toBe(false);
    await userEvent.click(screen.getByRole('button', { name: /Run QPE circuit/ }).element() as HTMLButtonElement);
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('phase bits 0010100000');
    const runCall = calls.filter((c) => c.path === '/api/chemistry/qpe' && c.body?.preflight !== true).pop();
    expect(runCall?.body?.n_eval).toBe(10);
    expect(runCall?.body?.target_accuracy_mha).toBe(1.6);
  });
});
