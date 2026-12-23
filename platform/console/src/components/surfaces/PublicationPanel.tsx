'use client';

import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { Checkbox, Field, Select, TextArea } from '@/components/ui/Forms';
import { EmptyState } from '@/components/ui/EmptyState';
import {
  buildManuscript,
  createManuscript,
  createManuscriptAnnotation,
  deleteManuscript,
  downloadManuscriptArchive,
  downloadManuscriptArtifact,
  executeManuscriptDeposit,
  exportManuscriptBundle,
  fetchManuscriptDetachedSignature,
  fetchFormalVerifications,
  fetchManuscript,
  fetchManuscriptCompleteness,
  fetchManuscriptDiff,
  fetchManuscripts,
  replaceManuscriptCitations,
  reviewManuscript,
  searchLacuna,
  searchLiterature,
  setManuscriptAnnotationStatus,
  signoffManuscript,
  stageManuscriptDeposit,
  updateManuscriptDraft,
  validateManuscriptDeposit,
  verifyManuscript,
  verifyManuscriptDetachedSignature,
  type FormalVerificationEntry,
  type ManuscriptCompletenessReport,
  type ManuscriptDepositExecution,
  type ManuscriptDepositValidation,
  type ManuscriptDetail,
  type ManuscriptDiffReport,
  type ManuscriptSummary,
  type ManuscriptVerificationReport,
  type StructuredAuthor,
} from '@/domain/publication';
import type { LiteratureRecord } from '@/types';
import { signManuscriptWithCustody } from '@/lib/mandates';
import ConfirmDialog from '@/components/common/ConfirmDialog';
import { PublicationPreview } from './PublicationPreview';

interface PublicationPanelProps {
  sessionId: string | null;
}

function recommendationOf(detail: ManuscriptDetail): string {
  const rec = (detail.manuscript.review as { recommendation?: unknown })?.recommendation;
  return typeof rec === 'string' ? rec : 'REVISE';
}

function citationVerified(citation: { status?: string; verified?: boolean }): boolean {
  return citation.verified === true || citation.status === 'verified'
    || citation.status === 'verified_doi' || citation.status === 'verified_title';
}

function toneFor(state: string): 'neutral' | 'info' | 'success' | 'warning' {
  switch (state) {
    case 'signed':
    case 'deposit_ready':
      return 'success';
    case 'built':
      return 'info';
    case 'reviewed':
      return 'warning';
    default:
      return 'neutral';
  }
}

/**
 * Publication workflow: server-owned drafts, evidence-gated review, build,
 * operator signoff, and deposit staging. The panel never authors numbers and
 * never claims a paper was published — a staged deposit is a manifest for a
 * human upload.
 */
