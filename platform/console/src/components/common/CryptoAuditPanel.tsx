'use client';

import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  fetchCryptoAuditReports,
  fetchCryptoPolicyPosture,
  type CryptoAuditReportsResponse,
  type CryptoPolicyPosture,
} from '@/domain/cryptoAudit';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';

const SEVERITY_TONE: Record<string, 'danger' | 'warning' | 'info' | 'neutral'> = {
  critical: 'danger',
  high: 'danger',
  medium: 'warning',
  low: 'info',
  info: 'neutral',
};

export function CryptoAuditPanel() {
  const [posture, setPosture] = useState<CryptoPolicyPosture | null>(null);
  const [reports, setReports] = useState<CryptoAuditReportsResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const [policy, reportList] = await Promise.all([
        fetchCryptoPolicyPosture(),
        fetchCryptoAuditReports(),
      ]);
      setPosture(policy);
      setReports(reportList);
      if (!policy) setError('Crypto policy/CBOM posture is unavailable (the daemon may lack the contract files).');
    } catch (err) {
      setError(`Crypto audit data unavailable: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    const timer = setTimeout(() => { void load(); }, 0);
    return () => clearTimeout(timer);
  }, [load]);

  const latest = reports?.latest ?? null;
  const cbom = posture?.cbom;
  const findings = latest?.findings ?? [];
  const quantumEntries = useMemo(
    () => Object.entries(cbom?.quantum_status ?? {}).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])),
    [cbom],
  );

  const downloadLatest = () => {
    if (!latest) return;
    try {
      const blob = new Blob([JSON.stringify(latest, null, 2)], { type: 'application/json' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `${latest.report_id || 'crypto-audit'}.json`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
    } catch (err) {
      setError(`Download failed: ${err instanceof Error ? err.message : String(err)}`);
    }
  };

  return (
    <div className="rounded-row border border-border bg-card p-3 space-y-3" aria-label="Crypto audit and policy posture">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <div className="text-label font-semibold text-text">Crypto policy &amp; advisory audit posture</div>
          <p className="text-caption text-muted">
            Deterministic scanner/CLI/MCP evidence only; advisory engineering assessment, never a certification or compliance guarantee.
          </p>
        </div>
        <Button size="compact" variant="secondary" pending={loading} onClick={() => void load()}>
          Refresh posture
        </Button>
      </div>

      {error && <p role="alert" className="text-caption text-danger-ink">{error}</p>}

      {posture && posture.policy && posture.cbom && (
        <div className="grid grid-cols-1 md:grid-cols-2 gap-2 text-caption">
          <div className="rounded-row border border-border bg-surface p-2.5 space-y-1.5">
            <div className="font-semibold text-text">Policy pack</div>
            <div className="font-code text-muted break-all">{posture.policy.policy_sha256}</div>
            <div className="space-y-1">
              {Object.entries(posture.policy.approved).map(([group, algs]) => (
                <div key={group} className="flex flex-wrap gap-1 items-center">
                  <span className="text-muted">{group}:</span>
                  {algs.map((alg) => (
                    <Badge key={alg} tone="success">{alg}</Badge>
                  ))}
                </div>
              ))}
            </div>
            <div className="text-muted">
              <span className="font-semibold text-text">forbidden:</span> {posture.policy.forbidden.join(', ') || '—'}
            </div>
            <div className="text-muted">
              <span className="font-semibold text-text">metadata required:</span> {posture.policy.metadata_required.join(', ') || '—'}
            </div>
            {posture.policy.migration_targets && Object.keys(posture.policy.migration_targets).length > 0 && (
              <div className="text-muted font-code">
                {Object.entries(posture.policy.migration_targets).map(([k, v]) => `${k}=${v}`).join(' · ')}
              </div>
            )}
          </div>

          <div className="rounded-row border border-border bg-surface p-2.5 space-y-1.5">
            <div className="font-semibold text-text">
              CBOM posture {cbom?.available ? `· ${cbom.component_count} tracked asset(s)` : ''}
            </div>
            {cbom?.available ? (
              <>
                <div className="flex flex-wrap gap-1.5">
                  {quantumEntries.map(([status, count]) => (
                    <Badge key={status} tone={status === 'quantum-vulnerable' ? 'danger' : status === 'hybrid' || status === 'pq' ? 'success' : 'info'}>
                      {status}: {count}
                    </Badge>
                  ))}
                </div>
                {cbom.spec_version && (
                  <div className="font-code text-muted">CycloneDX {cbom.spec_version} · {cbom.bom_format}</div>
                )}
                <div className="max-h-40 overflow-auto rounded-chip border border-border">
                  <table className="w-full text-caption">
                    <thead className="text-muted">
                      <tr>
                        <th className="text-left p-1">asset</th>
                        <th className="text-left p-1">type</th>
                        <th className="text-left p-1">quantum status</th>
                      </tr>
                    </thead>
                    <tbody>
                      {cbom.assets.slice(0, 40).map((asset) => (
                        <tr key={asset.ref || asset.name} className="border-t border-border">
                          <td className="p-1 font-code text-text">{asset.name}</td>
                          <td className="p-1 text-muted">{asset.asset_type || '—'}{asset.primitive ? ` / ${asset.primitive}` : ''}</td>
                          <td className="p-1 text-muted">{asset.quantum_status}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </>
            ) : (
              <p className="text-warning-ink">{cbom?.error || 'CBOM file not mounted on the daemon.'}</p>
            )}
          </div>
        </div>
      )}

      <div className="rounded-row border border-border bg-surface p-2.5 space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="font-semibold text-text text-caption">Latest stored audit report</div>
          {latest && (
            <div className="flex items-center gap-1.5">
              <Badge tone={latest.signature_verified ? 'success' : 'neutral'}>
                {latest.signature_verified ? 'dual-signature verified' : latest.signed ? 'signature unverified' : 'unsigned'}
              </Badge>
              <Button size="compact" variant="secondary" onClick={downloadLatest}>Download JSON</Button>
            </div>
          )}
        </div>
        {reports === null ? (
          <p className="text-caption text-muted">
            Stored reports require a signed-in session or operator token. Policy and CBOM posture above remain readable.
          </p>
        ) : !latest ? (
          <p className="text-caption text-muted">
            No audit reports stored yet. Run <code className="font-code">scripts/crypto-audit-agent.py</code> and upload via its <code className="font-code">--upload-url</code> option.
          </p>
        ) : (
          <>
            <div className="flex flex-wrap gap-2 text-caption font-code text-muted">
              <span>id {latest.report_id}</span>
              <span>sha256 {latest.report_sha256.slice(0, 16)}…</span>
              {latest.signature_kid && <span>kid {latest.signature_kid}</span>}
              {latest.ledger_event_id !== undefined && <span>ledger #{latest.ledger_event_id}</span>}
              {latest.summary && (
                <span>
                  critical {latest.summary.critical ?? 0} · high {latest.summary.high ?? 0} · medium {latest.summary.medium ?? 0} · low {latest.summary.low ?? 0} · gaps {latest.summary.coverage_gaps ?? 0}
                </span>
              )}
            </div>
            {latest.cbom_diff && (
              <div className="text-caption text-muted">
                CBOM diff: discovered [{latest.cbom_diff.discovered_algorithms?.join(', ') || '—'}]
                {' · '}unregistered [{latest.cbom_diff.unregistered_in_cbom?.join(', ') || 'none'}]
              </div>
            )}
            {findings.length === 0 ? (
              <p className="text-caption text-muted">No findings for the scanned patterns. This is not proof of cryptographic safety.</p>
            ) : (
              <div className="max-h-64 overflow-auto rounded-chip border border-border">
                <table className="w-full text-caption">
                  <thead className="text-muted">
                    <tr>
                      <th className="text-left p-1">id</th>
                      <th className="text-left p-1">severity</th>
                      <th className="text-left p-1">rule</th>
                      <th className="text-left p-1">location</th>
                      <th className="text-left p-1">remediation</th>
                    </tr>
                  </thead>
                  <tbody>
                    {findings.map((f) => (
                      <tr key={f.id} className="border-t border-border align-top">
                        <td className="p-1 font-code text-text">{f.id}</td>
                        <td className="p-1">
                          <Badge tone={SEVERITY_TONE[f.severity] ?? 'info'}>{f.severity}</Badge>
                        </td>
                        <td className="p-1 font-code text-text">{f.rule_id}</td>
                        <td className="p-1 font-code text-muted">{f.location.file}:{f.location.line ?? '?'}</td>
                        <td className="p-1 text-muted">{f.remediation || '—'}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
            {latest.coverage_gaps && latest.coverage_gaps.length > 0 && (
              <details className="text-caption text-muted">
                <summary className="cursor-pointer">Coverage gaps ({latest.coverage_gaps.length})</summary>
                <ul className="mt-1 list-disc pl-5">
                  {latest.coverage_gaps.slice(0, 20).map((gap) => <li key={gap}>{gap}</li>)}
                </ul>
              </details>
            )}
          </>
        )}
      </div>
    </div>
  );
}
