'use client';

import React, { useEffect, useState } from 'react';
import { BookOpen, Search, ExternalLink, Copy, Check, BookmarkPlus, Bookmark, Trash2 } from 'lucide-react';
import { LiteratureRecord } from '@/types';
import {
  API_BASE,
  apiFetch,
  authHeaders,
  deleteSessionBibliographyEntry,
  fetchManuscript,
  fetchManuscripts,
  fetchSessionBibliography,
  replaceManuscriptCitations,
  saveSessionBibliographyEntry,
  importSessionBibliographyBibtex,
  searchLacuna,
  type BibliographyEntry,
} from '@/lib/api';
import { Button } from '@/components/ui/Button';
import { Field, Select, TextArea } from '@/components/ui/Forms';

type LitSource = 'all' | 'arxiv' | 'openalex' | 'lacuna';
type LitSort = 'relevance' | 'citations' | 'year';

function extractDoi(record: LiteratureRecord): string {
  const candidates = [record.id, record.url].filter(Boolean);
  for (const c of candidates) {
    const m = String(c).match(/10\.\d{4,9}\/[-._;()/:A-Za-z0-9]+/i);
    if (m) return m[0];
  }
  return '';
}

function formatBibtexAuthors(raw: string): string {
  const clean = raw
    .replace(/[\u2009\u200a\u202f\u00a0]/g, ' ')
    .replace(/[\u2018\u2019]/g, "'")
    .replace(/[{}]/g, '')
    .trim();
  if (!clean) return 'Unknown';
  if (clean.includes(';')) {
    return clean.split(';').map((s) => s.trim()).filter(Boolean).join(' and ');
  }
  if (!/\band\b/i.test(clean) && clean.includes(',')) {
    const parts = clean.split(',').map((s) => s.trim()).filter(Boolean);
    if (parts.length > 2 || (parts.length === 2 && (parts[0].includes(' ') || parts[1].includes(' ')))) {
      return parts.join(' and ');
    }
  }
  return clean;
}

