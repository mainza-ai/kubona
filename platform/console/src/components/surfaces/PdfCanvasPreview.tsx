'use client';

import { useEffect, useRef, useState } from 'react';
import type { PDFDocumentProxy } from 'pdfjs-dist';
import { Button } from '@/components/ui/Button';
import { downloadManuscriptArtifact, fetchManuscriptArtifactBlob } from '@/domain/publication';

interface PdfCanvasPreviewProps {
  sessionId: string;
  manuscriptId: string;
  buildHash: string;
}

type PreviewState = 'loading' | 'ready' | 'error';

/**
 * Deterministic PDF preview.
 *
 * The previous preview embedded the PDF as a `blob:` URL in an `<iframe>` and
 * delegated rendering to the browser's native PDF plugin. When that plugin is
 * absent (bundled Chromium, hardened browsers, embedded webviews) the frame
 * navigation aborts and the user sees a silent blank rectangle: no error, no
 * fallback, and no way to tell a failed render from an empty document. It also
 * depended on `object-src`, which this console correctly sets to 'none'.
 *
 * PDF.js renders the fetched bytes onto same-origin canvases, so the preview is
 * identical in every browser and a failure is always visible, stated, and
 * retryable. The HTML5 reader remains the accessible text surface; this is a
 * faithful visual proof of the compiled artifact.
 */
