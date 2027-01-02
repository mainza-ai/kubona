'use client';

import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Button } from '@/components/ui/Button';
import { TextArea } from '@/components/ui/Forms';
import { Badge } from '@/components/ui/Badge';
import {
  downloadManuscriptArtifact,
  fetchManuscriptArtifactBlob,
  type ManuscriptDetail,
} from '@/domain/publication';
import { PdfCanvasPreview } from './PdfCanvasPreview';
import { buildManuscript, updateManuscriptDraft } from '@/domain/publication';
import { MathText } from '@/components/common/MathText';

const LazyBloodDiffViewer = React.lazy(() => import('@/components/chromosphere/BloodDiffViewer'));

interface PublicationPreviewProps {
  sessionId: string;
  detail: ManuscriptDetail;
  onUpdated?: (detail: ManuscriptDetail) => void;
}

type PreviewTab = 'reader' | 'pdf' | 'figures' | 'sections' | 'diff';

export function PublicationPreview({ sessionId, detail, onUpdated }: PublicationPreviewProps) {
  const { manuscript } = detail;
  const hasHtml = manuscript.artifacts.some((a) => a.name === 'paper.html');
  const hasPdf = manuscript.artifacts.some((a) => a.name === 'main.pdf');
  const hasEpub = manuscript.artifacts.some((a) => a.name === 'paper.epub');
  const hasBuildLog = manuscript.artifacts.some((a) => a.name === 'build.log');
  const figureArtifacts = useMemo(
    () =>
      manuscript.artifacts.filter(
        (a) => a.name.startsWith('figures/') && /\.(png|svg|jpg|jpeg)$/i.test(a.name),
      ),
    [manuscript.artifacts],
  );

  const [tab, setTab] = useState<PreviewTab>('reader');
  const [readerHtml, setReaderHtml] = useState<string | null>(null);
  const [readerError, setReaderError] = useState<string | null>(null);
  const [readerLoading, setReaderLoading] = useState(false);
  const [buildLogOpen, setBuildLogOpen] = useState(false);
  const [buildLog, setBuildLog] = useState<string | null>(null);
  const [buildLogError, setBuildLogError] = useState<string | null>(null);
  const [buildLogLoading, setBuildLogLoading] = useState(false);
  // F-02: draft sections are editable and rebuildable from the preview.
  const [editingSection, setEditingSection] = useState<string | null>(null);
  const [sectionDraft, setSectionDraft] = useState('');
  const [sectionBusy, setSectionBusy] = useState(false);
  const [sectionStatus, setSectionStatus] = useState<string | null>(null);

  const [figureUrls, setFigureUrls] = useState<Record<string, string>>({});
  const [figureErrors, setFigureErrors] = useState<Record<string, string>>({});
  const [figuresLoading, setFiguresLoading] = useState(false);
  const [expandedFigure, setExpandedFigure] = useState<string | null>(null);
  const [revPair, setRevPair] = useState<{ hasPrevious: boolean; previous: string; current: string; tag: string } | null>(null);

  // Track latest Blob URLs in refs so unmount cleanup revokes current URLs
  // rather than a stale initial closure.
  const figureUrlsRef = useRef<Record<string, string>>({});
  useEffect(() => {
    figureUrlsRef.current = figureUrls;
  }, [figureUrls]);

  // Reset preview cache when switching manuscripts or build hash changes
  useEffect(() => {
    const timer = setTimeout(() => {
      setReaderHtml(null);
      setReaderError(null);
      setBuildLogOpen(false);
      setBuildLog(null);
      setBuildLogError(null);
      setFigureErrors({});
      setExpandedFigure(null);
      setFigureUrls((prev) => {
        Object.values(prev).forEach((u) => URL.revokeObjectURL(u));
        return {};
      });
    }, 0);
    return () => clearTimeout(timer);
  }, [manuscript.id, manuscript.build_hash]);

  // Load real persisted manuscript revision pair when user opens Blood Diff (`PROD-10`)
  useEffect(() => {
    if (tab !== 'diff') return;
    let cancelled = false;
    void fetch(`/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(manuscript.id)}/revisions`)
      .then((r) => (r.ok ? r.json() : null))
      .then((data: { has_previous?: boolean; previous_latex?: string; current_latex?: string; tag?: string } | null) => {
        if (cancelled || !data) return;
        setRevPair({
          hasPrevious: Boolean(data.has_previous),
          previous: data.previous_latex ?? '',
          current: data.current_latex ?? '',
          tag: data.tag ?? 'latest',
        });
      })
      .catch(() => {
        if (!cancelled) setRevPair(null);
      });
    return () => {
      cancelled = true;
    };
  }, [tab, sessionId, manuscript.id, manuscript.build_hash]);

  // Load companion paper.html automatically ONLY when the built artifact exists
  useEffect(() => {
    if (tab !== 'reader' || !hasHtml || readerHtml !== null) return;
    let cancelled = false;
    const timer = setTimeout(() => {
      setReaderLoading(true);
      setReaderError(null);
      void fetchManuscriptArtifactBlob(sessionId, manuscript.id, 'paper.html').then(async (res) => {
        if (cancelled) return;
        if (!res.ok) {
          setReaderError(res.error);
        } else {
          setReaderHtml(await res.blob.text());
        }
        setReaderLoading(false);
      });
    }, 0);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [tab, hasHtml, readerHtml, sessionId, manuscript.id, manuscript.build_hash]);

  // Load figure PNG Blob URLs lazily when user opens the Figures tab.
  // Skip artifacts already loaded OR recorded in figureErrors so a transient
  // failure never causes an infinite re-fetch loop; the user can retry explicitly.
  useEffect(() => {
    if (tab !== 'figures' || figureArtifacts.length === 0) return;
    const missing = figureArtifacts.filter((f) => !figureUrls[f.name] && !figureErrors[f.name]);
    if (missing.length === 0) return;
    let cancelled = false;
    const timer = setTimeout(() => {
      setFiguresLoading(true);
      void Promise.all(
        missing.map(async (f) => {
          const res = await fetchManuscriptArtifactBlob(sessionId, manuscript.id, f.name);
          return res.ok
            ? ({ name: f.name, url: URL.createObjectURL(res.blob) } as const)
            : ({ name: f.name, error: res.error || 'figure unavailable' } as const);
        }),
      ).then((results) => {
        if (cancelled) {
          results.forEach((r) => { if ('url' in r && r.url) URL.revokeObjectURL(r.url); });
          return;
        }
        const nextUrls: Record<string, string> = {};
        const nextErrors: Record<string, string> = {};
        for (const r of results) {
          if ('url' in r && r.url) nextUrls[r.name] = r.url;
          else if ('error' in r && typeof r.error === 'string') nextErrors[r.name] = r.error;
        }
        if (Object.keys(nextUrls).length > 0) {
          setFigureUrls((prev) => ({ ...prev, ...nextUrls }));
        }
        if (Object.keys(nextErrors).length > 0) {
          setFigureErrors((prev) => ({ ...prev, ...nextErrors }));
        }
        setFiguresLoading(false);
      });
    }, 0);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [tab, figureArtifacts, figureUrls, figureErrors, sessionId, manuscript.id]);

  // Revoke latest object URLs on unmount
  useEffect(() => {
    return () => {
      Object.values(figureUrlsRef.current).forEach((u) => URL.revokeObjectURL(u));
    };
  }, []);

  const toggleBuildLog = async () => {
    if (buildLogOpen) {
      setBuildLogOpen(false);
      return;
    }
    setBuildLogOpen(true);
    if (buildLog !== null) return;
    setBuildLogLoading(true);
    setBuildLogError(null);
    const res = await fetchManuscriptArtifactBlob(sessionId, manuscript.id, 'build.log');
    if (!res.ok) setBuildLogError(res.error);
    else setBuildLog(await res.blob.text());
    setBuildLogLoading(false);
  };

  // Download the self-contained HTML5 manuscript as a file rather than opening
  // an unsandboxed same-origin blob: tab (P0-11 XSS containment).
  const downloadPrintableHtml = () => {
    if (!readerHtml) return;
    const blob = new Blob([readerHtml], { type: 'text/html;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `${manuscript.id || 'manuscript'}-paper.html`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 10_000);
  };

  return (
    <div className="rounded-card border border-border bg-surface overflow-hidden">
      <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 border-b border-border bg-fill">
        <div className="flex flex-wrap items-center gap-1" role="tablist" aria-label="Publication viewer">
          <Button
            size="compact"
            variant={tab === 'reader' ? 'primary' : 'ghost'}
            role="tab"
            aria-selected={tab === 'reader'}
            onClick={() => setTab('reader')}
          >
            {hasHtml ? 'HTML5 Reader' : 'Draft Reader'}
          </Button>
          <Button
            size="compact"
            variant={tab === 'pdf' ? 'primary' : 'ghost'}
            role="tab"
            aria-selected={tab === 'pdf'}
            onClick={() => setTab('pdf')}
          >
            PDF Preview {hasPdf ? '· Ready' : ''}
          </Button>
          <Button
            size="compact"
            variant={tab === 'figures' ? 'primary' : 'ghost'}
            role="tab"
            aria-selected={tab === 'figures'}
            onClick={() => setTab('figures')}
          >
            Figures ({figureArtifacts.length})
          </Button>
          <Button
            size="compact"
            variant={tab === 'sections' ? 'primary' : 'ghost'}
            role="tab"
            aria-selected={tab === 'sections'}
            onClick={() => setTab('sections')}
          >
            LaTeX Source ({manuscript.sections.length})
          </Button>
          <Button
            size="compact"
            variant={tab === 'diff' ? 'primary' : 'ghost'}
            role="tab"
            aria-selected={tab === 'diff'}
            onClick={() => setTab('diff')}
          >
            Blood Diff
          </Button>
        </div>
        <div className="flex items-center gap-1.5">
          {tab === 'reader' && readerHtml && (
            <Button size="compact" variant="ghost" onClick={downloadPrintableHtml}>
              Download HTML5
            </Button>
          )}
          {hasEpub && (
            <Button
              size="compact"
              variant="ghost"
              onClick={() => void downloadManuscriptArtifact(sessionId, manuscript.id, 'paper.epub')}
            >
              Download EPUB 3
            </Button>
          )}
          {hasBuildLog && (
            <Button size="compact" variant="ghost" aria-expanded={buildLogOpen} onClick={() => void toggleBuildLog()}>
              {buildLogOpen ? 'Hide build log' : 'Build log'}
            </Button>
          )}
          {hasPdf && (
            <Button
              size="compact"
              variant="secondary"
              onClick={() => void downloadManuscriptArtifact(sessionId, manuscript.id, 'main.pdf')}
            >
              Download PDF
            </Button>
          )}
        </div>
      </div>

      <div className="p-3">
        {tab === 'reader' && (
          <div className="space-y-3">
            {hasHtml ? (
              <>
                {readerLoading && (
                  <p className="text-label text-muted py-8 text-center">Loading typeset HTML5 manuscript reader…</p>
                )}
                {readerError && (
                  <p role="alert" className="text-label text-danger">{readerError}</p>
                )}
                {readerHtml && (
                  <iframe
                    title="Publication HTML5 Reader"
                    sandbox="allow-popups allow-popups-to-escape-sandbox"
                    srcDoc={readerHtml}
                    className="w-full h-[540px] rounded-control border border-border bg-page [color-scheme:inherit]"
                  />
                )}
              </>
            ) : (
              <div className="space-y-3 rounded-control border border-border bg-page p-4 font-editorial">
                <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
                  <div>
                    <h5 className="text-subtitle font-semibold text-text">{manuscript.title}</h5>
                    {manuscript.subtitle && (
                      <p className="text-label text-muted mt-0.5">{manuscript.subtitle}</p>
                    )}
                    {manuscript.authors && manuscript.authors.length > 0 && (
                      <p className="text-caption text-muted mt-1">{manuscript.authors.join(' · ')}</p>
                    )}
                  </div>
                  <Badge tone="info">Not yet compiled — click Build PDF</Badge>
                </div>
                <div>
                  <h6 className="text-caption font-semibold uppercase tracking-wide text-muted">Abstract</h6>
                  <div className="text-label text-text leading-relaxed mt-1 whitespace-pre-line">
                    <MathText text={manuscript.abstract} block />
                  </div>
                </div>
                <div className="space-y-1.5 pt-2 border-t border-border">
                  <h6 className="text-caption font-semibold uppercase tracking-wide text-muted">
                    Sections ({manuscript.sections.length})
                  </h6>
                  <ol className="space-y-2 text-label">
                    {manuscript.sections.map((sec, i) => (
                      <li key={sec.slug} className="rounded-control border border-border bg-page px-2.5 py-2">
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-text font-medium">{i + 1}. {sec.title}</span>
                          <span className="text-caption font-mono text-muted">{sec.slug}</span>
                        </div>
                        <div className="mt-1 text-caption text-label-secondary whitespace-pre-wrap">
                          <MathText text={sec.latex} block />
                        </div>
                      </li>
                    ))}
                  </ol>
                </div>
              </div>
            )}
          </div>
        )}

        {tab === 'pdf' && (
          <div className="min-w-0 max-w-full overflow-hidden">
            {!hasPdf ? (
              <p className="text-label text-muted py-8 text-center">
                No compiled PDF yet. Click <strong>Build PDF</strong> above to typeset with pdfLaTeX + BibTeX.
              </p>
            ) : (
              <PdfCanvasPreview
                key={`${manuscript.id}:${manuscript.build_hash}`}
                sessionId={sessionId}
                manuscriptId={manuscript.id}
                buildHash={manuscript.build_hash ?? ''}
              />
            )}
          </div>
        )}

        {tab === 'figures' && (
          <div className="space-y-3">
            {figureArtifacts.length === 0 ? (
              <p className="text-label text-muted py-6 text-center">
                No compiled figures yet. Build the manuscript to generate publication-grade matplotlib figures.
              </p>
            ) : (
              <>
                {figuresLoading && <p className="text-caption text-muted">Loading figures…</p>}
                {expandedFigure && figureUrls[expandedFigure] && (
                  <div className="rounded-control border border-accent bg-page p-3 space-y-2">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-label font-mono text-text">{expandedFigure}</span>
                      <Button size="compact" variant="ghost" onClick={() => setExpandedFigure(null)}>
                        Close zoom
                      </Button>
                    </div>
                    {/* Blob URLs cannot go through next/image (no optimizer support). */}
                    {/* eslint-disable-next-line @next/next/no-img-element */}
                    <img
                      src={figureUrls[expandedFigure]}
                      alt={expandedFigure}
                      className="w-full max-h-[520px] object-contain rounded-control bg-page"
                    />
                  </div>
                )}
                <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
                  {figureArtifacts.map((fig) => (
                    <figure key={fig.name} className="rounded-control border border-border bg-page p-2.5 space-y-2">
                      {figureUrls[fig.name] ? (
                        // eslint-disable-next-line @next/next/no-img-element
                        <img
                          src={figureUrls[fig.name]}
                          alt={fig.name}
                          className="w-full h-48 object-contain rounded-control bg-page"
                        />
                      ) : figureErrors[fig.name] ? (
                        <div className="w-full h-48 flex flex-col items-center justify-center gap-2 text-caption text-danger text-center px-2">
                          <span role="alert">{figureErrors[fig.name]}</span>
                          <Button
                            size="compact"
                            variant="ghost"
                            onClick={() =>
                              setFigureErrors((prev) => {
                                const next = { ...prev };
                                delete next[fig.name];
                                return next;
                              })
                            }
                          >
                            Retry
                          </Button>
                        </div>
                      ) : (
                        <div className="w-full h-48 flex items-center justify-center text-caption text-muted">
                          Loading figure…
                        </div>
                      )}
                      <figcaption className="flex items-center justify-between gap-2 text-caption">
                        <span className="font-mono text-text truncate">{fig.name.replace(/^figures\//, '')}</span>
                        <div className="flex items-center gap-1 shrink-0">
                          <Button
                            size="compact"
                            variant="ghost"
                            onClick={() => setExpandedFigure(fig.name)}
                          >
                            Zoom
                          </Button>
                          <Button
                            size="compact"
                            variant="ghost"
                            onClick={() => void downloadManuscriptArtifact(sessionId, manuscript.id, fig.name)}
                          >
                            Save
                          </Button>
                        </div>
                      </figcaption>
                    </figure>
                  ))}
                </div>
              </>
            )}
          </div>
        )}

        {tab === 'sections' && (
          <div className="space-y-2">
            {sectionStatus && <p role="status" className="text-caption font-mono text-muted">{sectionStatus}</p>}
            {manuscript.sections.map((s) => (
              <details key={s.slug} className="rounded-control border border-border bg-page px-3 py-2" open={editingSection === s.slug || manuscript.state === 'draft'}>
                <summary className="cursor-pointer flex items-center justify-between gap-2 text-label font-medium text-text">
                  <span>{s.title}</span>
                  <span className="text-caption font-mono text-muted">{s.slug} · {s.latex.length} chars</span>
                </summary>
                {editingSection === s.slug ? (
                  <div className="mt-2 space-y-1.5">
                    <TextArea
                      label={`Edit ${s.title}`}
                      value={sectionDraft}
                      onChange={(e) => setSectionDraft(e.target.value)}
                      rows={12}
                      spellCheck={false}
                      className="font-mono"
                    />
                    <div className="flex gap-1.5">
                      <Button
                        size="compact"
                        variant="primary"
                        pending={sectionBusy}
                        onClick={() => {
                          if (manuscript.state !== 'draft') {
                            setSectionStatus('Only a draft can be edited; create a new draft first.');
                            return;
                          }
                          setSectionBusy(true);
                          setSectionStatus(null);
                          const overrides: Record<string, string> = {};
                          for (const sec of manuscript.sections) {
                            if (sec.slug === s.slug) overrides[sec.slug] = sectionDraft;
                          }
                          void updateManuscriptDraft(sessionId, manuscript.id, { section_overrides: overrides }).then((updated) => {
                            if (!updated.ok) {
                              setSectionStatus(`Save refused: ${updated.error}`);
                              setSectionBusy(false);
                              return;
                            }
                            void buildManuscript(sessionId, manuscript.id).then((built) => {
                              setSectionBusy(false);
                              if (!built.ok) {
                                setSectionStatus(`Saved; rebuild refused: ${built.error}`);
                                onUpdated?.(updated.data);
                                return;
                              }
                              setSectionStatus(`Saved and rebuilt ${s.slug}.`);
                              setEditingSection(null);
                              onUpdated?.(built.data);
                            });
                          });
                        }}
                      >
                        Save + rebuild
                      </Button>
                      <Button size="compact" variant="ghost" onClick={() => setEditingSection(null)}>Cancel</Button>
                    </div>
                  </div>
                ) : (
                  <>
                    <pre className="mt-2 p-2.5 rounded-control bg-surface border border-border text-caption font-mono overflow-x-auto max-h-64 whitespace-pre-wrap">
                      {s.latex}
                    </pre>
                    {manuscript.state === 'draft' && (
                      <Button
                        size="compact"
                        variant="ghost"
                        className="mt-1.5"
                        onClick={() => { setEditingSection(s.slug); setSectionDraft(s.latex); setSectionStatus(null); }}
                      >
                        Edit section
                      </Button>
                    )}
                  </>
                )}
              </details>
            ))}
          </div>
        )}
        {tab === 'diff' && (
          <React.Suspense fallback={<p className="text-caption text-muted">Loading Blood LCS diff…</p>}>
            {revPair?.hasPrevious ? (
              <LazyBloodDiffViewer
                title="Manuscript Revision Diff (Persisted Ledger History)"
                baselineLabel="Previous Revision"
                candidateLabel={revPair.tag || `Build ${(manuscript.build_hash || 'current').slice(0, 8)}`}
                baselineText={revPair.previous}
                candidateText={revPair.current || manuscript.sections.map((s) => `\\section{${s.title}}\n${s.latex}`).join('\n\n')}
              />
            ) : (
              <div className="rounded-control border border-border bg-page p-4 space-y-2">
                <p className="text-label font-medium text-text">Single persisted revision on record</p>
                <p className="text-caption text-muted">
                  Edit a draft section or trigger a new Build PDF after new ledger evidence settles to compute a live Myers diff between real persisted revisions.
                </p>
              </div>
            )}
          </React.Suspense>
        )}
      </div>

      {buildLogOpen && (
        <section aria-label="Manuscript build log" className="border-t border-border p-3 space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h4 className="text-label font-semibold text-text">Build log</h4>
            <Button size="compact" variant="ghost" onClick={() => void downloadManuscriptArtifact(sessionId, manuscript.id, 'build.log')}>
              Download build.log
            </Button>
          </div>
          {buildLogLoading && <p className="text-caption text-muted">Loading build.log…</p>}
          {buildLogError && <p role="alert" className="text-label text-danger">{buildLogError}</p>}
          {buildLog !== null && (
            <pre className="max-h-[360px] overflow-auto rounded-control border border-border bg-page p-2 text-caption font-code text-text whitespace-pre-wrap">
              {buildLog}
            </pre>
          )}
        </section>
      )}
    </div>
  );
}
