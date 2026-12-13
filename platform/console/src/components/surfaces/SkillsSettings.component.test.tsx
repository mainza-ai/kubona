import { describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import type { SkillsCatalog } from '@/lib/api';
import { SkillsSettings } from './SkillsSettings';

const catalog: SkillsCatalog = {
  skills: [
    {
      name: 'pes-scan',
      description: 'Plan a potential-energy-surface scan with a live classical anchor.',
      role: 'copilot',
      tools: ['get_anchor', 'submit_local_sim'],
      source: 'seed',
      enabled: true,
    },
    {
      name: 'lab-check',
      description: 'A lab-owned readiness check.',
      role: 'copilot',
      tools: [],
      source: 'user',
      enabled: true,
    },
  ],
  faults: [{ code: 'skill_symlink', skill: 'linked', detail: 'SKILL.md is a symlink; refused' }],
  limits: { max_skills: 64, max_skill_bytes: 16384, max_description: 200 },
};

describe('SkillsSettings in a real browser', () => {
  it('lists names, descriptions, tools and rejected-file faults', async () => {
    const screen = await render(<SkillsSettings load={async () => catalog} />);

    await expect.element(screen.getByText('pes-scan')).toBeVisible();
    await expect.element(screen.getByText(/Plan a potential-energy-surface scan/)).toBeVisible();
    await expect.element(screen.getByText('submit_local_sim')).toBeVisible();
    await expect.element(screen.getByText('lab-check')).toBeVisible();
    await expect.element(screen.getByText(/skill_symlink/)).toBeVisible();
    await expect.element(screen.getByText(/SKILL\.md is a symlink/)).toBeVisible();
    await expect.element(screen.getByText(/2 skills · limit 64/)).toBeVisible();
  });

  it('refuses visibly when the catalogue is unavailable', async () => {
    const screen = await render(<SkillsSettings load={async () => null} />);
    await expect.element(screen.getByText(/Skill catalogue unavailable/)).toBeVisible();
    await expect.element(screen.getByText(/No skills are advertised/)).toBeVisible();
  });

  it('loads the real body before saving and writes it back byte-identical', async () => {
    const realBody = '---\nname: lab-check\ndescription: A lab-owned readiness check.\nrole: copilot\ntools:\n---\n# Lab check\n\nReal body text that must survive.\n';
    let saved: { name: string; content: string } | null = null;
    const screen = await render(
      <SkillsSettings
        load={async () => catalog}
        loadBody={async () => ({ ok: true, body: { name: 'lab-check', body: realBody, sections: ['Lab check'] } })}
        save={async (name, content) => {
          saved = { name, content };
          return { ok: true };
        }}
      />,
    );

    await screen.getByRole('button', { name: 'Edit' }).click();
    const editor = screen.getByLabelText('SKILL.md content');
    await vi.waitFor(() => {
      expect((editor.element() as HTMLTextAreaElement).value).toBe(realBody);
    });
    await screen.getByText('Install or update a user skill').click();
    await screen.getByRole('button', { name: 'Install skill' }).click();
    await vi.waitFor(() => expect(saved).toEqual({ name: 'lab-check', content: realBody }));
  });

  it('previews the exact runtime body with its byte budget', async () => {
    const realBody = '---\nname: lab-check\n---\n# Lab check\n\nΔ unicode body.\n';
    const screen = await render(
      <SkillsSettings
        load={async () => catalog}
        loadBody={async () => ({ ok: true, body: { name: 'lab-check', body: realBody, sections: ['Lab check'] } })}
      />,
    );
    await screen.getByRole('button', { name: 'Preview lab-check' }).click();
    const panel = screen.getByTestId('skill-preview');
    await vi.waitFor(() => {
      expect(panel.element().querySelector('pre')?.textContent).toBe(realBody);
    });
    const bytes = new TextEncoder().encode(realBody).length;
    expect(panel.element().textContent).toContain(`${bytes} bytes`);
    expect(panel.element().textContent).toContain('limit 16384');
    await screen.getByRole('button', { name: 'Close preview' }).click();
    await vi.waitFor(() => expect(screen.container.querySelector('[data-testid="skill-preview"]')).toBeNull());
  });

  it('keeps the editor empty when the body cannot be loaded', async () => {
    const screen = await render(
      <SkillsSettings
        load={async () => catalog}
        loadBody={async () => ({ ok: false, error: 'skill body refused (403)' })}
      />,
    );
    await screen.getByRole('button', { name: 'Edit' }).click();
    await vi.waitFor(() => {
      expect((screen.getByLabelText('SKILL.md content').element() as HTMLTextAreaElement).value).toBe('');
    });
    await expect.element(screen.getByText(/nothing can be overwritten/)).toBeVisible();
  });
});