export function PublicationPanel({ sessionId }: PublicationPanelProps) {
  const [items, setItems] = useState<ManuscriptSummary[] | null>(null);
  const [selected, setSelected] = useState<ManuscriptDetail | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [annotationAnchor, setAnnotationAnchor] = useState('general');
  const [annotationBody, setAnnotationBody] = useState('');
  const [litQuery, setLitQuery] = useState('');
  const [litResults, setLitResults] = useState<LiteratureRecord[]>([]);
  const [litBusy, setLitBusy] = useState(false);
  const [verification, setVerification] = useState<ManuscriptVerificationReport | null>(null);
  const [completeness, setCompleteness] = useState<ManuscriptCompletenessReport | null>(null);
  const [archiveBusy, setArchiveBusy] = useState<string | null>(null);
  const [depositManifest, setDepositManifest] = useState<Record<string, unknown> | null>(null);
  const [depositValidation, setDepositValidation] = useState<ManuscriptDepositValidation | null>(null);
  const [depositExecution, setDepositExecution] = useState<ManuscriptDepositExecution | null>(null);
  const [depositAdapterBusy, setDepositAdapterBusy] = useState<string | null>(null);
  const [depositOperatorToken, setDepositOperatorToken] = useState('');
  const [depositConfirm, setDepositConfirm] = useState(false);
  const [signatureStatus, setSignatureStatus] = useState<{ ok: boolean; text: string } | null>(null);
  const [signatureBusy, setSignatureBusy] = useState<string | null>(null);
  const [artifactCheckBusy, setArtifactCheckBusy] = useState(false);
  const [localArtifactCheck, setLocalArtifactCheck] = useState<{ ok: boolean; text: string } | null>(null);
  const [editingDraft, setEditingDraft] = useState(false);
  const [draftTitle, setDraftTitle] = useState('');
  const [draftAbstract, setDraftAbstract] = useState('');
  const [documentType, setDocumentType] = useState<'academic_preprint' | 'white_paper' | 'discovery_dossier' | 'technical_report'>('academic_preprint');
  const [layoutProfile, setLayoutProfile] = useState<'single' | 'twocolumn'>('twocolumn');
  const [venueTemplate, setVenueTemplate] = useState<'article' | 'revtex4-2' | 'nature' | 'ieee' | 'quantum'>('article');
  const [customFigures, setCustomFigures] = useState<Array<{ name: string; content_b64: string; caption: string }>>([]);
  const [manualDoi, setManualDoi] = useState('');
  const [manualCiteTitle, setManualCiteTitle] = useState('');
  const [manualCiteAuthors, setManualCiteAuthors] = useState('');
  const [manualCiteYear, setManualCiteYear] = useState('');
  const [formalProofs, setFormalProofs] = useState<FormalVerificationEntry[] | null>(null);
  const [affiliation, setAffiliation] = useState('');
  const [correspondingAuthor, setCorrespondingAuthor] = useState('');
  const [authorOrcid, setAuthorOrcid] = useState('');
  const [primaryCreditRoles, setPrimaryCreditRoles] = useState('Conceptualization, Methodology, Software');
  const [coAuthors, setCoAuthors] = useState<Array<{ name: string; affiliation: string; orcid: string; creditRoles: string }>>([]);
  const [sectionOverrides, setSectionOverrides] = useState<Record<string, string>>({});
  const [citeKey, setCiteKey] = useState('');
  const [citeTarget, setCiteTarget] = useState('abstract');
  const [diffSideBySide, setDiffSideBySide] = useState(false);
  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false);
  const [competingInterests, setCompetingInterests] = useState('');
  const [funding, setFunding] = useState('');
  const [license, setLicense] = useState('CC-BY-4.0 / Apache-2.0');
  const [litSource, setLitSource] = useState<'openalex' | 'lacuna'>('openalex');
  const [diffBaseId, setDiffBaseId] = useState('');
  const [diffReport, setDiffReport] = useState<ManuscriptDiffReport | null>(null);
  const [diffBusy, setDiffBusy] = useState(false);
  const [signoffNeedsAck, setSignoffNeedsAck] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);

  const downloadJson = (filename: string, payload: unknown) => {
    const blob = new Blob([JSON.stringify(payload, null, 2)], { type: 'application/json;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = filename;
    document.body.appendChild(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  };

  const load = useCallback(async (preferId?: string | null) => {
    if (!sessionId) {
      setItems([]);
      setSelected(null);
      return;
    }
    const listed = await fetchManuscripts(sessionId);
    if (!listed.ok) {
      setError(listed.error);
      setItems([]);
      return;
    }
    setItems(listed.data.manuscripts);
    const id = preferId === null
      ? listed.data.manuscripts[0]?.id
      : (preferId ?? selected?.manuscript.id ?? listed.data.manuscripts[0]?.id);
    if (!id) {
      setSelected(null);
      return;
    }
    const detail = await fetchManuscript(sessionId, id);
    if (detail.ok) setSelected(detail.data);
    else setError(detail.error);
  }, [sessionId, selected?.manuscript.id]);

  const [prevSessionId, setPrevSessionId] = useState<string | null>(sessionId);
  if (prevSessionId !== sessionId) {
    setPrevSessionId(sessionId);
    setSelected(null);
    setItems([]);
    setCompleteness(null);
    setVerification(null);
    setDepositManifest(null);
    setDepositValidation(null);
    setDepositExecution(null);
    setDepositConfirm(false);
    setDepositOperatorToken('');
    setDiffReport(null);
  }

  useEffect(() => {
    let cancelled = false;
    async function initial() {
      if (!sessionId) return;
      const listed = await fetchManuscripts(sessionId);
      if (cancelled) return;
      if (!listed.ok) {
        setError(listed.error);
        setItems([]);
        return;
      }
      setItems(listed.data.manuscripts);
      const first = listed.data.manuscripts[0]?.id;
      if (!first) {
        setSelected(null);
        return;
      }
      const opened = await fetchManuscript(sessionId, first);
      if (!cancelled) {
        if (opened.ok) setSelected(opened.data);
        else setError(opened.error);
      }
    }
    void initial();
    return () => {
      cancelled = true;
    };
  }, [sessionId]);

  const refreshList = useCallback(async () => {
    if (!sessionId) return;
    const listed = await fetchManuscripts(sessionId);
    if (listed.ok) setItems(listed.data.manuscripts);
  }, [sessionId]);

  // Hydrate verification, scholarly metadata, and layout from the selected detail
  // and clear prior draft state when switching manuscripts so Draft A never leaks onto Draft B.
  const selectedManuscript = selected?.manuscript;
  const prevManuscriptIdRef = useRef<string | null>(null);
  useEffect(() => {
    let cancelled = false;
    const timer = setTimeout(() => {
      setVerification(selectedManuscript?.verification
        ? { report: selectedManuscript.verification, status: selectedManuscript.verification.summary?.status ?? 'checked' }
        : null);
      setCompleteness(null);
      const nextId = selectedManuscript?.id ?? null;
      if (prevManuscriptIdRef.current !== nextId) {
        prevManuscriptIdRef.current = nextId;
        setDepositManifest(null);
        setDepositValidation(null);
        setDepositExecution(null);
        setDepositConfirm(false);
        setDepositOperatorToken('');
        setDiffReport(null);
      }
      setSignoffNeedsAck(false);
      setActionError(null);
      if (selectedManuscript) {
        const sch = selectedManuscript.scholarly ?? {};
        setAffiliation(typeof sch.affiliation === 'string' ? sch.affiliation : '');
        setCorrespondingAuthor(typeof sch.corresponding_author === 'string' ? sch.corresponding_author : '');
        setCompetingInterests(typeof sch.competing_interests === 'string' ? sch.competing_interests : '');
        setFunding(typeof sch.funding === 'string' ? sch.funding : '');
        setLicense(typeof sch.license === 'string' && sch.license.trim() ? sch.license : 'CC-BY-4.0 / Apache-2.0');
        const vt = typeof sch.venue_template === 'string' ? sch.venue_template : 'article';
        if (vt === 'article' || vt === 'revtex4-2' || vt === 'nature' || vt === 'ieee' || vt === 'quantum') {
          setVenueTemplate(vt);
        } else {
          setVenueTemplate('article');
        }
        setLayoutProfile(
          selectedManuscript.layout_profile === 'single' || selectedManuscript.layout_profile === 'twocolumn'
            ? selectedManuscript.layout_profile
            : 'twocolumn',
        );
        if (
          selectedManuscript.document_type === 'academic_preprint' ||
          selectedManuscript.document_type === 'white_paper' ||
          selectedManuscript.document_type === 'discovery_dossier' ||
          selectedManuscript.document_type === 'technical_report'
        ) {
          setDocumentType(selectedManuscript.document_type);
        } else {
          setDocumentType('academic_preprint');
        }
        const authors = selectedManuscript.structured_authors ?? [];
        const firstAuthor = authors[0];
        setAuthorOrcid(firstAuthor?.orcid ?? '');
        if (firstAuthor?.credit_roles && firstAuthor.credit_roles.length > 0) {
          setPrimaryCreditRoles(firstAuthor.credit_roles.join(', '));
        } else {
          setPrimaryCreditRoles('Conceptualization, Methodology, Software');
        }
        setCoAuthors(
          authors.slice(1).map((a) => ({
            name: a.name ?? '',
            affiliation: a.affiliation ?? '',
            orcid: a.orcid ?? '',
            creditRoles: Array.isArray(a.credit_roles) ? a.credit_roles.join(', ') : '',
          })),
        );
        const rawOverrides = (selectedManuscript as unknown as { section_overrides?: Record<string, string> }).section_overrides ?? {};
        const hydratedOverrides: Record<string, string> = {};
        for (const [k, v] of Object.entries(rawOverrides)) {
          if (typeof v === 'string') {
            hydratedOverrides[k === 'methodology' ? 'methods' : k] = v;
          }
        }
        setSectionOverrides(hydratedOverrides);
        setDiffBaseId(selectedManuscript.parent_manuscript_id ?? '');
      } else {
        setAffiliation('');
        setCorrespondingAuthor('');
        setCompetingInterests('');
        setFunding('');
        setLicense('CC-BY-4.0 / Apache-2.0');
        setAuthorOrcid('');
        setCoAuthors([]);
        setSectionOverrides({});
        setDiffBaseId('');
      }
      if (!sessionId || !selectedManuscript || selectedManuscript.session_id !== sessionId) return;
      void fetchManuscriptCompleteness(sessionId, selectedManuscript.id).then((res) => {
        if (!cancelled && res.ok) setCompleteness(res.data.completeness);
      });
    }, 0);
    return () => { cancelled = true; clearTimeout(timer); };
  }, [sessionId, selectedManuscript]);

  const run = async (label: string, op: () => Promise<{ ok: true; data: ManuscriptDetail } | { ok: false; error: string }>, done: string) => {
    setBusy(label);
    setError(null);
    setActionError(null);
    setNotice(null);
    const result = await op();
    if (!result.ok) {
      setError(result.error);
      setActionError(result.error);
    } else {
      // The action response is authoritative for this manuscript; re-listing
      // updates the sidebar without racing a second detail read.
      setSelected(result.data);
      setNotice(done);
      setSignoffNeedsAck(false);
      await refreshList();
    }
    setBusy(null);
  };

  const performSignoff = async (acknowledgeUnverified = false) => {
    if (!sessionId || !selected) return { ok: false as const, error: 'No active manuscript selected.' };
    // F-02: sign with browser WebCrypto Ed25519 custody key when available
    // (enables lab-admin signoff without raw operator tokens), falling back
    // to server operator-bearer signing if custody is unavailable.
    const expiry = new Date(Date.now() + 30 * 24 * 3600 * 1000).toISOString().replace(/\.\d{3}Z$/, 'Z');
    let signedExpiry = expiry;
    let custodySig: {
      signer_pubkey_hex: string; signature_hex: string;
      alg?: string[]; kid?: string; mldsa_pubkey_hex?: string; dual_signature?: unknown;
    } | undefined;
    try {
      const signed = await signManuscriptWithCustody(
        sessionId,
        selected.manuscript.id,
        selected.manuscript.content_hash,
        expiry,
      );
      signedExpiry = signed.expiry;
      custodySig = {
        signer_pubkey_hex: signed.signer_pubkey_hex,
        signature_hex: signed.signature_hex,
        ...(signed.alg ? {
          alg: signed.alg,
          kid: signed.kid,
          mldsa_pubkey_hex: signed.mldsa_pubkey_hex,
          dual_signature: signed.dual_signature,
        } : {}),
      };
    } catch {
      custodySig = undefined;
    }
    const res = await signoffManuscript(
      sessionId,
      selected.manuscript.id,
      selected.manuscript.content_hash,
      custodySig ? signedExpiry : undefined,
      custodySig,
      acknowledgeUnverified ? { acknowledgeUnverified: true } : undefined,
    );
    if (!res.ok) {
      if (res.code === 'verification_unavailable' || /acknowledge_unverified/i.test(res.error)) {
        setSignoffNeedsAck(true);
      }
      return { ok: false as const, error: res.error };
    }
    setSignoffNeedsAck(false);
    return res;
  };

  const reloadSelected = async (id: string) => {
    if (!sessionId) return;
    const opened = await fetchManuscript(sessionId, id);
    if (opened.ok) setSelected(opened.data);
    else setError(opened.error);
  };

  const addAnnotation = async () => {
    const body = annotationBody.trim();
    if (!body || !selected || !sessionId) return;
    setBusy('annotate');
    setError(null);
    setNotice(null);
    const created = await createManuscriptAnnotation(
      sessionId, selected.manuscript.id, annotationAnchor, body,
    );
    if (!created.ok) {
      setError(created.error);
    } else {
      setAnnotationBody('');
      setNotice('Review note added.');
      await reloadSelected(selected.manuscript.id);
    }
    setBusy(null);
  };

  const saveCitations = async (next: Array<Record<string, unknown>>) => {
    if (!sessionId || !selected) return;
    setBusy('citations');
    setError(null);
    setNotice(null);
    const res = await replaceManuscriptCitations(sessionId, selected.manuscript.id, next as never);
    if (!res.ok) setError(res.error);
    else {
      setSelected(res.data);
      setNotice('References updated; review reset for the draft.');
    }
    setBusy(null);
  };

  const addReference = async (record: LiteratureRecord) => {
    if (!selected) return;
    const existing = selected.manuscript.citations.map((c) => ({
      key: c.key, title: c.title, authors: c.authors, year: c.year, doi: c.doi,
      ...(c.claim_id ? { claim_id: c.claim_id } : {}),
      ...(c.source_id ? { source_id: c.source_id } : {}),
    }));
    const doiMatch = `${record.id || ''} ${record.url || ''}`.match(/10\.\d{4,9}\/[-._;()/:A-Za-z0-9]+/i);
    const extractedDoi = doiMatch ? doiMatch[0] : '';
    const next = [...existing, {
      key: record.id,
      title: record.title,
      authors: record.authors,
      year: String(record.publication_year ?? ''),
      ...(extractedDoi ? { doi: extractedDoi } : {}),
      source_id: record.id,
    }];
    setLitResults([]);
    setLitQuery('');
    await saveCitations(next);
  };

  const addManualReference = async () => {
    if (!selected) return;
    const title = manualCiteTitle.trim();
    const doi = manualDoi.trim().replace(/^https?:\/\/(dx\.)?doi\.org\//i, '').replace(/^doi:/i, '');
    if (!title && !doi) {
      setError('Enter a citation title or DOI to add a manual reference.');
      return;
    }
    const existing = selected.manuscript.citations.map((c) => ({
      key: c.key, title: c.title, authors: c.authors, year: c.year, doi: c.doi,
      ...(c.claim_id ? { claim_id: c.claim_id } : {}),
      ...(c.source_id ? { source_id: c.source_id } : {}),
    }));
    const key = doi || `ref_${Date.now()}`;
    const next = [...existing, {
      key,
      title: title || doi,
      authors: manualCiteAuthors.trim() || 'Unknown',
      year: manualCiteYear.trim() || '',
      ...(doi ? { doi } : {}),
      source_id: key,
    }];
    setManualDoi('');
    setManualCiteTitle('');
    setManualCiteAuthors('');
    setManualCiteYear('');
    await saveCitations(next);
  };

  const handleAttachFigure = (file: File | null) => {
    if (!file) return;
    const safeName = file.name.replace(/[^A-Za-z0-9._-]/g, '_');
    if (!/\.(png|jpg|jpeg|pdf)$/i.test(safeName)) {
      setError('Custom figures must be .png, .jpg, .jpeg, or .pdf files.');
      return;
    }
    const reader = new FileReader();
    reader.onload = () => {
      const result = typeof reader.result === 'string' ? reader.result : '';
      const b64 = result.includes(',') ? result.split(',', 2)[1] : result;
      if (!b64) return;
      setCustomFigures((prev) => [...prev.filter((f) => f.name !== safeName), { name: safeName, content_b64: b64, caption: '' }]);
    };
    reader.readAsDataURL(file);
  };

  const removeReference = async (key: string) => {
    if (!selected) return;
    const next = selected.manuscript.citations
      .filter((c) => c.key !== key)
      .map((c) => ({
        key: c.key, title: c.title, authors: c.authors, year: c.year, doi: c.doi,
        ...(c.claim_id ? { claim_id: c.claim_id } : {}),
        ...(c.source_id ? { source_id: c.source_id } : {}),
      }));
    await saveCitations(next);
  };

  const searchReferences = async () => {
    if (!litQuery.trim()) return;
    setLitBusy(true);
    setError(null);
    if (litSource === 'lacuna') {
      const res = await searchLacuna(litQuery.trim(), 'papers', 5);
      if (!res.ok) {
        setLitResults([]);
        setError(res.airGapped
          ? 'Lacuna search blocked by the sovereign air-gap.'
          : `Lacuna search unavailable: ${res.error}`);
      } else {
        setLitResults(
          res.results.map((item, idx) => ({
            id: item.id || `lacuna-${idx}`,
            title: item.title || 'Untitled Lacuna work',
            authors: item.authors || 'Lacuna Research',
            publication_year: typeof item.year === 'number' ? item.year : 0,
            citation_count: 0,
            abstract: item.summary || '',
            url: item.url || '',
          })),
        );
        if (res.results.length === 0) setError('No Lacuna records matched this query.');
      }
    } else {
      const res = await searchLiterature(litQuery.trim(), 5);
      setLitResults(res.records);
      if (res.records.length === 0) setError('No literature records found (the bridge may be offline).');
    }
    setLitBusy(false);
  };

  const loadRevisionDiff = async () => {
    if (!sessionId || !selected) return;
    setDiffBusy(true);
    setError(null);
    const res = await fetchManuscriptDiff(
      sessionId,
      selected.manuscript.id,
      diffBaseId.trim() || undefined,
    );
    if (!res.ok) setError(res.error);
    else setDiffReport(res.data);
    setDiffBusy(false);
  };

  const buildStructuredAuthors = (): StructuredAuthor[] | undefined => {
    const out: StructuredAuthor[] = [];
    const name = correspondingAuthor.trim().replace(/\s*<[^>]+>\s*$/, '').trim();
    if (name || authorOrcid.trim()) {
      const roles = primaryCreditRoles.split(',').map((r) => r.trim()).filter(Boolean);
      out.push({
        name: name || 'Kubona Operator',
        ...(affiliation.trim() ? { affiliation: affiliation.trim() } : {}),
        ...(authorOrcid.trim() ? { orcid: authorOrcid.trim() } : {}),
        ...(roles.length > 0 ? { credit_roles: roles } : {}),
        corresponding: true,
      });
    }
    for (const co of coAuthors) {
      const coName = co.name.trim();
      if (!coName) continue;
      const roles = co.creditRoles.split(',').map((r) => r.trim()).filter(Boolean);
      out.push({
        name: coName,
        ...(co.affiliation.trim() ? { affiliation: co.affiliation.trim() } : {}),
        ...(co.orcid.trim() ? { orcid: co.orcid.trim() } : {}),
        ...(roles.length > 0 ? { credit_roles: roles } : {}),
      });
    }
    return out.length > 0 ? out : undefined;
  };

  const downloadArtifact = async (name: string) => {
    if (!sessionId || !selected) return;
    setBusy(`download-${name}`);
    setError(null);
    const result = await downloadManuscriptArtifact(sessionId, selected.manuscript.id, name);
    if (!result.ok) setError(result.error);
    setBusy(null);
  };

  const checkDetachedSignature = async () => {
    if (!sessionId || !selected) return;
    setSignatureBusy('verify');
    setSignatureStatus(null);
    try {
      const res = await verifyManuscriptDetachedSignature(sessionId, selected.manuscript.id, {});
      if (!res.ok) {
        setSignatureStatus({ ok: false, text: `Detached signature verify failed: ${res.error}` });
        setError(res.error);
      } else {
        const d = res.data;
        setSignatureStatus({
          ok: d.verified && d.signature_verified && d.files_verified,
          text: `Detached signature verified=${String(d.verified)} signature_verified=${String(d.signature_verified)} files_verified=${String(d.files_verified)} · manifest sha256 ${String(d.manifest_sha256).slice(0, 16)}… · kid ${String(d.kid || '—')} · trusted_signer=${String(d.trusted_signer)}`,
        });
      }
    } finally {
      setSignatureBusy(null);
    }
  };

  const checkDetachedSignatureTampered = async () => {
    if (!sessionId || !selected) return;
    const first = await fetchManuscriptDetachedSignature(sessionId, selected.manuscript.id);
    if (!first.ok) {
      setSignatureStatus({ ok: false, text: `Detached signature unavailable: ${first.error}` });
      setError(first.error);
      return;
    }
    const files = (first.data.manifest as { files?: Array<{ name?: string; sha256?: string }> } | undefined)?.files ?? [];
    const firstFile = files.find((f) => typeof f.name === 'string');
    if (!firstFile?.name) {
      setSignatureStatus({ ok: false, text: 'Detached signature manifest has no artifacts to tamper-check.' });
      return;
    }
    const res = await verifyManuscriptDetachedSignature(sessionId, selected.manuscript.id, {
      artifact_hashes: { [firstFile.name]: '0'.repeat(64) },
    });
    if (!res.ok) {
      setSignatureStatus({ ok: true, text: `Tampered artifact correctly refused (HTTP ${res.status}): ${res.error}` });
    } else {
      setSignatureStatus({ ok: false, text: 'ERROR: tampered artifact hash was accepted by verification.' });
      setError('Tampered artifact hash was accepted by verification.');
    }
  };

  const verifyLocalArtifact = async (file: File) => {
    if (!sessionId || !selected) return;
    setArtifactCheckBusy(true);
    setLocalArtifactCheck(null);
    try {
      const bytes = await file.arrayBuffer();
      const digest = Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256', bytes)))
        .map((b) => b.toString(16).padStart(2, '0')).join('');
      const sig = await fetchManuscriptDetachedSignature(sessionId, selected.manuscript.id);
      if (!sig.ok) {
        setLocalArtifactCheck({ ok: false, text: `Local artifact refused — detached signature unavailable: ${sig.error}` });
        return;
      }
      const manifest = sig.data.manifest as { files?: Array<{ name?: string; sha256?: string }> };
      const entries = Array.isArray(manifest.files) ? manifest.files : [];
      const entry = entries.find((item) => typeof item.name === 'string'
        && (item.name === file.name || item.name === `artifacts/${file.name}` || item.name.split('/').pop() === file.name));
      const expected = typeof entry?.sha256 === 'string' ? entry.sha256.toLowerCase() : '';
      if (!entry?.name || !/^[0-9a-f]{64}$/.test(expected)) {
        setLocalArtifactCheck({ ok: false, text: `Local artifact refused — ${file.name} is not listed with a valid SHA-256 in the detached signature manifest.` });
        return;
      }
      if (expected !== digest) {
        setLocalArtifactCheck({
          ok: false,
          text: `Local artifact refused — ${file.name} SHA-256 ${digest} does not match signed manifest entry ${entry.name} (${expected}). Do not upload this file.`,
        });
        return;
      }
      const verified = await verifyManuscriptDetachedSignature(sessionId, selected.manuscript.id, {
        artifact_hashes: { [entry.name]: digest },
      });
      if (!verified.ok || !verified.data.verified || !verified.data.signature_verified || !verified.data.files_verified) {
        const detail = verified.ok
          ? `verified=${String(verified.data.verified)} signature_verified=${String(verified.data.signature_verified)} files_verified=${String(verified.data.files_verified)}`
          : verified.error;
        setLocalArtifactCheck({ ok: false, text: `Local artifact refused — detached signature verification failed: ${detail}` });
        return;
      }
      setLocalArtifactCheck({
        ok: true,
        text: `Local artifact verified — ${file.name} SHA-256 ${digest} matches signed manifest entry ${entry.name}; signature_verified=true files_verified=true kid ${verified.data.kid || sig.data.kid}.`,
      });
    } catch (err) {
      setLocalArtifactCheck({ ok: false, text: `Local artifact hash failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setArtifactCheckBusy(false);
    }
  };

  const validateDepositMetadata = async () => {
    if (!sessionId || !selected) return;
    setDepositAdapterBusy('validate');
    setError(null);
    setNotice(null);
    try {
      const res = await validateManuscriptDeposit(sessionId, selected.manuscript.id);
      if (!res.ok) {
        setDepositValidation(null);
        setError(`Deposit dry-run refused: ${res.error}`);
        return;
      }
      setDepositValidation(res.data);
      setNotice(res.data.valid
        ? `Deposit metadata dry-run valid (${res.data.source}); no external call was made and nothing was published.`
        : `Deposit metadata dry-run found ${res.data.error_count} blocking error(s); fix before opting into execution.`);
    } finally {
      setDepositAdapterBusy(null);
    }
  };

  const executeDeposit = async () => {
    if (!sessionId || !selected) return;
    const token = depositOperatorToken.trim();
    if (!token) {
      setError('Enter the operator bearer before executing an external deposit.');
      return;
    }
    if (!depositConfirm) {
      setError('Explicit operator confirmation is required before executing an external deposit.');
      return;
    }
    setDepositAdapterBusy('execute');
    setError(null);
    setNotice(null);
    try {
      const res = await executeManuscriptDeposit(sessionId, selected.manuscript.id, {
        confirm: true,
        operatorToken: token,
      });
      if (!res.ok) {
        setDepositExecution(null);
        setError(`External deposit refused: ${res.error}`);
        return;
      }
      setDepositExecution(res.data);
      setNotice(`External deposit state: ${res.data.state ?? 'unknown'}${res.data.replayed ? ' (idempotent replay — no new upload)' : ''}.`);
    } finally {
      setDepositAdapterBusy(null);
    }
  };

  const resolveAnnotation = async (annotationId: string, status: 'addressed' | 'dismissed') => {
    if (!selected || !sessionId) return;
    setBusy(`annot-${annotationId}`);
    setError(null);
    setNotice(null);
    const updated = await setManuscriptAnnotationStatus(
      sessionId, selected.manuscript.id, annotationId, status,
    );
    if (!updated.ok) {
      setError(updated.error);
    } else {
      setSelected(updated.data);
      setNotice(status === 'addressed' ? 'Note marked addressed.' : 'Note dismissed.');
    }
    setBusy(null);
  };

  if (!sessionId) {
    return (
      <section className="space-y-4 pb-24" aria-labelledby="publication-heading">
        <h3 id="publication-heading" className="text-title font-semibold">Publication</h3>
        <EmptyState title="No session">Select a session to draft a manuscript.</EmptyState>
      </section>
    );
  }

  return (
    <section className="space-y-4 pb-24" aria-labelledby="publication-heading">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h3 id="publication-heading" className="text-title font-semibold">Publication</h3>
          <p className="text-label text-muted">
            Drafts are composed from the stored campaign projection and reviewed over ledger-resolved evidence.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Select
            label="Document type"
            hideLabel
            value={documentType}
            onChange={(e) => setDocumentType(e.target.value as 'academic_preprint' | 'white_paper' | 'discovery_dossier' | 'technical_report')}
            options={[
              { value: 'academic_preprint', label: 'Academic Preprint' },
              { value: 'white_paper', label: 'Technical White Paper' },
              { value: 'discovery_dossier', label: 'Discovery Dossier' },
              { value: 'technical_report', label: 'Technical Report' },
            ]}
          />
          <Select
            label="Layout profile"
            hideLabel
            value={layoutProfile}
            onChange={(e) => setLayoutProfile(e.target.value as 'single' | 'twocolumn')}
            options={[
              { value: 'twocolumn', label: 'Two-column (journal)' },
              { value: 'single', label: 'Single-column (preprint)' },
            ]}
          />
          <Select
            label="Venue template"
            hideLabel
            value={venueTemplate}
            onChange={(e) => setVenueTemplate(e.target.value as 'article' | 'revtex4-2' | 'nature' | 'ieee' | 'quantum')}
            options={[
              { value: 'article', label: 'Venue: Standard article' },
              { value: 'revtex4-2', label: 'Venue: APS REVTeX 4.2' },
              { value: 'nature', label: 'Venue: Nature Portfolio' },
              { value: 'ieee', label: 'Venue: IEEE Transactions' },
              { value: 'quantum', label: 'Venue: Quantum Journal' },
            ]}
          />
          <Button
            size="compact"
            pending={busy === 'create'}
            onClick={() => void run('create', async () => {
              if (!sessionId) return { ok: false as const, error: 'no session' };
              const scholarly: Record<string, string> = {};
              if (affiliation.trim()) scholarly.affiliation = affiliation.trim();
              if (correspondingAuthor.trim()) scholarly.corresponding_author = correspondingAuthor.trim();
              if (competingInterests.trim()) scholarly.competing_interests = competingInterests.trim();
              if (funding.trim()) scholarly.funding = funding.trim();
              if (license.trim()) scholarly.license = license.trim();
              if (venueTemplate !== 'article') scholarly.venue_template = venueTemplate;
              const structuredAuthors = buildStructuredAuthors();
              const created = await createManuscript(sessionId, {
                request_id: typeof crypto !== 'undefined' && 'randomUUID' in crypto
                  ? crypto.randomUUID()
                  : `ms-${Date.now()}`,
                document_type: documentType,
                layout_profile: layoutProfile,
                auto_figures: true,
                ...(customFigures.length > 0
                  ? {
                      figures: customFigures.map((f) => ({
                        name: f.name,
                        content_b64: f.content_b64,
                        ...(f.caption.trim() ? { caption: f.caption.trim() } : {}),
                      })),
                    }
                  : {}),
                ...(structuredAuthors ? { structured_authors: structuredAuthors } : {}),
                ...(Object.keys(scholarly).length > 0 ? { scholarly } : {}),
              });
              return created.ok ? created : { ok: false as const, error: created.error };
            }, 'Draft created from the stored campaign.')}
          >
            New draft
          </Button>
        </div>
      </div>

      <details className="rounded-control border border-border bg-surface px-3 py-2 text-label">
        <summary className="cursor-pointer font-medium text-text">Scholarly metadata, ORCID &amp; CRediT authors (required for empirical hardware deposit)</summary>
        <p id="pub-scholarly-help" className="mt-1 text-caption text-muted">
          Enter institution affiliation, ORCID (0000-0000-0000-0000), and comma-separated CRediT roles (e.g. Conceptualization, Investigation, Writing).
        </p>
        <div className="mt-2 grid grid-cols-1 gap-2 sm:grid-cols-2">
          <Field label="Affiliation" aria-describedby="pub-scholarly-help" value={affiliation} onChange={(e) => setAffiliation(e.target.value)} placeholder="Institution / Lab" />
          <Field label="Corresponding author" aria-describedby="pub-scholarly-help" value={correspondingAuthor} onChange={(e) => setCorrespondingAuthor(e.target.value)} placeholder="Name <email>" />
          <Field label="Author ORCID" aria-describedby="pub-scholarly-help" value={authorOrcid} onChange={(e) => setAuthorOrcid(e.target.value)} placeholder="0000-0002-1825-0097" />
          <Field label="CRediT roles" aria-describedby="pub-scholarly-help" value={primaryCreditRoles} onChange={(e) => setPrimaryCreditRoles(e.target.value)} placeholder="Conceptualization, Methodology, Software" />
          <Field label="Competing interests" value={competingInterests} onChange={(e) => setCompetingInterests(e.target.value)} placeholder="None declared" />
          <Field label="Funding" value={funding} onChange={(e) => setFunding(e.target.value)} placeholder="Grant / infrastructure" />
          <Field label="License" value={license} onChange={(e) => setLicense(e.target.value)} placeholder="CC-BY-4.0 / Apache-2.0" />
        </div>
        <div className="mt-3 space-y-2 border-t border-border pt-2">
          <div className="flex items-center justify-between gap-2">
            <span className="text-caption font-semibold text-muted">Additional co-authors ({coAuthors.length})</span>
            <Button
              size="compact"
              variant="ghost"
              onClick={() => setCoAuthors((prev) => [...prev, { name: '', affiliation: '', orcid: '', creditRoles: 'Investigation, Validation' }])}
            >
              Add co-author
            </Button>
          </div>
          {coAuthors.map((co, idx) => (
            <div key={`coauthor-${idx}`} className="grid grid-cols-1 gap-2 rounded-row border border-border bg-card p-2 sm:grid-cols-4">
              <Field
                label={`Co-author ${idx + 1} name`}
                value={co.name}
                onChange={(e) => setCoAuthors((prev) => prev.map((row, i) => (i === idx ? { ...row, name: e.target.value } : row)))}
                placeholder="Full name"
              />
              <Field
                label={`Co-author ${idx + 1} affiliation`}
                value={co.affiliation}
                onChange={(e) => setCoAuthors((prev) => prev.map((row, i) => (i === idx ? { ...row, affiliation: e.target.value } : row)))}
                placeholder="Institution"
              />
              <Field
                label={`Co-author ${idx + 1} ORCID`}
                value={co.orcid}
                onChange={(e) => setCoAuthors((prev) => prev.map((row, i) => (i === idx ? { ...row, orcid: e.target.value } : row)))}
                placeholder="0000-0000-0000-0000"
              />
              <div className="flex items-end gap-1">
                <Field
                  label={`Co-author ${idx + 1} CRediT`}
                  value={co.creditRoles}
                  onChange={(e) => setCoAuthors((prev) => prev.map((row, i) => (i === idx ? { ...row, creditRoles: e.target.value } : row)))}
                  placeholder="Investigation, Validation"
                />
                <Button
                  size="compact"
                  variant="ghost"
                  onClick={() => setCoAuthors((prev) => prev.filter((_, i) => i !== idx))}
                >
                  Remove
                </Button>
              </div>
            </div>
          ))}
        </div>
        <div className="mt-3 space-y-2 border-t border-border pt-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-caption font-semibold text-muted">Custom figures for new drafts ({customFigures.length})</span>
            <label className="cursor-pointer inline-flex items-center px-2.5 py-1 rounded-control-compact border border-border bg-fill hover:bg-fill-hover text-caption font-medium text-text">
              <span>Attach figure (.png/.jpg/.pdf)</span>
              <input
                type="file"
                accept=".png,.jpg,.jpeg,.pdf"
                className="sr-only"
                onChange={(e) => handleAttachFigure(e.target.files?.[0] ?? null)}
              />
            </label>
          </div>
          {customFigures.map((fig) => (
            <div key={fig.name} className="flex flex-wrap items-end gap-2 rounded-row border border-border bg-card p-2">
              <span className="font-mono text-caption text-text">{fig.name}</span>
              <Field
                label={`Caption for ${fig.name}`}
                value={fig.caption}
                onChange={(e) => setCustomFigures((prev) => prev.map((f) => (f.name === fig.name ? { ...f, caption: e.target.value } : f)))}
                placeholder="Figure caption for LaTeX"
                className="flex-1 min-w-[200px]"
              />
              <Button size="compact" variant="ghost" onClick={() => setCustomFigures((prev) => prev.filter((f) => f.name !== fig.name))}>
                Remove
              </Button>
            </div>
          ))}
        </div>
        {selected && (selected.manuscript.state === 'draft' || selected.manuscript.state === 'reviewed') && (
          <div className="mt-2 flex items-center gap-2">
            <Button
              size="compact"
              variant="secondary"
              pending={busy === 'save-metadata'}
              onClick={() => void run('save-metadata', async () => {
                const scholarly: Record<string, string> = {};
                if (affiliation.trim()) scholarly.affiliation = affiliation.trim();
                if (correspondingAuthor.trim()) scholarly.corresponding_author = correspondingAuthor.trim();
                if (competingInterests.trim()) scholarly.competing_interests = competingInterests.trim();
                if (funding.trim()) scholarly.funding = funding.trim();
                if (license.trim()) scholarly.license = license.trim();
                if (venueTemplate && venueTemplate !== 'article') scholarly.venue_template = venueTemplate;
                const structuredAuthors = buildStructuredAuthors();
                const res = await updateManuscriptDraft(sessionId, selected.manuscript.id, {
                  title: selected.manuscript.title,
                  abstract: selected.manuscript.abstract,
                  layout_profile: layoutProfile,
                  document_type: documentType,
                  ...(structuredAuthors ? { structured_authors: structuredAuthors } : {}),
                  ...(Object.keys(scholarly).length > 0 ? { scholarly } : {}),
                  ...(customFigures.length > 0 ? { figures: customFigures } : {}),
                });
                return res.ok ? res : { ok: false as const, error: res.error };
              }, 'Scholarly metadata saved to manuscript.')}
            >
              Save metadata
            </Button>
          </div>
        )}
      </details>

      {error && (
        <div role="alert" className="text-label text-danger border border-danger rounded-control px-3 py-2 space-y-1">
          <p>{error}</p>
          {/rate.?limit|429|too many|busy/i.test(error) && (
            <p className="text-caption text-warning-ink">
              The build rail is rate-limited. Wait a few seconds and retry; the stored source is unchanged.
            </p>
          )}
        </div>
      )}
      {notice && <p role="status" className="text-label text-muted">{notice}</p>}

      {items && items.length === 0 && (
        <EmptyState title="No manuscript yet">
          Create a draft after the campaign has measured results. The draft will contain only
          values the ledger recorded.
        </EmptyState>
      )}

      {items && items.length > 0 && (
        <ul className="space-y-1" aria-label="Manuscripts">
          {items.map((m) => (
            <li key={m.id}>
              <Button
                variant="ghost"
                aria-current={selected?.manuscript.id === m.id ? 'true' : undefined}
                onClick={() => void load(m.id)}
                className={`w-full h-auto whitespace-normal flex-col items-start justify-start text-left px-3 py-2 rounded-control border ${
                  selected?.manuscript.id === m.id ? 'border-accent bg-surface-elev' : 'border-border hover:bg-surface-elev'
                }`}
              >
                <span className="flex flex-wrap items-center gap-2 w-full">
                  <span className="text-label font-medium leading-snug break-words min-w-0">{m.title}</span>
                  {m.document_type && (
                    <Badge tone="neutral">
                      {m.document_type === 'white_paper'
                        ? 'White Paper'
                        : m.document_type === 'discovery_dossier'
                          ? 'Discovery Dossier'
                          : m.document_type === 'technical_report'
                            ? 'Tech Report'
                            : 'Preprint'}
                    </Badge>
                  )}
                  <Badge tone={toneFor(m.state)}>{m.state}</Badge>
                </span>
                <span className="block text-caption text-muted break-all mt-0.5 font-mono">
                  {m.id} · {m.content_hash.slice(0, 12)}… · updated {m.updated_at}
                </span>
              </Button>
            </li>
          ))}
        </ul>
      )}

      {selected && (
        <article className="space-y-4 border border-border rounded-card p-4">
          <header className="flex flex-wrap items-center gap-2">
            <h4 className="text-subtitle font-semibold">{selected.manuscript.title}</h4>
            <Badge tone={toneFor(selected.manuscript.state)}>{selected.manuscript.state}</Badge>
            <Badge tone={recommendationOf(selected) === 'ACCEPT' ? 'success' : 'warning'}>
              review: {recommendationOf(selected)}
            </Badge>
            {selected.manuscript.signoff && <Badge tone="success">signed</Badge>}
          </header>

          {(() => {
            const state = selected.manuscript.state;
            const signed = Boolean(selected.manuscript.signoff) || state === 'signed' || state === 'deposit_ready';
            const built = Boolean(selected.manuscript.build_hash) || state === 'built' || signed;
            const reviewed = state !== 'draft';
            const current = state === 'deposit_ready' ? 4 : signed ? 3 : built ? 2 : reviewed ? 1 : 0;
            const steps = ['Draft', 'Verify & review', 'Build PDF', 'Sign off', 'Deposit'];
            return (
              <ol className="flex flex-wrap items-center gap-1.5 text-caption" aria-label="Publication lifecycle">
                {steps.map((label, index) => (
                  <li
                    key={label}
                    aria-current={index === current ? 'step' : undefined}
                    className={`flex items-center gap-1.5 rounded-chip border px-2 py-1 ${
                      index < current
                        ? 'border-success-edge bg-success-wash text-success-ink'
                        : index === current
                          ? 'border-accent bg-accent/10 text-text font-semibold'
                          : 'border-border bg-surface text-muted'
                    }`}
                  >
                    <span className="font-mono">{index < current ? '✓' : index + 1}</span>
                    <span>{label}</span>
                  </li>
                ))}
              </ol>
            );
          })()}

          <PublicationPreview
            sessionId={sessionId}
            detail={selected}
            onUpdated={(next) => { setSelected(next); void refreshList(); }}
          />

          <dl className="grid grid-cols-1 sm:grid-cols-2 gap-2 text-label">
            <div><dt className="text-muted">Content hash</dt><dd className="font-mono break-all">{selected.manuscript.content_hash}</dd></div>
            <div><dt className="text-muted">Build hash</dt><dd className="font-mono break-all">{selected.manuscript.build_hash || 'not built'}</dd></div>
            <div><dt className="text-muted">Sections</dt><dd>{selected.manuscript.sections.length}</dd></div>
            <div><dt className="text-muted">Artifacts</dt><dd>{selected.manuscript.artifacts.length}</dd></div>
          </dl>

          <div className="flex flex-wrap gap-2">
            <Button
              size="compact"
              pending={busy === 'review'}
              onClick={() => void run('review', async () => {
                const res = await reviewManuscript(sessionId, selected.manuscript.id);
                return res.ok ? res : { ok: false as const, error: res.error };
              }, 'Review recomputed over the stored source.')}
            >
              Re-review
            </Button>
            <Button
              size="compact"
              pending={busy === 'verify'}
              onClick={() => void (async () => {
                setBusy('verify');
                setError(null);
                setNotice(null);
                const res = await verifyManuscript(sessionId, selected.manuscript.id);
                if (!res.ok) {
                  setError(res.error);
                } else {
                  setVerification(res.data);
                  setNotice(`Verification finished: ${res.data.report?.summary?.status ?? 'checked'}.`);
                }
                setBusy(null);
              })()}
            >
              Verify numbers &amp; citations
            </Button>
            <Button
              size="compact"
              variant={selected.manuscript.state === 'draft' || selected.manuscript.state === 'reviewed' ? 'primary' : 'secondary'}
              pending={busy === 'build'}
              disabled={selected.manuscript.state === 'signed' || selected.manuscript.state === 'deposit_ready'}
              title={
                selected.manuscript.state === 'signed' || selected.manuscript.state === 'deposit_ready'
                  ? 'Signed manuscripts are immutable; create a new editable revision to rebuild.'
                  : undefined
              }
              onClick={() => void run('build', async () => {
                const res = await buildManuscript(sessionId, selected.manuscript.id);
                return res.ok ? res : { ok: false as const, error: res.error };
              }, 'Built the PDF from the stored source.')}
            >
              Build PDF
            </Button>
            {selected.manuscript.state === 'draft' && error && /source_changed|source changed/i.test(error) && (
              <Button
                size="compact"
                variant="secondary"
                pending={busy === 'build-resync'}
                onClick={() => void run('build-resync', async () => {
                  const res = await buildManuscript(sessionId, selected.manuscript.id, { resyncTemplate: true });
                  return res.ok ? res : { ok: false as const, error: res.error };
                }, 'Resynced draft hash to latest template and built PDF.')}
              >
                Resync &amp; rebuild
              </Button>
            )}
            <Button
              size="compact"
              pending={busy === 'export-rocrate'}
              onClick={() => void (async () => {
                setBusy('export-rocrate');
                setError(null);
                setNotice(null);
                const res = await exportManuscriptBundle(sessionId, selected.manuscript.id);
                if (!res.ok) {
                  setError(res.error);
                } else {
                  downloadJson(`kubona-rocrate-${selected.manuscript.id}.json`, res.data);
                  const explicitRaw = typeof res.data.ro_crate_profile === 'string' ? res.data.ro_crate_profile.trim() : '';
                  const explicitUrlMatch = /ro\/crate\/([0-9.]+)\/?$/.exec(explicitRaw);
                  const explicitProfile = explicitRaw.startsWith('RO-Crate')
                    ? explicitRaw
                    : explicitUrlMatch ? `RO-Crate ${explicitUrlMatch[1]}` : explicitRaw;
                  const contextRaw = res.data.ro_crate?.['@context'];
                  const contextMatch = /https:\/\/w3id\.org\/ro\/crate\/([0-9.]+)\/context/.exec(
                    Array.isArray(contextRaw) ? String(contextRaw[0] ?? '') : String(contextRaw ?? ''),
                  );
                  const profile = explicitProfile || (contextMatch ? `RO-Crate ${contextMatch[1]}` : '');
                  setNotice(profile
                    ? `Exported ${profile} + W3C PROV-JSON + CRediT bundle.`
                    : 'Exported RO-Crate (profile not declared) + W3C PROV-JSON + CRediT bundle.');
                }
                setBusy(null);
              })()}
            >
              Export RO-Crate / PROV
            </Button>
            {selected.manuscript.state === 'draft' && (
              <>
                <Button
                  size="compact"
                  variant="ghost"
                  onClick={() => {
                    setDraftTitle(selected.manuscript.title);
                    setDraftAbstract(selected.manuscript.abstract);
                    setEditingDraft((v) => !v);
                  }}
                >
                  {editingDraft ? 'Cancel edit' : 'Edit draft'}
                </Button>
                <Button
                  size="compact"
                  variant="ghost"
                  pending={busy === 'delete'}
                  onClick={() => setDeleteConfirmOpen(true)}
                >
                  Delete draft
                </Button>
                <ConfirmDialog
                  open={deleteConfirmOpen}
                  title="Delete unsigned manuscript draft?"
                  body={`Permanently delete draft "${selected.manuscript.title}" (${selected.manuscript.id}) and its local draft artifacts?`}
                  confirmLabel="Delete draft"
                  danger
                  busy={busy === 'delete'}
                  onConfirm={() => void (async () => {
                    setBusy('delete');
                    setError(null);
                    setNotice(null);
                    const res = await deleteManuscript(sessionId, selected.manuscript.id);
                    if (!res.ok) {
                      setError(res.error);
                    } else {
                      setDeleteConfirmOpen(false);
                      setSelected(null);
                      setVerification(null);
                      setDepositManifest(null);
                      setNotice('Draft deleted.');
                      await load(null);
                    }
                    setBusy(null);
                  })()}
                  onCancel={() => { if (busy !== 'delete') setDeleteConfirmOpen(false); }}
                />
              </>
            )}
            {selected.manuscript.state !== 'draft' && (
              <Button
                size="compact"
                variant="ghost"
                pending={busy === 'new-revision'}
                title="Built and signed manuscripts stay immutable for provenance; clone a fresh editable draft to revise text or citations."
                onClick={() => void run('new-revision', async () => {
                  const scholarly: Record<string, string> = {};
                  if (affiliation.trim()) scholarly.affiliation = affiliation.trim();
                  if (correspondingAuthor.trim()) scholarly.corresponding_author = correspondingAuthor.trim();
                  if (competingInterests.trim()) scholarly.competing_interests = competingInterests.trim();
                  if (funding.trim()) scholarly.funding = funding.trim();
                  if (license.trim()) scholarly.license = license.trim();
                  // B-07: a revision keeps the manuscript's venue template.
                  if (venueTemplate !== 'article') scholarly.venue_template = venueTemplate;
                  const structuredAuthors = buildStructuredAuthors();
                  const existingOverrides =
                    (selected.manuscript as unknown as { section_overrides?: Record<string, string> }).section_overrides ??
                    sectionOverrides;
                  const cleanedOverrides: Record<string, string> = {};
                  for (const [k, v] of Object.entries(existingOverrides)) {
                    if (typeof v === 'string' && v.trim()) cleanedOverrides[k] = v.trim();
                  }
                  const created = await createManuscript(sessionId, {
                    request_id: typeof crypto !== 'undefined' && 'randomUUID' in crypto
                      ? crypto.randomUUID()
                      : `ms-rev-${Date.now()}`,
                    title: selected.manuscript.title,
                    ...(selected.manuscript.subtitle ? { subtitle: selected.manuscript.subtitle } : {}),
                    abstract: selected.manuscript.abstract,
                    document_type: documentType,
                    layout_profile: layoutProfile,
                    parent_manuscript_id: selected.manuscript.id,
                    auto_figures: true,
                    ...(selected.manuscript.citations.length > 0 ? { citations: selected.manuscript.citations } : {}),
                    ...(Object.keys(cleanedOverrides).length > 0 ? { section_overrides: cleanedOverrides } : {}),
                    ...(structuredAuthors ? { structured_authors: structuredAuthors } : {}),
                    ...(Object.keys(scholarly).length > 0 ? { scholarly } : {}),
                  });
                  return created.ok ? created : { ok: false as const, error: created.error };
                }, 'Created fresh editable revision draft (prior built artifact preserved).')}
              >
                New editable revision
              </Button>
            )}
            <Button
              size="compact"
              variant={selected.manuscript.state === 'built' ? 'primary' : 'secondary'}
              pending={busy === 'sign'}
              disabled={selected.open_annotations > 0 || Boolean(selected.manuscript.signoff)}
              title={selected.manuscript.signoff ? 'Manuscript already cryptographically signed (create a new editable revision to modify)' : undefined}
              onClick={() => void run('sign', () => performSignoff(false), 'Signed off cryptographically over the content hash.')}
            >
              {selected.manuscript.signoff ? 'Signed (Ed25519)' : 'Sign off (Ed25519)'}
            </Button>
            <Button
              size="compact"
              variant={selected.manuscript.signoff ? 'primary' : 'secondary'}
              pending={busy === 'deposit'}
              disabled={
                !selected.manuscript.signoff ||
                (recommendationOf(selected) !== 'ACCEPT' &&
                  !(
                    (verification?.report?.summary?.status === 'verified' || verification?.report?.summary?.status === 'pass') &&
                    (verification?.report?.summary?.blocking ?? 0) === 0 &&
                    selected.open_annotations === 0
                  ))
              }
              onClick={() => void run('deposit', async () => {
                const track = recommendationOf(selected) === 'ACCEPT' ? 'formal' : 'empirical';
                const res = await stageManuscriptDeposit(sessionId, selected.manuscript.id, track);
                if (!res.ok) return { ok: false as const, error: res.error };
                setDepositManifest(res.data.manifest);
                const refreshed = await fetchManuscript(sessionId, selected.manuscript.id);
                if (refreshed.ok) return refreshed;
                return {
                  ok: true as const,
                  data: {
                    manuscript: { ...selected.manuscript, state: 'deposit_ready' },
                    reviews: selected.reviews,
                    annotations: selected.annotations,
                    open_annotations: selected.open_annotations,
                  },
                };
              }, 'Zenodo manifest staged for a human upload (not published).')}
            >
              {recommendationOf(selected) === 'ACCEPT' ? 'Stage deposit' : 'Stage empirical deposit'}
            </Button>
          </div>

          {(actionError || signoffNeedsAck) && (
            <div
              role="alert"
              data-testid="manuscript-action-alert"
              className="rounded-control border border-warning-edge bg-warning-wash px-3 py-2 text-label text-warning-ink space-y-2"
            >
              {actionError && <p>{actionError}</p>}
              {signoffNeedsAck && (
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    size="compact"
                    variant="primary"
                    pending={busy === 'sign-ack'}
                    onClick={() => void run('sign-ack', () => performSignoff(true), 'Signed off cryptographically with unverified-claim acknowledgement.')}
                  >
                    Acknowledge unverified claims &amp; sign off
                  </Button>
                </div>
              )}
            </div>
          )}

          <div className="flex flex-wrap gap-2 border-t border-border pt-3">
            <span className="w-full text-caption font-semibold uppercase tracking-wide text-muted">
              Archival bundles (manual upload to Zenodo / arXiv / OSF — never auto-published)
            </span>
            {[
              { kind: 'zip' as const, label: 'RO-Crate ZIP', needsSignoff: true },
              { kind: 'arxiv-tar' as const, label: 'arXiv .tar.gz', needsSignoff: true },
              { kind: 'deposit-zip' as const, label: 'Zenodo bundle', needsSignoff: true },
            ].map((item) => (
              <Button
                key={item.kind}
                size="compact"
                variant="secondary"
                pending={archiveBusy === item.kind}
                disabled={item.needsSignoff && !selected.manuscript.signoff}
                title={item.needsSignoff && !selected.manuscript.signoff ? 'Sign off before exporting archival bundles.' : undefined}
                onClick={() => void (async () => {
                  setArchiveBusy(item.kind);
                  setError(null);
                  setNotice(null);
                  const res = await downloadManuscriptArchive(sessionId, selected.manuscript.id, item.kind);
                  if (!res.ok) setError(res.error);
                  else setNotice(`${item.label} downloaded.`);
                  setArchiveBusy(null);
                })()}
              >
                {item.label}
              </Button>
            ))}
            <Button
              size="compact"
              variant="secondary"
              pending={signatureBusy === 'verify'}
              disabled={selected.manuscript.artifacts.length === 0 || Boolean(signatureBusy)}
              title="Verify detached Ed25519+ML-DSA-65 signature over every built artifact hash"
              onClick={() => void checkDetachedSignature()}
            >
              Verify detached signature
            </Button>
            <Button
              size="compact"
              variant="secondary"
              disabled={selected.manuscript.artifacts.length === 0 || Boolean(signatureBusy)}
              onClick={() => void checkDetachedSignatureTampered()}
            >
              Verify tampered artifact (must fail)
            </Button>
            <Button
              size="compact"
              variant="ghost"
              disabled={selected.manuscript.artifacts.length === 0}
              onClick={() => void downloadArtifact('main.pdf.sig')}
            >
              Download main.pdf.sig
            </Button>
          </div>
          {signatureStatus && (
            <p role={signatureStatus.ok ? 'status' : 'alert'} data-testid="detached-signature-status" className={`text-caption break-all ${signatureStatus.ok ? 'text-success' : 'text-danger'}`}>
              {signatureStatus.text}
            </p>
          )}
          <div className="rounded-control border border-border bg-surface p-3 space-y-2" data-testid="local-artifact-verifier">
            <div className="text-label font-semibold text-text">Verify a downloaded artifact against the signed manifest</div>
            <p className="text-caption text-muted">
              Select a file downloaded from this manuscript. SHA-256 is computed in the browser (the file is not uploaded);
              the digest must match the detached Ed25519+ML-DSA-65 signed manifest and pass signature verification.
            </p>
            <Field
              label="Downloaded artifact file"
              type="file"
              disabled={artifactCheckBusy || selected.manuscript.artifacts.length === 0}
              hint={artifactCheckBusy ? 'Hashing selected file locally…' : 'Accepts any downloaded artifact listed in the detached manifest.'}
              onChange={(event) => {
                const file = event.currentTarget.files?.[0];
                event.currentTarget.value = '';
                if (file) void verifyLocalArtifact(file);
              }}
            />
            {localArtifactCheck && (
              <p role={localArtifactCheck.ok ? 'status' : 'alert'} data-testid="local-artifact-check" className={`text-caption break-all ${localArtifactCheck.ok ? 'text-success' : 'text-danger'}`}>
                {localArtifactCheck.text}
              </p>
            )}
          </div>

          {completeness && (
            <details className="border border-border rounded-control p-3 text-label bg-surface">
              <summary className="cursor-pointer flex flex-wrap items-center justify-between gap-2">
                <span className="font-semibold">Publication completeness</span>
                <Badge tone={completeness.complete ? 'success' : 'warning'}>
                  {completeness.complete ? 'ready' : `${completeness.blocking.length} blocking`}
                </Badge>
              </summary>
              <ul className="mt-2 space-y-1">
                {completeness.checks.map((check) => (
                  <li key={check.id} className="flex items-start gap-2">
                    <Badge tone={check.passed ? 'success' : check.severity === 'blocking' ? 'warning' : 'neutral'}>
                      {check.passed ? 'pass' : check.severity}
                    </Badge>
                    <span className={check.passed ? 'text-muted' : 'text-text'}>{check.detail}</span>
                  </li>
                ))}
              </ul>
            </details>
          )}

          {editingDraft && selected.manuscript.state === 'draft' && (
            <div className="space-y-2 border border-border rounded-control p-3 bg-surface">
              <Field
                label="Draft title"
                value={draftTitle}
                onChange={(e) => setDraftTitle(e.target.value)}
              />
              <TextArea
                label="Draft abstract"
                value={draftAbstract}
                onChange={(e) => setDraftAbstract(e.target.value)}
                rows={4}
              />
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                <Field label="Affiliation" value={affiliation} onChange={(e) => setAffiliation(e.target.value)} placeholder="Institution / Lab" />
                <Field label="Corresponding author" value={correspondingAuthor} onChange={(e) => setCorrespondingAuthor(e.target.value)} placeholder="Name <email>" />
                <Field label="Competing interests" value={competingInterests} onChange={(e) => setCompetingInterests(e.target.value)} placeholder="None declared" />
                <Field label="Funding" value={funding} onChange={(e) => setFunding(e.target.value)} placeholder="Grant / infrastructure" />
                <Field label="License" value={license} onChange={(e) => setLicense(e.target.value)} placeholder="CC-BY-4.0 / Apache-2.0" />
              </div>
              {selected.manuscript.citations.length > 0 && (
                <div className="flex flex-wrap items-end gap-2 rounded-row border border-border bg-card p-2">
                  <label className="text-caption text-muted">
                    <span className="block">Insert citation</span>
                    <Select
                      label="Citation to insert"
                      hideLabel
                      value={citeKey}
                      onChange={(e) => setCiteKey(e.target.value)}
                      options={[{ value: '', label: 'choose a citation' }, ...selected.manuscript.citations.map((c) => ({ value: c.key, label: c.key }))]}
                    />
                  </label>
                  <label className="text-caption text-muted">
                    <span className="block">Target</span>
                    <Select
                      label="Citation target section"
                      hideLabel
                      value={citeTarget}
                      onChange={(e) => setCiteTarget(e.target.value)}
                      options={[{ value: 'abstract', label: 'abstract' }, ...(selected.manuscript.sections.length > 0 ? selected.manuscript.sections.map((sec) => sec.slug) : ['introduction', 'methods', 'results', 'discussion']).map((slug) => ({ value: slug, label: slug }))]}
                    />
                  </label>
                  <Button
                    size="compact"
                    variant="secondary"
                    disabled={!citeKey}
                    onClick={() => {
                      const token = ` \\cite{${citeKey}}`;
                      if (citeTarget === 'abstract') setDraftAbstract((prev) => `${prev}${token}`);
                      else setSectionOverrides((prev) => ({ ...prev, [citeTarget]: `${prev[citeTarget] ?? ''}${token}` }));
                    }}
                  >
                    Insert
                  </Button>
                </div>
              )}
              <details className="rounded-row border border-border bg-card px-2.5 py-2">
                <summary className="cursor-pointer text-caption font-semibold text-text">
                  Narrative section overrides (optional)
                </summary>
                <div className="mt-2 space-y-2">
                  {(selected.manuscript.sections.length > 0
                    ? selected.manuscript.sections.map((sec) => sec.slug)
                    : ['introduction', 'methods', 'results', 'discussion', 'limitations', 'conclusions']
                  ).map((secKey) => (
                    <TextArea
                      key={secKey}
                      label={`Override: ${secKey}`}
                      value={sectionOverrides[secKey] ?? ''}
                      onChange={(e) => setSectionOverrides((prev) => ({ ...prev, [secKey]: e.target.value }))}
                      rows={2}
                      placeholder={`Optional custom ${secKey} prose (supports inline $math$ and \\cite{key}; leave blank for ledger synthesis)`}
                    />
                  ))}
                </div>
              </details>
              <div className="flex gap-2">
                <Button
                  size="compact"
                  variant="primary"
                  pending={busy === 'save-draft'}
                  onClick={() => void run('save-draft', async () => {
                    const scholarly: Record<string, string> = {};
                    if (affiliation.trim()) scholarly.affiliation = affiliation.trim();
                    if (correspondingAuthor.trim()) scholarly.corresponding_author = correspondingAuthor.trim();
                    if (competingInterests.trim()) scholarly.competing_interests = competingInterests.trim();
                    if (funding.trim()) scholarly.funding = funding.trim();
                    if (license.trim()) scholarly.license = license.trim();
                    if (venueTemplate && venueTemplate !== 'article') scholarly.venue_template = venueTemplate;
                    const cleanedOverrides: Record<string, string> = {};
                    for (const [k, v] of Object.entries(sectionOverrides)) {
                      if (v.trim()) cleanedOverrides[k] = v.trim();
                    }
                    const structuredAuthors = buildStructuredAuthors();
                    const res = await updateManuscriptDraft(sessionId, selected.manuscript.id, {
                      title: draftTitle,
                      abstract: draftAbstract,
                      layout_profile: layoutProfile,
                      document_type: documentType,
                      ...(structuredAuthors ? { structured_authors: structuredAuthors } : {}),
                      section_overrides: cleanedOverrides,
                      ...(Object.keys(scholarly).length > 0 ? { scholarly } : {}),
                      ...(customFigures.length > 0 ? { figures: customFigures } : {}),
                    });
                    if (res.ok) setEditingDraft(false);
                    return res.ok ? res : { ok: false as const, error: res.error };
                  }, 'Draft updated; review reset.')}
                >
                  Save draft
                </Button>
                <Button size="compact" variant="ghost" onClick={() => setEditingDraft(false)}>
                  Cancel
                </Button>
              </div>
            </div>
          )}

          {verification?.report && (
            <div className="border border-border rounded-control p-3 space-y-2 text-label bg-surface">
              <div className="flex items-center justify-between gap-2">
                <span className="font-semibold">Numeric &amp; citation verification</span>
                <Badge tone={verification.report.summary?.status === 'verified' || verification.report.summary?.status === 'pass' ? 'success' : 'warning'}>
                  {verification.report.summary?.status ?? 'checked'}
                </Badge>
              </div>
              <p className="text-caption text-muted">
                Numbers checked: {verification.report.summary?.numbers_checked ?? verification.report.numbers?.length ?? 0}
                {' · '}Citations checked: {verification.report.summary?.citations_checked ?? verification.report.citations?.length ?? 0}
                {' · '}Blocking: {verification.report.summary?.blocking ?? 0}
              </p>
              {(verification.report.numbers ?? []).filter((n) => n.status !== 'matched' && n.status !== 'verified').length > 0 && (
                <ul className="list-disc pl-5 text-caption text-warning-ink">
                  {(verification.report.numbers ?? [])
                    .filter((n) => n.status !== 'matched' && n.status !== 'verified')
                    .map((issue, idx) => (
                      <li key={`num-${idx}`}>
                        {issue.text} ({issue.status})
                      </li>
                    ))}
                </ul>
              )}
              {(verification.report.citations ?? []).filter((c) => !citationVerified(c)).length > 0 && (
                <ul className="list-disc pl-5 text-caption text-warning-ink">
                  {(verification.report.citations ?? [])
                    .filter((c) => !citationVerified(c))
                    .map((issue, idx) => (
                      <li key={`cit-${idx}`}>
                        {issue.key}: {issue.status}{issue.error ? ` — ${issue.error}` : issue.note ? ` — ${issue.note}` : ''}
                      </li>
                    ))}
                </ul>
              )}
              {(() => {
                const reportAny = verification.report as unknown as { open_disputes?: Array<{ dispute_id?: string; reason?: string; subject?: string }> | number };
                const summaryAny = verification.report.summary as unknown as { open_disputes?: number; blocking?: number } | undefined;
                const disputeList = Array.isArray(reportAny.open_disputes) ? reportAny.open_disputes : [];
                const disputeCount = disputeList.length > 0 ? disputeList.length : (typeof reportAny.open_disputes === 'number' ? reportAny.open_disputes : (summaryAny?.open_disputes ?? 0));
                const renderedIssues =
                  (verification.report.numbers ?? []).filter((n) => n.status !== 'matched' && n.status !== 'verified').length +
                  (verification.report.citations ?? []).filter((c) => !citationVerified(c)).length;
                const unexplainedBlocking = Math.max(0, (summaryAny?.blocking ?? 0) - renderedIssues);
                if (disputeCount === 0 && unexplainedBlocking === 0) return null;
                return (
                  <ul className="list-disc pl-5 text-caption text-warning-ink">
                    {disputeList.length > 0
                      ? disputeList.map((d, idx) => (
                          <li key={`disp-${idx}`}>
                            Open dispute {d.dispute_id ?? `#${idx + 1}`}{d.subject ? ` (${d.subject})` : ''}{d.reason ? ` — ${d.reason}` : ''} · resolve in Lab Claims &amp; Disputes before signoff
                          </li>
                        ))
                      : (
                        <li key="disp-summary">
                          {disputeCount > 0 ? `${disputeCount} open lab dispute(s)` : `${unexplainedBlocking} unresolved governance blocker(s)`} — resolve in Lab Claims &amp; Disputes before signoff
                        </li>
                      )}
                  </ul>
                );
              })()}
            </div>
          )}

          {depositManifest && (
            <div className="border border-border rounded-control p-3 space-y-2 text-label bg-surface">
              <div className="flex items-center justify-between gap-2">
                <span className="font-semibold">Staged Zenodo deposit manifest</span>
                <Button
                  size="compact"
                  variant="secondary"
                  onClick={() => downloadJson(`kubona-zenodo-manifest-${selected.manuscript.id}.json`, depositManifest)}
                >
                  Download manifest JSON
                </Button>
              </div>
              <pre className="text-caption font-mono overflow-x-auto max-h-40 p-2 rounded-control bg-page border border-border">
                {JSON.stringify(depositManifest, null, 2)}
              </pre>
              {(() => {
                const zen = (depositManifest.zenodo_metadata && typeof depositManifest.zenodo_metadata === 'object'
                  ? depositManifest.zenodo_metadata
                  : {}) as Record<string, unknown>;
                const creators = Array.isArray(zen.creators) ? zen.creators as Array<Record<string, unknown>> : [];
                const identifierList = Array.isArray(zen.related_identifiers) ? zen.related_identifiers as unknown[] : [];
                const doiRecorded = typeof depositManifest.doi === 'string' && depositManifest.doi.trim() !== '';
                const items = [
                  { label: 'Title', ok: typeof zen.title === 'string' && zen.title.trim() !== '' },
                  { label: 'Description', ok: typeof zen.description === 'string' && zen.description.trim() !== '' },
                  { label: 'Creator with ORCID', ok: creators.some((c) => typeof c.orcid === 'string' && c.orcid.trim() !== '') },
                  { label: 'License', ok: typeof zen.license === 'string' && zen.license.trim() !== '' },
                  { label: 'Access right', ok: typeof zen.access_right === 'string' && zen.access_right.trim() !== '' },
                  { label: 'Upload type', ok: typeof zen.upload_type === 'string' && zen.upload_type.trim() !== '' },
                  { label: 'Related identifiers', ok: identifierList.length > 0 },
                ];
                return (
                  <div className="rounded-control border border-border bg-surface p-2 space-y-1 text-caption" data-testid="deposit-checklist">
                    <div className="font-semibold">External deposit verification checklist</div>
                    <ul className="space-y-0.5">
                      {items.map((item) => (
                        <li key={item.label} className={item.ok ? 'text-success-ink' : 'text-warning-ink'}>
                          {item.ok ? '✓' : '!'} {item.label}: {item.ok ? 'recorded' : 'missing'}
                        </li>
                      ))}
                      <li className="text-muted">
                        DOI: {doiRecorded ? String(depositManifest.doi) : 'not minted — staged for human upload'}
                      </li>
                    </ul>
                  </div>
                );
              })()}
            </div>
          )}

          <div className="border border-border rounded-control p-3 space-y-2 text-label bg-surface" data-testid="deposit-adapter-panel">
            <div className="font-semibold">Opt-in external deposit adapter (dry-run and confirm-gated)</div>
            <p className="text-caption text-muted">
              Dry-run validation checks DataCite/Zenodo metadata ({'{'}creators/ORCID/license/access/upload type/related identifiers{'}'}) without any network call.
              Execution is disabled by default on the server and requires an operator bearer plus explicit confirmation; a disabled or air-gapped stack refuses safely.
            </p>
            <div className="flex flex-wrap gap-2">
              <Button
                size="compact"
                variant="secondary"
                pending={depositAdapterBusy === 'validate'}
                onClick={() => void validateDepositMetadata()}
              >
                Validate deposit metadata (dry-run)
              </Button>
            </div>
            {depositValidation && (
              <div
                role={depositValidation.valid ? 'status' : 'alert'}
                data-testid="deposit-validation"
                className={`rounded-row border p-2 space-y-1 text-caption ${depositValidation.valid ? 'border-success-edge bg-success-wash text-success-ink' : 'border-warning-edge bg-warning-wash text-warning-ink'}`}
              >
                <div className="font-semibold">
                  Dry-run {depositValidation.valid ? 'valid' : 'refused'} · schema {depositValidation.schema} · DataCite {depositValidation.datacite_rules} · source {depositValidation.source}
                </div>
                <div>errors {depositValidation.error_count} · warnings {depositValidation.warning_count} · no external call made</div>
                {depositValidation.errors.length > 0 && (
                  <ul className="list-disc pl-5">
                    {depositValidation.errors.map((err, idx) => (
                      <li key={`${err.field}-${idx}`}><span className="font-code">{err.field}</span> [{err.code}]: {err.message}</li>
                    ))}
                  </ul>
                )}
                {depositValidation.warnings.length > 0 && (
                  <ul className="list-disc pl-5">
                    {depositValidation.warnings.map((warn, idx) => <li key={`warn-${idx}`}>{warn}</li>)}
                  </ul>
                )}
              </div>
            )}
            <Field
              label="Deposit operator bearer (execution only; kept in memory)"
              type="password"
              value={depositOperatorToken}
              onChange={(e) => setDepositOperatorToken(e.target.value)}
              placeholder="operator bearer"
              hint="Never persisted to localStorage/sessionStorage; cleared when switching manuscript/session or on reload."
            />
            <Checkbox
              label="Confirm operator-authorised external deposit — I confirm this external deposit action is operator-authorised, will egress to the configured repository host, and may publish if the adapter is explicitly enabled on the server."
              aria-label="Confirm operator-authorised external deposit"
              checked={depositConfirm}
              onChange={(e) => setDepositConfirm(e.target.checked)}
            />
            <div className="flex flex-wrap gap-2">
              <Button
                size="compact"
                variant="secondary"
                pending={depositAdapterBusy === 'execute'}
                disabled={!depositOperatorToken.trim() || !depositConfirm}
                onClick={() => void executeDeposit()}
              >
                Execute external deposit
              </Button>
            </div>
            {depositExecution && (
              <div role="status" data-testid="deposit-execution" className="rounded-row border border-info-edge bg-info-wash p-2 text-caption text-info-ink break-all space-y-0.5">
                <div>state {String(depositExecution.state ?? 'unknown')} · replayed={String(depositExecution.replayed ?? false)} · already_published={String(depositExecution.already_published ?? false)}</div>
                <div>deposit_id {String(depositExecution.deposit_id ?? '—')} · DOI {String(depositExecution.doi ?? 'not minted')} · sandbox={String(depositExecution.sandbox ?? 'unknown')}</div>
                {depositExecution.record_url && <div>record {depositExecution.record_url}</div>}
                <div>ledger receipt {String(depositExecution.ledger_receipt ?? '—')}</div>
              </div>
            )}
          </div>

          {selected.open_annotations > 0 && (
            <p className="text-caption text-muted">
              Signoff is blocked while {selected.open_annotations} review note(s) are open.
            </p>
          )}
          {(!selected.manuscript.signoff || recommendationOf(selected) !== 'ACCEPT') && (
            <p className="text-caption text-muted">
              {recommendationOf(selected) === 'ACCEPT'
                ? 'Deposit staging also requires a valid Ed25519 signoff.'
                : 'Formal deposit requires ACCEPT review (which requires a comparator-linked kernel proof) + Ed25519 signoff. Empirical manuscripts can stage an empirical deposit once verification passes with zero blocking findings, zero open review notes, and a valid Ed25519 signoff.'}
            </p>
          )}

          <div className="space-y-2 border-t border-border pt-3">
            <h5 className="text-label font-semibold">References</h5>
            {selected.manuscript.citations.length === 0 && (
              <p className="text-caption text-muted">No references. Search OpenAlex and add one; the draft is recomposed.</p>
            )}
            <ul className="space-y-1 text-label">
              {selected.manuscript.citations.map((c) => (
                <li key={c.key} className="flex items-center justify-between gap-2">
                  <span>
                    {c.title}
                    <span className="text-caption text-muted"> · {c.authors} {c.year}</span>
                    {citationVerified(c) && <Badge tone="success">verified</Badge>}
                  </span>
                  {selected.manuscript.state === 'draft' && (
                    <Button size="compact" variant="ghost" onClick={() => void removeReference(c.key)}>
                      remove
                    </Button>
                  )}
                </li>
              ))}
            </ul>
            {selected.manuscript.state === 'draft' && (
              <div className="space-y-1.5">
                <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="Reference search source">
                  <Button
                    size="compact"
                    variant={litSource === 'openalex' ? 'primary' : 'ghost'}
                    aria-pressed={litSource === 'openalex'}
                    onClick={() => setLitSource('openalex')}
                  >
                    OpenAlex
                  </Button>
                  <Button
                    size="compact"
                    variant={litSource === 'lacuna' ? 'primary' : 'ghost'}
                    aria-pressed={litSource === 'lacuna'}
                    onClick={() => setLitSource('lacuna')}
                  >
                    Lacuna
                  </Button>
                </div>
                <div className="flex gap-2">
                  <Field
                    label="Literature search"
                    value={litQuery}
                    onChange={(e) => setLitQuery(e.target.value)}
                    placeholder={litSource === 'lacuna' ? 'Search frontier works on Lacuna' : 'Search literature (OpenAlex)'}
                    className="flex-1"
                  />
                  <Button size="compact" pending={litBusy} onClick={() => void searchReferences()}>
                    Search
                  </Button>
                </div>
                {litResults.length > 0 && (
                  <ul className="space-y-1 text-label border border-border rounded-control p-2">
                    {litResults.map((record) => (
                      <li key={record.id} className="flex items-center justify-between gap-2">
                        <span>{record.title} <span className="text-caption text-muted">· {record.publication_year}</span></span>
                        <Button size="compact" pending={busy === 'citations'} onClick={() => void addReference(record)}>
                          Add
                        </Button>
                      </li>
                    ))}
                  </ul>
                )}
                <details className="rounded-control border border-border bg-surface px-2.5 py-2">
                  <summary className="cursor-pointer text-caption font-medium text-text">
                    Add manual reference by DOI / metadata
                  </summary>
                  <div className="mt-2 grid grid-cols-1 sm:grid-cols-4 gap-2 items-end">
                    <Field label="DOI" value={manualDoi} onChange={(e) => setManualDoi(e.target.value)} placeholder="10.1038/..." />
                    <Field label="Title" value={manualCiteTitle} onChange={(e) => setManualCiteTitle(e.target.value)} placeholder="Paper title" />
                    <Field label="Authors" value={manualCiteAuthors} onChange={(e) => setManualCiteAuthors(e.target.value)} placeholder="A. Author, B. Author" />
                    <div className="flex items-end gap-1.5">
                      <Field label="Year" value={manualCiteYear} onChange={(e) => setManualCiteYear(e.target.value)} placeholder="2025" />
                      <Button size="compact" variant="secondary" pending={busy === 'citations'} onClick={() => void addManualReference()}>
                        Add
                      </Button>
                    </div>
                  </div>
                </details>
              </div>
            )}
          </div>

          <div className="space-y-2 border-t border-border pt-3">
            <div className="flex items-center justify-between gap-2">
              <h5 className="text-label font-semibold">Review notes</h5>
              <Badge tone={selected.open_annotations > 0 ? 'warning' : 'neutral'}>
                {selected.open_annotations} open
              </Badge>
            </div>
            {selected.annotations.length === 0 && (
              <p className="text-caption text-muted">
                No notes. A note anchors to a section and blocks signoff until resolved.
              </p>
            )}
            <ul className="space-y-2 text-label">
              {selected.annotations.map((a) => (
                <li key={a.id} className="border border-border rounded-control px-3 py-2 space-y-1">
                  <div className="flex items-center gap-2">
                    <Badge tone={a.status === 'open' ? 'warning' : 'success'}>{a.status}</Badge>
                    <span className="text-caption text-muted">{a.anchor} · {a.author}</span>
                  </div>
                  <p>{a.body}</p>
                  {a.status === 'open' && (
                    <div className="flex gap-2">
                      <Button
                        size="compact"
                        pending={busy === `annot-${a.id}`}
                        onClick={() => void resolveAnnotation(a.id, 'addressed')}
                      >
                        Mark addressed
                      </Button>
                      <Button
                        size="compact"
                        variant="ghost"
                        onClick={() => void resolveAnnotation(a.id, 'dismissed')}
                      >
                        Dismiss
                      </Button>
                    </div>
                  )}
                </li>
              ))}
            </ul>
            <form
              className="space-y-2"
              onSubmit={(e) => {
                e.preventDefault();
                void addAnnotation();
              }}
            >
              <div className="flex gap-2">
                <Select
                  label="Annotation section"
                  value={annotationAnchor}
                  onChange={(e) => setAnnotationAnchor(e.target.value)}
                  options={[
                    { value: 'general', label: 'general' },
                    ...selected.manuscript.sections.map((s) => ({ value: s.slug, label: s.title })),
                  ]}
                />
                <Field
                  label="Review note"
                  value={annotationBody}
                  onChange={(e) => setAnnotationBody(e.target.value)}
                  placeholder="What needs attention?"
                  className="flex-1"
                />
                <Button size="compact" type="submit" pending={busy === 'annotate'} disabled={!annotationBody.trim()}>
                  Add note
                </Button>
              </div>
            </form>
          </div>

          <details className="border-t border-border pt-3">
            <summary className="text-label cursor-pointer">Review dimensions</summary>
            <div className="mt-2 space-y-2 text-label">
              <p>{String((selected.manuscript.review as { summary?: unknown }).summary ?? 'No review summary.')}</p>
              <dl className="grid grid-cols-2 sm:grid-cols-3 gap-2">
                {[
                  ['Rigor', 'rigor'],
                  ['Novelty', 'novelty'],
                  ['Grounding', 'grounding'],
                  ['Hygiene', 'hygiene'],
                  ['Reproducibility', 'reproducibility'],
                  ['Mean', 'mean_score'],
                ].map(([label, key]) => (
                  <div key={key}>
                    <dt className="text-muted">{label}</dt>
                    <dd>{typeof (selected.manuscript.review as Record<string, unknown>)[key] === 'number'
                      ? ((selected.manuscript.review as Record<string, number>)[key]).toFixed(2)
                      : 'unmeasured'}</dd>
                  </div>
                ))}
              </dl>
              {Array.isArray((selected.manuscript.review as { critiques?: unknown }).critiques) && (
                <ul className="list-disc pl-5">
                  {((selected.manuscript.review as { critiques: string[] }).critiques).map((c) => (
                    <li key={c}>{c}</li>
                  ))}
                </ul>
              )}
            </div>
          </details>

          {selected.manuscript.artifacts.length > 0 && (
            <div>
              <h5 className="text-label font-semibold mb-1">Artifacts</h5>
              <ul className="space-y-1 text-label">
                {selected.manuscript.artifacts.map((a) => (
                  <li key={a.name} className="flex items-center justify-between gap-2">
                    <span className="font-mono break-all">{a.name}</span>
                    <span className="font-mono text-caption text-muted" title={a.sha256 || 'hash not recorded'}>
                      {a.sha256 ? `${a.sha256.slice(0, 12)}…` : 'hash not recorded'}
                    </span>
                    <Button
                      size="compact"
                      variant="ghost"
                      pending={busy === `download-${a.name}`}
                      onClick={() => void downloadArtifact(a.name)}
                    >
                      download
                    </Button>
                  </li>
                ))}
              </ul>
            </div>
          )}

          {items && items.length >= 2 && (
            <div className="space-y-2 border-t border-border pt-3" data-testid="manuscript-revision-diff">
              <div className="flex flex-wrap items-end justify-between gap-2">
                <div className="flex flex-wrap items-end gap-2">
                  <Select
                    label="Compare against revision"
                    value={diffBaseId}
                    onChange={(e) => setDiffBaseId(e.target.value)}
                    options={[
                      { value: '', label: 'Parent revision (auto)' },
                      ...items
                        .filter((m) => m.id !== selected.manuscript.id)
                        .map((m) => ({ value: m.id, label: `${m.title.slice(0, 32)} (${m.state})` })),
                    ]}
                  />
                  <Button size="compact" variant="secondary" pending={diffBusy} onClick={() => void loadRevisionDiff()}>
                    Compare revisions
                  </Button>
                  <Button size="compact" variant="ghost" onClick={() => setDiffSideBySide((v) => !v)}>
                    {diffSideBySide ? 'Unified view' : 'Side-by-side view'}
                  </Button>
                </div>
              </div>
              {diffReport && (
                <div className="rounded-control border border-border bg-surface p-3 space-y-2 text-caption">
                  <div className="font-mono text-muted">
                    base {diffReport.against_id.slice(0, 12)} → target {diffReport.manuscript_id.slice(0, 12)}
                    {' · '}{diffReport.sections_changed} section(s) changed
                    {diffReport.title_changed ? ' · title changed' : ''}
                    {diffReport.abstract_changed ? ' · abstract changed' : ''}
                    {diffReport.citations_added && diffReport.citations_added.length > 0 ? ` · +${diffReport.citations_added.length} cite(s)` : ''}
                    {diffReport.citations_removed && diffReport.citations_removed.length > 0 ? ` · -${diffReport.citations_removed.length} cite(s)` : ''}
                  </div>
                  {diffReport.title_diff && (
                    <div className="rounded-control border border-border bg-page p-2 font-mono text-caption space-y-0.5">
                      <div className="text-danger-ink">- {diffReport.title_diff.base}</div>
                      <div className="text-success-ink">+ {diffReport.title_diff.current}</div>
                    </div>
                  )}
                  {diffReport.abstract_diff && (
                    <details className="rounded-control border border-border bg-page px-2.5 py-1.5">
                      <summary className="cursor-pointer font-medium text-text">Abstract line diff</summary>
                      <pre className="mt-1.5 p-2 rounded-control bg-surface border border-border overflow-x-auto max-h-40 font-mono text-caption whitespace-pre-wrap">
                        {diffReport.abstract_diff}
                      </pre>
                    </details>
                  )}
                  {diffReport.sections.map((sec) => (
                    <details key={sec.slug} className="rounded-control border border-border bg-page px-2.5 py-1.5">
                      <summary className="cursor-pointer flex items-center justify-between gap-2">
                        <span className="font-medium text-text">{sec.cur_title || sec.base_title || sec.slug}</span>
                        <div className="flex items-center gap-1.5">
                          <span className="font-mono text-muted">
                            {sec.delta_chars >= 0 ? `+${sec.delta_chars}` : sec.delta_chars} chars
                          </span>
                          <Badge tone={sec.status === 'unchanged' ? 'neutral' : 'info'}>{sec.status}</Badge>
                        </div>
                      </summary>
                      {diffSideBySide && (sec.base_excerpt || sec.cur_excerpt) ? (
                        <div className="mt-1.5 grid grid-cols-1 sm:grid-cols-2 gap-2 font-mono text-caption">
                          <pre className="p-2 rounded-control bg-surface border border-border overflow-x-auto max-h-40 whitespace-pre-wrap text-danger-ink">
                            {sec.base_excerpt || '—'}
                          </pre>
                          <pre className="p-2 rounded-control bg-surface border border-border overflow-x-auto max-h-40 whitespace-pre-wrap text-success-ink">
                            {sec.cur_excerpt || '—'}
                          </pre>
                        </div>
                      ) : sec.unified_diff ? (
                        <pre className="mt-1.5 p-2 rounded-control bg-surface border border-border overflow-x-auto max-h-56 font-mono text-caption whitespace-pre-wrap">
                          {sec.unified_diff.split('\n').map((line, idx) => (
                            <span
                              key={idx}
                              className={
                                line.startsWith('+') ? 'block text-success-ink'
                                  : line.startsWith('-') ? 'block text-danger-ink'
                                    : line.startsWith('@@') ? 'block text-info-ink'
                                      : 'block text-label-secondary'
                              }
                            >
                              {line || ' '}
                            </span>
                          ))}
                        </pre>
                      ) : (sec.base_excerpt || sec.cur_excerpt) ? (
                        <div className="mt-1.5 grid grid-cols-1 sm:grid-cols-2 gap-2 font-mono text-caption">
                          <pre className="p-2 rounded-control bg-surface border border-border overflow-x-auto max-h-40 whitespace-pre-wrap">
                            {sec.base_excerpt || '—'}
                          </pre>
                          <pre className="p-2 rounded-control bg-surface border border-border overflow-x-auto max-h-40 whitespace-pre-wrap">
                            {sec.cur_excerpt || '—'}
                          </pre>
                        </div>
                      ) : null}
                    </details>
                  ))}
                </div>
              )}
            </div>
          )}

          <details>
            <summary className="text-label cursor-pointer">Sections</summary>
            <ol className="mt-2 space-y-2 text-label">
              {selected.manuscript.sections.map((s) => (
                <li key={s.slug}>
                  <span className="font-medium">{s.title}</span>
                  <span className="block text-caption text-muted font-mono">{s.slug}</span>
                </li>
              ))}
            </ol>
          </details>
        </article>
      )}

      <details
        className="border-t border-border pt-3"
        onToggle={(e) => {
          if (e.currentTarget.open && formalProofs === null && sessionId) {
            void fetchFormalVerifications(sessionId).then((res) => {
              setFormalProofs(res?.verifications ?? []);
            });
          }
        }}
      >
        <summary className="text-label cursor-pointer font-medium">
          Formal verifications (Lean 4 comparator attestations)
        </summary>
        <div className="mt-2 space-y-2 text-label">
          <div className="flex justify-end">
            <Button
              size="compact"
              variant="ghost"
              pending={busy === 'formal-proofs'}
              onClick={() => void (async () => {
                setBusy('formal-proofs');
                const res = await fetchFormalVerifications(sessionId);
                setFormalProofs(res?.verifications ?? []);
                setBusy(null);
              })()}
            >
              Refresh proofs
            </Button>
          </div>
          {formalProofs && formalProofs.length === 0 && (
            <p className="text-caption text-muted">No Lean 4 formal verifications recorded for this session yet.</p>
          )}
          {formalProofs && formalProofs.length > 0 && (
            <ul className="space-y-1.5">
              {formalProofs.map((fv, idx) => (
                <li key={fv.event_id ?? fv.proof_hash ?? idx} className="border border-border rounded-control px-3 py-2 flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <span className="font-medium">
                      {fv.theorem_names?.length ? fv.theorem_names.join(', ') : `Proof #${fv.event_id ?? idx + 1}`}
                    </span>
                    <span className="block text-caption font-mono text-muted">
                      {fv.proof_hash ? `${fv.proof_hash.slice(0, 16)}…` : 'no hash'}
                      {fv.timestamp ? ` · ${fv.timestamp}` : ''}
                    </span>
                  </div>
                  <Badge tone={fv.verdict === 'live_kernel_proven' || fv.verdict === 'pass' ? 'success' : 'neutral'}>
                    {fv.verdict || 'recorded'}
                  </Badge>
                </li>
              ))}
            </ul>
          )}
        </div>
      </details>
    </section>
  );
}
