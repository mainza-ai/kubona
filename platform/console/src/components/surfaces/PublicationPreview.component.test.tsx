import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { PublicationPreview } from './PublicationPreview';
import type { ManuscriptDetail } from '@/domain/publication';

// Deterministic renderer double: the browser lane must prove the preview paints
// canvases and reports failures, not that a third-party PDF parser works.
vi.mock('pdfjs-dist', () => {
  const page = {
    getViewport: ({ scale }: { scale: number }) => ({ width: 612 * scale, height: 792 * scale }),
    render: () => ({ promise: Promise.resolve() }),
  };
  return {
    GlobalWorkerOptions: { workerSrc: '' },
    getDocument: () => ({
      promise: Promise.resolve({ numPages: 2, getPage: async () => page, cleanup: async () => {} }),
      destroy: async () => {},
    }),
  };
});

function detail(over: Record<string, unknown> = {}): ManuscriptDetail {
  return {
    manuscript: {
      id: 'ms_1',
      session_id: 's1',
      title: 'Measured H2 results',
      subtitle: 'A deterministic specimen',
      abstract: 'Measured results only.',
      authors: ['Kubona Operator'],
      state: 'built',
      content_hash: 'abcdef1234567890',
      build_hash: 'build-1',
      review: null,
      source_date_epoch: 1700000000,
      created_at: '2026-11-18T00:00:00Z',
      updated_at: '2026-11-18T00:00:00Z',
      sections: [
        { slug: 'results', title: 'Results', latex: '\\section{Results} measured', position: 0 },
        { slug: 'discussion', title: 'Discussion', latex: '\\section{Discussion}', position: 1 },
      ],
      citations: [],
      artifacts: [
        { name: 'paper.html', sha256: 'a'.repeat(64), size: 10, created_at: '2026-11-18T00:00:00Z' },
        { name: 'main.pdf', sha256: 'b'.repeat(64), size: 10, created_at: '2026-11-18T00:00:00Z' },
        { name: 'figures/fig_energy_benchmark.png', sha256: 'c'.repeat(64), size: 10, created_at: '2026-11-18T00:00:00Z' },
        { name: 'figures/fig_pes_curve.png', sha256: 'd'.repeat(64), size: 10, created_at: '2026-11-18T00:00:00Z' },
      ],
      ...over,
    },
    reviews: [],
    annotations: [],
    open_annotations: 0,
  } as unknown as ManuscriptDetail;
}

