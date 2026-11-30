'use client';

import { useEffect, useState } from 'react';
import { API_BASE, apiFetch } from '@/lib/api';

type Capability = {
  id: string;
  name: string;
  phase: string;
  status: string;
  description: string;
};

export function ResearchEvidencePanel() {
  const [caps, setCaps] = useState<Capability[]>([]);
  const [error, setError] = useState('');

  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const res = await apiFetch(`${API_BASE}/api/research/capabilities`);
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const body = (await res.json()) as { go?: Capability[] };
        if (!cancelled) setCaps(body.go ?? []);
      } catch (e) {
        if (!cancelled) setError(e instanceof Error ? e.message : 'research capability read failed');
      }
    })();
    return () => { cancelled = true; };
  }, []);

  return (
    <section aria-labelledby="research-evidence-title" className="space-y-4">
      <header>
        <h1 id="research-evidence-title" className="text-title font-semibold text-text">Research Evidence</h1>
        <p className="text-body text-muted">
          Read-only catalogue of the PRA evidence kernel. Values are measured by the
          backend; this panel never invents a score or a model result.
        </p>
      </header>
      {error ? (
        <p role="alert" className="text-body text-danger">Research evidence unavailable: {error}</p>
      ) : (
        <div className="grid gap-2 sm:grid-cols-2" data-testid="research-capabilities">
          {caps.map((cap) => (
            <article key={cap.id} className="rounded-row border border-border bg-surface p-3">
              <div className="flex items-center justify-between gap-2">
                <span className="font-mono text-label text-text">{cap.id}</span>
                <span className="rounded-pill border border-border px-2 py-0.5 text-caption text-muted">
                  {cap.phase} · {cap.status}
                </span>
              </div>
              <h2 className="mt-1 text-label font-medium text-text">{cap.name}</h2>
              <p className="mt-1 text-caption text-muted">{cap.description}</p>
            </article>
          ))}
          {!error && caps.length === 0 && (
            <p className="text-body text-muted">No research capabilities reported.</p>
          )}
        </div>
      )}
    </section>
  );
}
