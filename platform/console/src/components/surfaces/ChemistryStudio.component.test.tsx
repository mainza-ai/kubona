import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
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
          success: true, kind: 'chemistry_skqd', measured: true, simulated: true, hardware: false, claimable: true,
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
          content_sha256: 'c'.repeat(64), measured: false, hardware: false, claimable: false,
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
});