function sanitizeBibKey(raw: string): string {
  const trimmed = raw
    .replace(/^https?:\/\/(?:dx\.)?doi\.org\//i, '')
    .replace(/^https?:\/\/arxiv\.org\/abs\//i, 'arxiv_')
    .trim();
  return trimmed.replace(/[^A-Za-z0-9_-]+/g, '_').replace(/_+/g, '_').replace(/^_|_$/g, '') || 'entry';
}

function sanitizeBibVal(raw: string): string {
  return raw
    .replace(/[\u2009\u200a\u202f\u00a0]/g, ' ')
    .replace(/[\u2018\u2019]/g, "'")
    .replace(/[\u201c\u201d]/g, '"')
    .replace(/[{}]/g, '')
    .trim();
}

function buildBibtex(record: LiteratureRecord): string {
  const firstAuthor = (record.authors || 'unknown').split(',')[0]?.trim().split(/\s+/).pop() || 'ref';
  const year = record.publication_year > 0 ? String(record.publication_year) : 'nd';
  const slug = (record.title || 'work').toLowerCase().replace(/[^a-z0-9]+/g, '').slice(0, 14) || 'work';
  const key = `${firstAuthor.toLowerCase().replace(/[^a-z0-9]/g, '')}${year}${slug}`;
  const doi = extractDoi(record);
  const lines = [
    `@article{${key},`,
    `  author = {${record.authors || 'Unknown'}},`,
    `  title = {{${record.title || 'Untitled'}}},`,
    `  year = {${record.publication_year > 0 ? record.publication_year : 'n.d.'}},`,
  ];
  if (doi) lines.push(`  doi = {${doi}},`);
  if (record.url) lines.push(`  url = {${record.url}},`);
  lines.push('}');
  return lines.join('\n');
}

export function LiteraturePanel({
  initialQuery = '',
  sessionId = null,
}: {
  initialQuery?: string;
  sessionId?: string | null;
}) {
  const [query, setQuery] = useState(initialQuery);
  const [source, setSource] = useState<LitSource>('all');
  const [offlineStatus, setOfflineStatus] = useState<Record<string, unknown> | null>(null);
  const [sortBy, setSortBy] = useState<LitSort>('relevance');
  const [yearFrom, setYearFrom] = useState('');
  const [yearTo, setYearTo] = useState('');
  const [records, setRecords] = useState<LiteratureRecord[]>([]);
  const [total, setTotal] = useState<number | null>(null);
  const [offset, setOffset] = useState(0);
  const [cached, setCached] = useState(false);
  const [searched, setSearched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [expandedIds, setExpandedIds] = useState<Record<string, boolean>>({});
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [savingId, setSavingId] = useState<string | null>(null);
  const [saveNotice, setSaveNotice] = useState<string | null>(null);
  const [savedBib, setSavedBib] = useState<BibliographyEntry[]>([]);
  const [bibBusyId, setBibBusyId] = useState<string | null>(null);
  // F-04: explicit target draft + BibTeX import/export.
  const [drafts, setDrafts] = useState<Array<{ id: string; title?: string }>>([]);
  const [targetDraftId, setTargetDraftId] = useState('');
  const [importOpen, setImportOpen] = useState(false);
  const [importBib, setImportBib] = useState('');
  const [bibImporting, setBibImporting] = useState(false);

  useEffect(() => {
    let live = true;
    void apiFetch(`${API_BASE}/api/literature/map/status`, { headers: authHeaders() })
      .then(async (res) => {
        if (!res.ok) return null;
        const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
        return body;
      })
      .then((body) => { if (live && body) setOfflineStatus(body); })
      .catch(() => { if (live) setOfflineStatus(null); });
    return () => { live = false; };
  }, []);

  useEffect(() => {
    let live = true;
    if (!sessionId) {
      queueMicrotask(() => { if (live) setSavedBib([]); });
      return () => { live = false; };
    }
    void fetchSessionBibliography(sessionId).then((res) => {
      if (live && res.ok) setSavedBib(res.entries);
    });
    return () => { live = false; };
  }, [sessionId]);

  const [draftSessionId, setDraftSessionId] = useState(sessionId);
  if ((sessionId ?? '') !== (draftSessionId ?? '')) {
    setDraftSessionId(sessionId);
    setDrafts([]);
    setTargetDraftId('');
  }
  useEffect(() => {
    if (!sessionId) return;
    let live = true;
    void fetchManuscripts(sessionId).then((res) => {
      if (!live || !res.ok) return;
      const editable = res.data.manuscripts
        .filter((m) => m.state === 'draft')
        .map((m) => ({ id: m.id, title: m.title }));
      setDrafts(editable);
      setTargetDraftId((prev) => prev || editable[0]?.id || '');
    });
    return () => { live = false; };
  }, [sessionId]);

  async function handleSaveToBibliography(r: LiteratureRecord) {
    if (!sessionId) return;
    const key = r.id || r.title;
    setBibBusyId(key);
    setSaveNotice(null);
    try {
      const doi = extractDoi(r);
      const res = await saveSessionBibliographyEntry(sessionId, {
        id: key,
        title: r.title,
        authors: r.authors,
        ...(r.publication_year > 0 ? { publication_year: r.publication_year, year: String(r.publication_year) } : {}),
        ...(doi ? { doi } : {}),
        ...(r.url ? { url: r.url } : {}),
        ...(r.abstract ? { abstract: r.abstract.slice(0, 600) } : {}),
        source,
      });
      if (!res.ok) {
        setSaveNotice(`Unable to save bibliography entry: ${res.error}`);
      } else {
        setSavedBib((prev) => [res.entry, ...prev.filter((e) => e.id !== res.entry.id)]);
        setSaveNotice(`Saved "${r.title.slice(0, 48)}" to campaign bibliography.`);
      }
    } finally {
      setBibBusyId(null);
    }
  }

  async function handleRemoveBibliography(entryId: string) {
    if (!sessionId) return;
    setBibBusyId(entryId);
    try {
      const res = await deleteSessionBibliographyEntry(sessionId, entryId);
      if (res.ok) {
        setSavedBib((prev) => prev.filter((e) => e.id !== entryId));
        setSaveNotice('Removed entry from campaign bibliography.');
      } else {
        setSaveNotice(`Unable to remove entry: ${res.error}`);
      }
    } finally {
      setBibBusyId(null);
    }
  }
  // Honest empty: the searchLiterature wrapper collapses transport
  // failure and genuine emptiness into the same {records: [], cached:
  // false} shape, so this panel reads res.ok itself. failed=true means
  // "search unavailable — retry"; failed=false with zero records means
  // a genuine "no matches".
  const [failed, setFailed] = useState(false);
  const [failMessage, setFailMessage] = useState('');

  async function run(e?: React.FormEvent, nextOffset = 0, append = false) {
    e?.preventDefault();
    if (!query.trim() || busy) return;
    setBusy(true);
    setFailed(false);
    setFailMessage('');
    setSaveNotice(null);
    try {
      if (source === 'lacuna') {
        const res = await searchLacuna(query.trim(), 'papers', 8);
        if (!res.ok) {
          setRecords([]);
          setTotal(null);
          setCached(false);
          setFailed(true);
          setFailMessage(res.airGapped
            ? 'Lacuna search blocked by the sovereign air-gap.'
            : `Lacuna search unavailable: ${res.error}`);
        } else {
          const mapped = res.results.map((item, idx) => ({
            id: item.id || `lacuna-${idx}`,
            title: item.title || 'Untitled Lacuna record',
            authors: item.authors || item.kind || 'Lacuna Research',
            publication_year: typeof item.year === 'number' ? item.year : 0,
            citation_count: Number.NaN,
            abstract: item.summary || '',
            url: item.url || '',
          }));
          setRecords(mapped);
          setTotal(mapped.length);
          setOffset(0);
          setCached(false);
        }
      } else {
        const params = new URLSearchParams({
          query: query.trim(),
          limit: '6',
          offset: String(nextOffset),
          source,
          sort: sortBy,
        });
        if (yearFrom.trim()) params.set('year_from', yearFrom.trim());
        if (yearTo.trim()) params.set('year_to', yearTo.trim());
        const res = await apiFetch(
          `${API_BASE}/api/literature?${params.toString()}`,
          { cache: 'no-store', headers: authHeaders() },
        );
        if (!res.ok) {
          if (!append) setRecords([]);
          setCached(false);
          setFailed(true);
        } else {
          const data = (await res.json()) as { records?: unknown; cached?: unknown; total?: unknown };
          const recs = Array.isArray(data.records) ? (data.records as LiteratureRecord[]) : [];
          setRecords((prev) => (append ? [...prev, ...recs] : recs));
          setTotal(typeof data.total === 'number' ? data.total : (append ? records.length + recs.length : recs.length));
          setOffset(nextOffset);
          setCached(data.cached === true);
        }
      }
    } catch {
      if (!append) setRecords([]);
      setCached(false);
      setFailed(true);
    } finally {
      setSearched(true);
      setBusy(false);
    }
  }

  async function handleCopyBibtex(r: LiteratureRecord) {
    const bib = buildBibtex(r);
    try {
      await navigator.clipboard.writeText(bib);
      setCopiedId(r.id || r.title);
      setSaveNotice(`Copied BibTeX entry for "${r.title.slice(0, 48)}" to clipboard.`);
      setTimeout(() => setCopiedId(null), 1800);
    } catch {
      setSaveNotice(`BibTeX ready (clipboard blocked): ${bib.split('\n')[0]}`);
    }
  }

  async function handleCiteInDraft(r: LiteratureRecord) {
    if (!sessionId) return;
    const key = r.id || r.title;
    setSavingId(key);
    setSaveNotice(null);
    try {
      const listed = await fetchManuscripts(sessionId);
      if (!listed.ok) {
        setSaveNotice(`Unable to load manuscripts: ${listed.error}`);
        return;
      }
      const draft = listed.data.manuscripts.find((m) => m.id === targetDraftId) ?? listed.data.manuscripts.find((m) => m.state === 'draft');
      if (!draft) {
        setSaveNotice('Create an editable manuscript draft in Publication first to attach citations.');
        return;
      }
      const detail = await fetchManuscript(sessionId, draft.id);
      if (!detail.ok) {
        setSaveNotice(`Unable to load draft ${draft.id}: ${detail.error}`);
        return;
      }
      const existing = detail.data.manuscript.citations.map((c) => ({
        key: c.key,
        title: c.title,
        authors: c.authors,
        year: c.year,
        doi: c.doi,
        ...(c.claim_id ? { claim_id: c.claim_id } : {}),
        ...(c.source_id ? { source_id: c.source_id } : {}),
      }));
      if (existing.some((c) => c.key === key || c.source_id === r.id)) {
        setSaveNotice(`Already cited in draft "${draft.title}".`);
        return;
      }
      const doi = extractDoi(r);
      const next = [
        ...existing,
        {
          key,
          title: r.title,
          authors: r.authors,
          year: r.publication_year > 0 ? String(r.publication_year) : '',
          ...(doi ? { doi } : {}),
          source_id: r.id,
        },
      ];
      const saved = await replaceManuscriptCitations(sessionId, draft.id, next as never);
      if (!saved.ok) {
        setSaveNotice(`Failed to attach citation: ${saved.error}`);
      } else {
        setSaveNotice(`Attached "${r.title.slice(0, 48)}" to draft "${draft.title}".`);
      }
    } finally {
      setSavingId(null);
    }
  }

  const canLoadMore = source !== 'lacuna' && total !== null && records.length < total;

  return (
    <div className="space-y-3">
      {offlineStatus?.offline_mode === true && (
        <div role="status" data-testid="literature-offline-provenance" className="rounded-row border border-info-edge bg-info-wash px-2.5 py-1.5 text-caption text-info-ink">
          Offline literature mode active · no outbound network calls ·
          {' '}fixture {offlineStatus.fixture_configured === true ? 'configured' : 'not configured'} ·
          {' '}SQLite TTL cache {offlineStatus.cache_available === true ? 'available' : 'empty'}
          {typeof offlineStatus.cache_path === 'string' && offlineStatus.cache_path ? ` (${offlineStatus.cache_path})` : ''}
        </div>
      )}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="Literature source">
          {([
            ['all', 'All (arXiv + OpenAlex)'],
            ['arxiv', 'arXiv'],
            ['openalex', 'OpenAlex'],
            ['lacuna', 'Lacuna Research'],
          ] as const).map(([val, label]) => (
            <Button
              key={val}
              size="compact"
              variant={source === val ? 'primary' : 'ghost'}
              aria-pressed={source === val}
              onClick={() => setSource(val)}
            >
              {label}
            </Button>
          ))}
        </div>
        {source !== 'lacuna' && (
          <div className="flex flex-wrap items-center gap-1.5 text-caption">
            <Field
              label="Year from"
              hideLabel
              type="number"
              placeholder="From yr"
              value={yearFrom}
              onChange={(e) => setYearFrom(e.target.value)}
              className="w-24"
            />
            <Field
              label="Year to"
              hideLabel
              type="number"
              placeholder="To yr"
              value={yearTo}
              onChange={(e) => setYearTo(e.target.value)}
              className="w-24"
            />
            <Select
              label="Sort literature"
              hideLabel
              value={sortBy}
              onChange={(e) => setSortBy(e.target.value as LitSort)}
              options={[
                { value: 'relevance', label: 'Sort: Relevance' },
                { value: 'citations', label: 'Sort: Most cited' },
                { value: 'year', label: 'Sort: Newest' },
              ]}
            />
          </div>
        )}
      </div>
      <form onSubmit={(e) => void run(e, 0, false)} className="flex items-center space-x-2">
        <div className="flex items-center gap-2 flex-1">
          <Search className="w-3.5 h-3.5 text-muted shrink-0" />
          <Field
            label="Search literature"
            hideLabel
            type="text"
            placeholder={source === 'lacuna'
              ? 'Search Lacuna frontier papers, hypotheses & directions'
              : 'Ground this report: e.g. variational quantum eigensolver or 10.1038/...'}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            className="flex-1"
          />
        </div>
        <Button
          type="submit"
          variant="primary"
          disabled={!query.trim() || busy}
        >
          {busy ? 'Searching…' : 'Search'}
        </Button>
      </form>

      {saveNotice && (
        <div role="status" className="text-[12px] text-info-ink bg-info-wash border border-info-edge rounded-row px-2.5 py-1.5">
          {saveNotice}
        </div>
      )}

      {searched && !failed && (
        <div className="text-[12px] font-mono text-muted">
          {records.length}{total !== null && total > records.length ? ` of ${total}` : ''} record{records.length === 1 ? '' : 's'}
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
          <Button
            size="compact"
            onClick={() => void run(undefined, 0, false)}
            disabled={busy}
            className="shrink-0"
          >
            Retry
          </Button>
        </div>
      )}

      <div className="space-y-2">
        {records.map((r, i) => {
          const recKey = r.id || r.title || `record-${i}`;
          const expanded = Boolean(expandedIds[recKey]);
          const isLong = Boolean(r.abstract && r.abstract.length > 280);
          const displayedAbstract = isLong && !expanded ? `${r.abstract.slice(0, 280)}…` : r.abstract;
          const doi = extractDoi(r);
          return (
            <div
              key={recKey}
              className="p-3 rounded-row bg-surface border border-border space-y-1.5"
            >
              <div className="flex items-start justify-between gap-2">
                <span className="text-label font-semibold text-text leading-snug">{r.title || 'Untitled record'}</span>
                <div className="flex items-center gap-1.5 shrink-0">
                  <Button
                    size="compact"
                    variant="ghost"
                    onClick={() => void handleCopyBibtex(r)}
                    title="Copy BibTeX entry"
                  >
                    {copiedId === recKey ? <Check className="w-3 h-3 text-success-ink" /> : <Copy className="w-3 h-3" />}
                    <span>{copiedId === recKey ? 'Copied' : 'BibTeX'}</span>
                  </Button>
                  {sessionId && (
                    <>
                      <Button
                        size="compact"
                        variant="ghost"
                        disabled={bibBusyId === recKey}
                        onClick={() => void handleSaveToBibliography(r)}
                        title="Save to persisted campaign bibliography"
                      >
                        <Bookmark className="w-3 h-3" />
                        <span>{bibBusyId === recKey ? 'Saving…' : savedBib.some((b) => b.id === recKey) ? 'Saved' : 'Save'}</span>
                      </Button>
                      <Button
                        size="compact"
                        variant="ghost"
                        disabled={savingId === recKey}
                        onClick={() => void handleCiteInDraft(r)}
                        title="Attach citation to the active draft manuscript"
                      >
                        <BookmarkPlus className="w-3 h-3" />
                        <span>{savingId === recKey ? 'Saving…' : 'Cite'}</span>
                      </Button>
                    </>
                  )}
                  {r.url && (
                    <a
                      href={r.url}
                      target="_blank"
                      rel="noreferrer"
                      className="text-info-ink hover:opacity-80"
                      aria-label={`Open ${r.title}`}
                    >
                      <ExternalLink className="w-3.5 h-3.5" />
                    </a>
                  )}
                </div>
              </div>
              <div className="text-[12px] font-mono text-muted flex flex-wrap items-center gap-2">
                <BookOpen className="w-3 h-3" />
                <span className="truncate max-w-[320px]">{r.authors}</span>
                {r.publication_year > 0 && <span>· {r.publication_year}</span>}
                <span>· {typeof r.citation_count === 'number' && Number.isFinite(r.citation_count) ? r.citation_count : '—'} citations</span>
                {doi && <span className="text-faint">· DOI {doi}</span>}
              </div>
              {displayedAbstract && (
                <div className="space-y-1">
                  <p className="text-[12px] text-muted leading-relaxed">{displayedAbstract}</p>
                  {isLong && (
                    <Button
                      size="compact"
                      variant="ghost"
                      onClick={() => setExpandedIds((prev) => ({ ...prev, [recKey]: !prev[recKey] }))}
                    >
                      {expanded ? 'Collapse abstract' : 'Show full abstract'}
                    </Button>
                  )}
                </div>
              )}
            </div>
          );
        })}
      </div>

      {canLoadMore && (
        <div className="flex justify-center pt-1">
          <Button
            size="compact"
            variant="secondary"
            pending={busy}
            onClick={() => void run(undefined, offset + 6, true)}
          >
            Load more results
          </Button>
        </div>
      )}

      {sessionId && (
        <div className="rounded-row border border-border bg-card p-2.5 space-y-2" data-testid="bibliography-tools">
          <div className="flex flex-wrap items-center gap-2 text-[12px]">
            <label htmlFor="lit-target-draft" className="text-muted">Target draft</label>
            <Select
              label="Target draft"
              hideLabel
              value={targetDraftId}
              onChange={(e) => setTargetDraftId(e.target.value)}
              options={[{ value: '', label: 'First editable draft' }, ...drafts.map((d) => ({ value: d.id, label: d.title || d.id.slice(0, 8) }))]}
            />
            <Button size="compact" variant="ghost" onClick={() => setImportOpen((v) => !v)}>
              Import .bib
            </Button>
            <Button
              size="compact"
              variant="ghost"
              onClick={() => {
                const bib = savedBib.map((e) => {
                  const key = sanitizeBibKey(e.id || e.doi || 'entry');
                  const fields = [`  title = {${sanitizeBibVal(e.title)}},`];
                  if (e.authors) fields.push(`  author = {${formatBibtexAuthors(e.authors)}},`);
                  if (e.year) fields.push(`  year = {${sanitizeBibVal(e.year)}},`);
                  if (e.doi) fields.push(`  doi = {${sanitizeBibVal(e.doi)}},`);
                  if (e.url) fields.push(`  url = {${sanitizeBibVal(e.url)}},`);
                  return `@article{${key},\n${fields.join('\n')}\n}`;
                }).join('\n\n');
                const blob = new Blob([bib], { type: 'application/x-bibtex' });
                const url = URL.createObjectURL(blob);
                const link = document.createElement('a');
                link.href = url;
                link.download = `kubona-references-${sessionId.slice(0, 8)}.bib`;
                link.click();
                setTimeout(() => URL.revokeObjectURL(url), 1000);
              }}
              disabled={savedBib.length === 0}
            >
              Export .bib
            </Button>
          </div>
          {importOpen && (
            <div className="space-y-1.5">
              <TextArea
                label="BibTeX to import"
                value={importBib}
                onChange={(e) => setImportBib(e.target.value)}
                rows={4}
                placeholder="@article{key, title={...}, doi={...}}"
              />
              <div className="flex gap-1.5">
                <Button
                  size="compact"
                  variant="primary"
                  pending={bibImporting}
                  onClick={() => {
                    if (!importBib.trim()) return;
                    setBibImporting(true);
                    void importSessionBibliographyBibtex(sessionId, importBib).then((res) => {
                      setBibImporting(false);
                      if (!res.ok) {
                        setSaveNotice(`BibTeX import refused: ${res.error}`);
                        return;
                      }
                      setSavedBib(res.entries);
                      setSaveNotice(`Imported ${res.imported} bibliography entr${res.imported === 1 ? 'y' : 'ies'}.`);
                      setImportBib('');
                      setImportOpen(false);
                    });
                  }}
                >
                  Import
                </Button>
                <Button size="compact" variant="ghost" onClick={() => setImportOpen(false)}>Cancel</Button>
              </div>
            </div>
          )}
        </div>
      )}

      {sessionId && savedBib.length > 0 && (
        <details className="rounded-row border border-border bg-card p-2.5 space-y-2" data-testid="saved-bibliography">
          <summary className="cursor-pointer text-[12px] font-semibold text-text">
            Saved Campaign Bibliography ({savedBib.length})
          </summary>
          <div className="space-y-1.5 pt-1">
            {savedBib.map((entry) => {
              const asRecord: LiteratureRecord = {
                id: entry.id,
                title: entry.title,
                authors: entry.authors || '',
                publication_year: Number(entry.year) || 0,
                citation_count: Number.NaN,
                abstract: entry.abstract || '',
                url: entry.url || '',
              };
              return (
                <div key={entry.id} className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-border bg-surface px-2.5 py-1.5 text-caption">
                  <div className="min-w-0 flex-1">
                    <div className="font-semibold text-text truncate">{entry.title}</div>
                    <div className="font-mono text-muted truncate">
                      {entry.authors || 'Unknown'}{entry.year ? ` · ${entry.year}` : ''}{entry.doi ? ` · DOI ${entry.doi}` : ''}
                    </div>
                  </div>
                  <div className="flex items-center gap-1 shrink-0">
                    <Button size="compact" variant="ghost" onClick={() => void handleCopyBibtex(asRecord)}>
                      BibTeX
                    </Button>
                    <Button size="compact" variant="ghost" disabled={savingId === entry.id} onClick={() => void handleCiteInDraft(asRecord)}>
                      Cite
                    </Button>
                    <Button
                      size="compact"
                      variant="ghost"
                      danger
                      disabled={bibBusyId === entry.id}
                      onClick={() => void handleRemoveBibliography(entry.id)}
                      aria-label={`Remove ${entry.title} from bibliography`}
                    >
                      <Trash2 className="w-3 h-3" />
                    </Button>
                  </div>
                </div>
              );
            })}
          </div>
        </details>
      )}
    </div>
  );
}
