'use client';

import React, { useEffect, useState } from 'react';
import { Button } from '@/components/ui/Button';
import { Badge } from '@/components/ui/Badge';
import {
  downloadManuscriptArtifact,
  fetchManuscriptArtifactBlob,
  type ManuscriptDetail,
} from '@/domain/publication';

interface PublicationPreviewProps {
  sessionId: string;
  detail: ManuscriptDetail;
}

type PreviewTab = 'reader' | 'pdf' | 'figures' | 'sections';

export function PublicationPreview({ sessionId, detail }: PublicationPreviewProps) {
  const { manuscript } = detail;
  const hasHtml = manuscript.artifacts.some((a) => a.name === 'paper.html');
  const hasPdf = manuscript.artifacts.some((a) => a.name === 'main.pdf');
  const figureArtifacts = manuscript.artifacts.filter(
    (a) => a.name.startsWith('figures/') && /\.(png|svg|jpg|jpeg)$/i.test(a.name),
  );

  const [tab, setTab] = useState<PreviewTab>('reader');
  const [readerHtml, setReaderHtml] = useState<string | null>(null);
  const [readerError, setReaderError] = useState<string | null>(null);
  const [readerLoading, setReaderLoading] = useState(false);

  const [pdfUrl, setPdfUrl] = useState<string | null>(null);
  const [pdfError, setPdfError] = useState<string | null>(null);
  const [pdfLoading, setPdfLoading] = useState(false);

  const [figureUrls, setFigureUrls] = useState<Record<string, string>>({});
  const [figuresLoading, setFiguresLoading] = useState(false);
  const [expandedFigure, setExpandedFigure] = useState<string | null>(null);

  // Reset preview cache when switching manuscripts or build hash changes
  useEffect(() => {
    const timer = setTimeout(() => {
      setReaderHtml(null);
      setReaderError(null);
      setPdfError(null);
      setExpandedFigure(null);
      setPdfUrl((prev) => {
        if (prev) URL.revokeObjectURL(prev);
        return null;
      });
      setFigureUrls((prev) => {
        Object.values(prev).forEach((u) => URL.revokeObjectURL(u));
        return {};
      });
    }, 0);
    return () => clearTimeout(timer);
  }, [manuscript.id, manuscript.build_hash]);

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

  // Load compiled main.pdf Blob URL lazily when user opens the PDF tab
  useEffect(() => {
    if (tab !== 'pdf' || !hasPdf || pdfUrl !== null) return;
    let cancelled = false;
    const timer = setTimeout(() => {
      setPdfLoading(true);
      setPdfError(null);
      void fetchManuscriptArtifactBlob(sessionId, manuscript.id, 'main.pdf').then((res) => {
        if (cancelled) return;
        if (!res.ok) {
          setPdfError(res.error);
        } else {
          setPdfUrl(URL.createObjectURL(res.blob));
        }
        setPdfLoading(false);
      });
    }, 0);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [tab, hasPdf, pdfUrl, sessionId, manuscript.id, manuscript.build_hash]);

  // Load figure PNG Blob URLs lazily when user opens the Figures tab
  useEffect(() => {
    if (tab !== 'figures' || figureArtifacts.length === 0) return;
    const missing = figureArtifacts.filter((f) => !figureUrls[f.name]);
    if (missing.length === 0) return;
    let cancelled = false;
    const timer = setTimeout(() => {
      setFiguresLoading(true);
      void Promise.all(
        missing.map(async (f) => {
          const res = await fetchManuscriptArtifactBlob(sessionId, manuscript.id, f.name);
          return res.ok ? ([f.name, URL.createObjectURL(res.blob)] as const) : null;
        }),
      ).then((pairs) => {
        if (cancelled) {
          pairs.forEach((p) => { if (p) URL.revokeObjectURL(p[1]); });
          return;
        }
        const next: Record<string, string> = {};
        for (const p of pairs) {
          if (p) next[p[0]] = p[1];
        }
        if (Object.keys(next).length > 0) {
          setFigureUrls((prev) => ({ ...prev, ...next }));
        }
        setFiguresLoading(false);
      });
    }, 0);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [tab, figureArtifacts, figureUrls, sessionId, manuscript.id]);

  // Revoke object URLs on unmount
  useEffect(() => {
    return () => {
      if (pdfUrl) URL.revokeObjectURL(pdfUrl);
      Object.values(figureUrls).forEach((u) => URL.revokeObjectURL(u));
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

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
        </div>
        <div className="flex items-center gap-1.5">
          {tab === 'reader' && readerHtml && (
            <Button size="compact" variant="ghost" onClick={downloadPrintableHtml}>
              Download HTML5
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
                    sandbox=""
                    srcDoc={readerHtml}
                    className="w-full h-[540px] rounded-control border border-border bg-page"
                  />
                )}
              </>
            ) : (
              <div className="space-y-3 rounded-control border border-border bg-page p-4">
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
                  <p className="text-label text-text leading-relaxed mt-1 whitespace-pre-line">
                    {manuscript.abstract}
                  </p>
                </div>
                <div className="space-y-1.5 pt-2 border-t border-border">
                  <h6 className="text-caption font-semibold uppercase tracking-wide text-muted">
                    Sections ({manuscript.sections.length})
                  </h6>
                  <ol className="space-y-1 text-label">
                    {manuscript.sections.map((sec, i) => (
                      <li key={sec.slug} className="flex items-center justify-between gap-2 py-0.5">
                        <span className="text-text">{i + 1}. {sec.title}</span>
                        <span className="text-caption font-mono text-muted">{sec.slug}</span>
                      </li>
                    ))}
                  </ol>
                </div>
              </div>
            )}
          </div>
        )}

        {tab === 'pdf' && (
          <div>
            {!hasPdf ? (
              <p className="text-label text-muted py-8 text-center">
                No compiled PDF yet. Click <strong>Build PDF</strong> above to typeset with pdfLaTeX + BibTeX.
              </p>
            ) : pdfLoading ? (
              <p className="text-label text-muted py-8 text-center">Loading compiled PDF preview…</p>
            ) : pdfError ? (
              <p role="alert" className="text-label text-danger">{pdfError}</p>
            ) : pdfUrl ? (
              <iframe
                title="Compiled PDF Preview"
                src={pdfUrl}
                className="w-full h-[600px] rounded-control border border-border bg-page"
              />
            ) : null}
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
            {manuscript.sections.map((s) => (
              <details key={s.slug} className="rounded-control border border-border bg-page px-3 py-2">
                <summary className="cursor-pointer flex items-center justify-between gap-2 text-label font-medium text-text">
                  <span>{s.title}</span>
                  <span className="text-caption font-mono text-muted">{s.slug} · {s.latex.length} chars</span>
                </summary>
                <pre className="mt-2 p-2.5 rounded-control bg-surface border border-border text-caption font-mono overflow-x-auto max-h-64 whitespace-pre-wrap">
                  {s.latex}
                </pre>
              </details>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
