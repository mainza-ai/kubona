'use client';

import React, { useState } from 'react';
import { BookOpen, Search, ExternalLink } from 'lucide-react';
import { LiteratureRecord } from '@/types';
import { API_BASE, apiFetch, authHeaders, searchLacuna } from '@/lib/api';
import { Button } from '@/components/ui/Button';

export function LiteraturePanel({ initialQuery = '' }: { initialQuery?: string }) {
  const [query, setQuery] = useState(initialQuery);
  const [source, setSource] = useState<'openalex' | 'lacuna'>('openalex');
  const [records, setRecords] = useState<LiteratureRecord[]>([]);
  const [cached, setCached] = useState(false);
  const [searched, setSearched] = useState(false);
  const [busy, setBusy] = useState(false);
  // Honest empty: the searchLiterature wrapper collapses transport
  // failure and genuine emptiness into the same {records: [], cached:
  // false} shape, so this panel reads res.ok itself. failed=true means
  // "search unavailable — retry"; failed=false with zero records means
  // a genuine "no matches".
  const [failed, setFailed] = useState(false);
  const [failMessage, setFailMessage] = useState('');

  async function run(e?: React.FormEvent) {
    e?.preventDefault();
    if (!query.trim() || busy) return;
    setBusy(true);
    setFailed(false);
    setFailMessage('');
    try {
      if (source === 'lacuna') {
        const res = await searchLacuna(query.trim(), 'papers', 5);
        if (!res.ok) {
          setRecords([]);
          setCached(false);
          setFailed(true);
          setFailMessage(res.airGapped
            ? 'Lacuna search blocked by the sovereign air-gap.'
            : `Lacuna search unavailable: ${res.error}`);
        } else {
          setRecords(
            res.results.map((item, idx) => ({
              id: item.id || `lacuna-${idx}`,
              title: item.title || 'Untitled Lacuna record',
              authors: item.authors || item.kind || 'Lacuna Research',
              publication_year: typeof item.year === 'number' ? item.year : 0,
              citation_count: Number.NaN,
              abstract: item.summary || '',
              url: item.url || '',
            })),
          );
          setCached(false);
        }
      } else {
        const res = await apiFetch(
          `${API_BASE}/api/literature?query=${encodeURIComponent(query.trim())}&limit=5`,
          { cache: 'no-store', headers: authHeaders() }
        );
        if (!res.ok) {
          setRecords([]);
          setCached(false);
          setFailed(true);
        } else {
          const data = (await res.json()) as { records?: unknown; cached?: unknown };
          const recs = Array.isArray(data.records) ? (data.records as LiteratureRecord[]) : [];
          setRecords(recs);
          setCached(data.cached === true);
        }
      }
    } catch {
      setRecords([]);
      setCached(false);
      setFailed(true);
    } finally {
      setSearched(true);
      setBusy(false);
    }
  }

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="Literature source">
        <Button
          size="compact"
          variant={source === 'openalex' ? 'primary' : 'ghost'}
          aria-pressed={source === 'openalex'}
          onClick={() => setSource('openalex')}
        >
          OpenAlex / Bridge
        </Button>
        <Button
          size="compact"
          variant={source === 'lacuna' ? 'primary' : 'ghost'}
          aria-pressed={source === 'lacuna'}
          onClick={() => setSource('lacuna')}
        >
          Lacuna Research
        </Button>
      </div>
      <form onSubmit={run} className="flex items-center space-x-2">
        <div className="flex items-center gap-2 flex-1 px-3 py-2 rounded-row bg-field border border-border focus-within:border-info-edge">
          <Search className="w-3.5 h-3.5 text-muted" />
          <input
            type="text"
            aria-label="Search literature"
            placeholder={source === 'lacuna'
              ? 'Search Lacuna frontier papers, hypotheses & directions'
              : 'Ground this report: e.g. variational quantum eigensolver'}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            className="flex-1 bg-transparent text-label text-text placeholder:text-faint focus:outline-none"
          />
        </div>
        <button
          type="submit"
          disabled={!query.trim() || busy}
          className="px-3 py-2 rounded-row bg-accent hover:bg-lit disabled:opacity-50 text-label font-semibold text-on-accent transition"
        >
          {busy ? 'Searching…' : 'Search'}
        </button>
      </form>

      {searched && !failed && (
        <div className="text-[12px] font-mono text-muted">
          {records.length} record{records.length === 1 ? '' : 's'}
          {/* Label invariant: the bridge never fabricates records, so a
              non-empty uncached result genuinely arrived live this session;
              an ok-but-empty result is "no matches" — never "unavailable". */}
          {records.length === 0
            ? ` · no matches for "${query.trim().slice(0, 80)}"`
            : source === 'lacuna'
              ? ' · Lacuna sidecar'
              : cached
                ? ' · served from local cache'
                : ' · live fetch'}
        </div>
      )}

      {searched && failed && (
        <div role="alert" className="flex items-center justify-between gap-2 p-2.5 rounded-row bg-danger-wash border border-danger-edge text-danger-ink text-[12px]">
          <span>{failMessage || 'search unavailable — the backend did not answer. Nothing returned, nothing assumed.'}</span>
          <button
            type="button"
            onClick={() => void run()}
            disabled={busy}
            className="shrink-0 px-2.5 py-1 rounded-control-compact bg-tile hover:bg-fill-hover border border-border text-text text-[12px] font-semibold disabled:opacity-50"
          >
            Retry
          </button>
        </div>
      )}

      <div className="space-y-2">
        {records.map((r, i) => (
          <div
            key={r.id || r.title || `record-${i}`}
            className="p-3 rounded-row bg-surface border border-border space-y-1"
          >
            <div className="flex items-start justify-between gap-2">
              <span className="text-label font-semibold text-text leading-snug">{r.title || 'Untitled record'}</span>
              {r.url && (
                <a
                  href={r.url}
                  target="_blank"
                  rel="noreferrer"
                  className="shrink-0 text-info-ink hover:opacity-80"
                  aria-label={`Open ${r.title}`}
                >
                  <ExternalLink className="w-3.5 h-3.5" />
                </a>
              )}
            </div>
            <div className="text-[12px] font-mono text-muted flex items-center gap-2">
              <BookOpen className="w-3 h-3" />
              <span className="truncate">{r.authors}</span>
              {r.publication_year > 0 && <span>· {r.publication_year}</span>}
              <span>· {typeof r.citation_count === 'number' && Number.isFinite(r.citation_count) ? r.citation_count : '—'} citations</span>
            </div>
            {r.abstract && (
              <p className="text-[12px] text-muted leading-relaxed">{r.abstract}</p>
            )}
          </div>
        ))}
      </div>
    </div>
  );
}