function installFetch() {
  const calls: string[] = [];
  vi.stubGlobal('fetch', async (url: string) => {
    const path = new URL(String(url)).pathname;
    calls.push(path);
    if (path.endsWith('/artifacts/paper.html')) {
      return { ok: true, status: 200, json: async () => ({}), blob: async () => new Blob(['<h1>Reader body</h1>'], { type: 'text/html' }) };
    }
    return { ok: true, status: 200, json: async () => ({}), blob: async () => new Blob(['%PDF-1.4'], { type: 'application/pdf' }) };
  });
  return calls;
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

function button(container: HTMLElement, label: string): HTMLButtonElement | undefined {
  return Array.from(container.querySelectorAll('button')).find((b) => b.textContent?.includes(label)) as HTMLButtonElement | undefined;
}

describe('PublicationPreview', () => {
  it('renders the built HTML5 reader in a sandboxed iframe by default', async () => {
    const calls = installFetch();
    const screen = await render(<PublicationPreview sessionId="s1" detail={detail()} />);

    await vi.waitFor(() => expect(screen.container.querySelector('iframe[title="Publication HTML5 Reader"]')).toBeTruthy());
    const iframe = screen.container.querySelector('iframe[title="Publication HTML5 Reader"]') as HTMLIFrameElement;
    expect(iframe.getAttribute('sandbox')).toBe('allow-popups allow-popups-to-escape-sandbox');
    expect(iframe.getAttribute('srcdoc')).toContain('Reader body');
    expect(calls.some((p) => p.endsWith('/artifacts/paper.html'))).toBe(true);
  });

  it('lists every compiled figure and opens the LaTeX source per section', async () => {
    installFetch();
    const screen = await render(<PublicationPreview sessionId="s1" detail={detail()} />);
    await vi.waitFor(() => expect(button(screen.container, 'Figures (2)')).toBeTruthy());

    button(screen.container, 'Figures (2)')!.click();
    await vi.waitFor(() => expect(screen.container.querySelectorAll('figure img').length).toBe(2));
    const alts = Array.from(screen.container.querySelectorAll('figure img')).map((img) => img.getAttribute('alt'));
    expect(alts).toEqual(['figures/fig_energy_benchmark.png', 'figures/fig_pes_curve.png']);

    button(screen.container, 'LaTeX Source (2)')!.click();
    await vi.waitFor(() => expect(screen.container.querySelectorAll('details').length).toBe(2));
    expect(screen.container.textContent).toContain('Results');
    expect(screen.container.textContent).toContain('measured');
  });

  it('shows an honest draft reader when no HTML artifact exists yet', async () => {
    installFetch();
    const screen = await render(
      <PublicationPreview
        sessionId="s1"
        detail={detail({ state: 'draft', build_hash: '', artifacts: [] })}
      />,
    );
    await vi.waitFor(() => expect(screen.container.textContent).toContain('Not yet compiled'));
    expect(screen.container.querySelector('iframe')).toBeNull();
    expect(screen.container.textContent).toContain('Discussion');
  });

  it('loads the compiled PDF only when the PDF tab is opened and paints canvases', async () => {
    const calls = installFetch();
    const screen = await render(<PublicationPreview sessionId="s1" detail={detail()} />);
    await vi.waitFor(() => expect(button(screen.container, 'PDF Preview')).toBeTruthy());
    expect(calls.some((p) => p.endsWith('/artifacts/main.pdf'))).toBe(false);

    button(screen.container, 'PDF Preview')!.click();
    await vi.waitFor(() => {
      expect(screen.container.querySelectorAll('[data-testid="pdf-canvas-preview"] canvas').length).toBe(2);
    });
    expect(screen.container.textContent).toContain('2 pages rendered from the compiled PDF');
    expect(screen.container.querySelector('iframe[title="Compiled PDF Preview"]')).toBeNull();
    expect(calls.some((p) => p.endsWith('/artifacts/main.pdf'))).toBe(true);
  });

  it('never leaves a silent blank PDF pane: a fetch failure is stated and retryable', async () => {
    let failing = true;
    vi.stubGlobal('fetch', async (url: string) => {
      const path = new URL(String(url)).pathname;
      if (path.endsWith('/artifacts/main.pdf')) {
        if (failing) {
          return { ok: false, status: 401, json: async () => ({ message: 'lab session expired' }), text: async () => 'lab session expired' };
        }
        return { ok: true, status: 200, json: async () => ({}), blob: async () => new Blob(['%PDF-1.4'], { type: 'application/pdf' }) };
      }
      return { ok: true, status: 200, json: async () => ({}), blob: async () => new Blob(['<h1>Reader</h1>'], { type: 'text/html' }) };
    });
    const screen = await render(<PublicationPreview sessionId="s1" detail={detail()} />);
    await vi.waitFor(() => expect(button(screen.container, 'PDF Preview')).toBeTruthy());
    button(screen.container, 'PDF Preview')!.click();
    await vi.waitFor(() => {
      expect(screen.container.querySelector('[role="alert"]')?.textContent).toContain('could not be previewed');
    });
    expect(screen.container.textContent).toContain('lab session expired');

    // Retry must re-render into the canvas host that the error state kept
    // mounted; a null ref here was a real bug caught by live testing.
    failing = false;
    button(screen.container, 'Retry preview')!.click();
    await vi.waitFor(() => {
      expect(screen.container.querySelectorAll('[data-testid="pdf-canvas-preview"] canvas').length).toBe(2);
    });
  });
});

describe('PublicationPreview draft section editing (F-02)', () => {
  it('saves a section override and rebuilds', async () => {
    const calls: Array<{ url: string; method: string; body?: string }> = [];
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      calls.push({ url: String(url), method: String(init?.method ?? 'GET'), body: init?.body ? String(init.body) : undefined });
      const body = init?.method === 'PUT'
        ? detail({ state: 'draft', artifacts: [], sections: [{ slug: 'results', title: 'Results', latex: '\\section{Results} edited $E=-1.137\\,\\mathrm{Ha}$', position: 0 }] })
        : detail({ state: 'built', build_hash: 'build-2' });
      return { ok: true, status: 200, json: async () => body, text: async () => JSON.stringify(body) };
    });
    const updates: ManuscriptDetail[] = [];
    const screen = await render(
      <PublicationPreview sessionId="s1" detail={detail({ state: 'draft', artifacts: [] })} onUpdated={(d) => updates.push(d)} />,
    );
    await screen.getByRole('tab', { name: /LaTeX Source/ }).click();
    await screen.getByRole('button', { name: 'Edit section' }).first().click();
    const editor = screen.getByLabelText('Edit Results');
    await editor.fill('\\section{Results} edited $E=-1.137\\,\\mathrm{Ha}$');
    await screen.getByRole('button', { name: 'Save + rebuild' }).click();
    await expect.poll(() => calls.filter((c) => c.method === 'PUT').length).toBe(1);
    const put = calls.find((c) => c.method === 'PUT');
    expect(String(put?.body)).toContain('section_overrides');
    expect(String(put?.body)).toContain('mathrm{Ha}');
    await expect.poll(() => calls.filter((c) => c.method === 'POST').length).toBe(1);
    await expect.poll(() => updates.length).toBeGreaterThan(0);
  });
});