export function PdfCanvasPreview({ sessionId, manuscriptId, buildHash }: PdfCanvasPreviewProps) {
  const [state, setState] = useState<PreviewState>('loading');
  const [error, setError] = useState('');
  const [pageCount, setPageCount] = useState(0);
  const [renderedPages, setRenderedPages] = useState(0);
  const [reloadKey, setReloadKey] = useState(0);
  const [zoom, setZoom] = useState(1);
  const [currentPage, setCurrentPage] = useState(1);
  const [downloadUrl, setDownloadUrl] = useState<string | null>(null);
  const hostRef = useRef<HTMLDivElement | null>(null);
  const downloadUrlRef = useRef<string | null>(null);

  useEffect(() => {
    downloadUrlRef.current = downloadUrl;
  }, [downloadUrl]);

  useEffect(() => () => {
    if (downloadUrlRef.current) URL.revokeObjectURL(downloadUrlRef.current);
  }, []);

  const [pdfBytes, setPdfBytes] = useState<Uint8Array | null>(null);
  const pdfDocRef = useRef<PDFDocumentProxy | null>(null);

  useEffect(() => {
    let cancelled = false;

    const loadBytes = async () => {
      setState('loading');
      setError('');
      setPageCount(0);
      setRenderedPages(0);
      setPdfBytes(null);
      const res = await fetchManuscriptArtifactBlob(sessionId, manuscriptId, 'main.pdf');
      if (!res.ok) throw new Error(res.error || 'compiled PDF unavailable');
      if (cancelled) return;
      setDownloadUrl((prev) => {
        if (prev) URL.revokeObjectURL(prev);
        return URL.createObjectURL(res.blob);
      });
      const bytes = new Uint8Array(await res.blob.arrayBuffer());
      if (cancelled) return;
      setPdfBytes(bytes);
    };

    const timer = setTimeout(() => {
      void loadBytes().catch((reason: unknown) => {
        if (cancelled) return;
        setError(String(reason instanceof Error ? reason.message : reason).slice(0, 400));
        setState('error');
      });
    }, 0);

    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [sessionId, manuscriptId, buildHash, reloadKey]);

  useEffect(() => {
    if (!pdfBytes) return;
    let cancelled = false;
    let doc: PDFDocumentProxy | null = null;
    let destroyDoc: (() => Promise<void>) | null = null;
    let observer: IntersectionObserver | null = null;
    const host = hostRef.current;

    const renderPages = async () => {
      setState('loading');
      setRenderedPages(0);
      const pdfjs = await import('pdfjs-dist');
      pdfjs.GlobalWorkerOptions.workerSrc = '/pdf.worker.min.mjs';
      // Copy buffer because PDF.js transfers ownership to the web worker.
      const task = pdfjs.getDocument({ data: pdfBytes.slice(), useSystemFonts: true });
      destroyDoc = () => task.destroy();
      doc = await task.promise;
      pdfDocRef.current = doc;
      if (cancelled) return;
      setPageCount(doc.numPages);

      if (!host) throw new Error('PDF canvas host unavailable');
      host.replaceChildren();
      const available = Math.max(280, (host.clientWidth || 720) - 24);
      const baseCssWidth = Math.max(280, Math.min(860, available));
      const targetCssWidth = Math.round(baseCssWidth * zoom);
      const dpr = Math.min(2, typeof window !== 'undefined' ? window.devicePixelRatio || 1 : 1);
      const backingWidth = Math.min(1800, Math.round(targetCssWidth * dpr));

      observer = new IntersectionObserver(
        (entries) => {
          for (const entry of entries) {
            if (!entry.isIntersecting) continue;
            const page = Number((entry.target as HTMLElement).dataset.pdfPage);
            if (Number.isFinite(page) && page > 0) setCurrentPage(page);
          }
        },
        { root: host, threshold: 0.55 },
      );
      for (let index = 1; index <= doc.numPages; index += 1) {
        if (cancelled) return;
        const page = await doc.getPage(index);
        const base = page.getViewport({ scale: 1 });
        const viewport = page.getViewport({ scale: backingWidth / base.width });
        const cssHeight = Math.round((targetCssWidth / base.width) * base.height);
        const canvas = document.createElement('canvas');
        canvas.width = Math.max(1, Math.floor(viewport.width));
        canvas.height = Math.max(1, Math.floor(viewport.height));
        canvas.style.width = `${targetCssWidth}px`;
        canvas.style.height = `${cssHeight}px`;
        canvas.className = 'block mx-auto shrink-0 rounded-control border border-border bg-white';
        canvas.setAttribute('role', 'img');
        canvas.setAttribute('aria-label', `Compiled PDF page ${index} of ${doc.numPages}`);
        canvas.dataset.pdfPage = String(index);
        host.appendChild(canvas);
        observer.observe(canvas);
        await page.render({ canvas, viewport }).promise;
        if (cancelled) return;
        setRenderedPages(index);
      }
      setState('ready');
    };

    const timer = setTimeout(() => {
      void renderPages().catch((reason: unknown) => {
        if (cancelled) return;
        setError(String(reason instanceof Error ? reason.message : reason).slice(0, 400));
        setState('error');
      });
    }, 0);

    return () => {
      cancelled = true;
      clearTimeout(timer);
      if (host) host.replaceChildren();
      observer?.disconnect();
      if (destroyDoc) void destroyDoc().catch(() => {});
      else if (doc) void doc.cleanup().catch(() => {});
    };
  }, [pdfBytes, zoom]);

  const goToPage = (page: number) => {
    const target = pageCount > 0 ? Math.max(1, Math.min(pageCount, page)) : 1;
    setCurrentPage(target);
    const host = hostRef.current;
    const canvas = host?.querySelector<HTMLElement>(`[data-pdf-page="${target}"]`);
    if (!host || !canvas) return;
    const top = canvas.getBoundingClientRect().top - host.getBoundingClientRect().top + host.scrollTop;
    host.scrollTo({ top, behavior: 'smooth' });
  };

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-caption font-code text-muted" aria-live="polite">
          {state === 'loading' && pageCount > 0
            ? `Rendering page ${Math.min(renderedPages + 1, pageCount)} of ${pageCount}…`
            : state === 'ready'
              ? `${pageCount} page${pageCount === 1 ? '' : 's'} rendered from the compiled PDF`
              : 'Preparing the compiled PDF…'}
        </p>
        <div className="flex flex-wrap items-center gap-1.5">
          {state === 'ready' && pageCount > 0 && (
            <>
              <Button size="compact" variant="ghost" disabled={currentPage <= 1} onClick={() => goToPage(currentPage - 1)}>
                Previous
              </Button>
              <span className="text-caption font-code text-muted" aria-live="polite">Page {currentPage} of {pageCount}</span>
              <Button size="compact" variant="ghost" disabled={currentPage >= pageCount} onClick={() => goToPage(currentPage + 1)}>
                Next
              </Button>
              <label className="text-caption text-muted flex items-center gap-1">
                <span className="sr-only">Preview zoom</span>
                <select
                  className="rounded-control border border-border bg-surface px-1 py-0.5 text-caption"
                  value={String(zoom)}
                  onChange={(e) => setZoom(Number(e.target.value))}
                >
                  <option value="0.75">75%</option>
                  <option value="1">100%</option>
                  <option value="1.25">125%</option>
                  <option value="1.5">150%</option>
                </select>
              </label>
            </>
          )}
          {downloadUrl && (
            <a
              className="text-caption underline text-accent rounded-control px-1.5 py-0.5 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent"
              href={downloadUrl}
              target="_blank"
              rel="noopener noreferrer"
            >
              Open in new tab
            </a>
          )}
          <Button
            size="compact"
            variant="ghost"
            onClick={() => void downloadManuscriptArtifact(sessionId, manuscriptId, 'main.pdf')}
          >
            Download PDF
          </Button>
        </div>
      </div>

      {state === 'error' && (
        <div role="alert" className="rounded-control border border-danger-edge bg-danger-wash p-3 space-y-2">
          <p className="text-label font-semibold text-danger-ink">The compiled PDF could not be previewed.</p>
          <p className="text-caption font-code text-danger-ink break-words">{error}</p>
          <p className="text-caption text-muted">
            The built artifact is unchanged; download it or retry the render.
          </p>
          <div className="flex flex-wrap gap-1.5">
            <Button size="compact" variant="secondary" onClick={() => setReloadKey((k) => k + 1)}>
              Retry preview
            </Button>
            <Button
              size="compact"
              variant="ghost"
              onClick={() => void downloadManuscriptArtifact(sessionId, manuscriptId, 'main.pdf')}
            >
              Download PDF
            </Button>
          </div>
        </div>
      )}
      {/* Kept mounted in every state: the retry path needs the ref to exist
          before React has re-rendered the loading state. */}
      <div
        ref={hostRef}
        data-testid="pdf-canvas-preview"
        className={`min-h-[120px] max-h-[640px] overflow-y-auto space-y-2 rounded-control bg-page p-1 ${state === 'error' ? 'hidden' : ''}`}
      />
    </div>
  );
}
