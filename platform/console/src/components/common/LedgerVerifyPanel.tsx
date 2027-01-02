'use client';

import React, { useState } from 'react';
import { API_BASE, verifyLedger } from '@/lib/api';
import { Button } from '@/components/ui/Button';

const AUDIT_TABLES = ['ledger_events', 'qec_runs', 'manuscripts', 'lab_claims', 'sessions'] as const;

export function LedgerVerifyPanel({ sessionId }: { sessionId: string | null }) {
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ ok: boolean; fault_count?: number; faults?: unknown[]; error?: string } | null>(null);
  const [sqlTable, setSqlTable] = useState<(typeof AUDIT_TABLES)[number]>('ledger_events');
  const [sqlBusy, setSqlBusy] = useState(false);
  const [sqlRows, setSqlRows] = useState<Array<Record<string, unknown>> | null>(null);
  const [sqlError, setSqlError] = useState<string | null>(null);
  const [offlineInfo, setOfflineInfo] = useState<{
    fileName: string;
    bytes: number;
    validSqlite: boolean;
    pageSize: number;
    tablesFound: string[];
  } | null>(null);

  const inspectOfflineDbFile = async (file: File) => {
    const buf = new Uint8Array(await file.slice(0, 65536).arrayBuffer());
    const magic = new TextDecoder('ascii').decode(buf.slice(0, 16));
    const validSqlite = magic.startsWith('SQLite format 3');
    const rawPg = buf.length >= 18 ? (buf[16] << 8) | buf[17] : 0;
    const pageSize = rawPg === 1 ? 65536 : rawPg;
    const textChunk = new TextDecoder('latin1').decode(buf);
    const knownTables = ['ledger_events', 'qec_runs', 'manuscripts', 'lab_claims', 'sessions', 'transparency_checkpoints'];
    const tablesFound = knownTables.filter((t) => textChunk.includes(t));
    setOfflineInfo({
      fileName: file.name,
      bytes: file.size,
      validSqlite,
      pageSize,
      tablesFound,
    });
  };

  const run = async () => {
    setBusy(true);
    setResult(null);
    try {
      setResult(await verifyLedger(sessionId ?? undefined));
    } finally {
      setBusy(false);
    }
  };

  const inspectTable = async (tbl: (typeof AUDIT_TABLES)[number]) => {
    setSqlTable(tbl);
    setSqlBusy(true);
    setSqlError(null);
    try {
      const res = await fetch(`${API_BASE}/api/ledger/sql-readonly`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ table: tbl, limit: 8 }),
      });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = (await res.json()) as { ok?: boolean; rows?: Array<Record<string, unknown>> };
      setSqlRows(Array.isArray(data.rows) ? data.rows : []);
    } catch (err) {
      setSqlError(err instanceof Error ? err.message : 'Read-only SQL explorer unavailable');
      setSqlRows(null);
    } finally {
      setSqlBusy(false);
    }
  };

  return (
    <div className="rounded-card border border-border bg-surface p-4 space-y-3" aria-label="Ledger verification">
      <div className="flex items-center justify-between gap-2">
        <div>
          <div className="text-label font-semibold text-text">Ledger chain verification &amp; Schema-37 Read-Only SQL Explorer</div>
          <p className="text-[12px] text-faint">Server recomputes the hash chain; read-only SQLite audit explorer inspects allowlisted Schema-37 tables.</p>
        </div>
        <button
          type="button"
          onClick={() => void run()}
          disabled={busy}
          className="px-2 py-1 rounded-control-compact bg-fill hover:bg-fill-hover border border-border text-[12px] text-label-secondary disabled:opacity-40"
        >
          {busy ? 'Verifying…' : 'Verify ledger'}
        </button>
      </div>
      {result && (
        <div role="status" className={`p-2 rounded-control-compact text-[12px] font-code border space-y-1.5 ${result.ok ? 'bg-success-wash border-success-edge text-success-ink' : 'bg-danger-wash border-danger-edge text-danger-ink'}`}>
          <div>
            {result.error ? `verification refused: ${result.error}` : result.ok ? 'chain clean (0 faults)' : `${result.fault_count ?? result.faults?.length ?? 0} fault(s) — inspect details below`}
          </div>
          {Array.isArray(result.faults) && result.faults.length > 0 && (
            <ul className="list-disc pl-4 space-y-0.5 text-caption max-h-40 overflow-y-auto">
              {result.faults.slice(0, 20).map((f, idx) => {
                const rec = f && typeof f === 'object' ? (f as Record<string, unknown>) : null;
                const label = rec
                  ? `${rec.event_id != null ? `#${rec.event_id} ` : ''}${String(rec.reason || rec.code || rec.error || JSON.stringify(rec))}`
                  : String(f);
                return <li key={idx} className="break-all">{label}</li>;
              })}
            </ul>
          )}
          {Array.isArray(result.faults) && result.faults.length > 20 && (
            <div className="text-caption text-muted">
              showing 20 of {result.faults.length} faults — export the ledger for the full list
            </div>
          )}
        </div>
      )}

      {/* AUDIT2-14: Strictly Read-Only Schema-37 SQLite Audit Explorer */}
      <div className="border-t border-border pt-2.5 space-y-2" data-testid="blood-bsqlite-explorer">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="font-mono text-caption text-muted">SELECT * FROM</span>
          {AUDIT_TABLES.map((tbl) => (
            <Button
              key={tbl}
              size="compact"
              variant={sqlTable === tbl && sqlRows !== null ? 'primary' : 'secondary'}
              onClick={() => void inspectTable(tbl)}
              disabled={sqlBusy}
              className="font-mono text-caption"
            >
              {tbl}
            </Button>
          ))}
        </div>
        {sqlError && <p className="text-caption font-mono text-warning-ink">{sqlError}</p>}
        {sqlRows && (
          <div className="max-h-44 overflow-auto rounded-control border border-border bg-field p-2 font-mono text-caption text-label-secondary">
            {sqlRows.length === 0 ? (
              <span>0 rows in {sqlTable}</span>
            ) : (
              <pre className="whitespace-pre-wrap break-all">{JSON.stringify(sqlRows, null, 2)}</pre>
            )}
          </div>
        )}
        <div className="flex flex-wrap items-center justify-between gap-2 pt-1.5 border-t border-border/60" data-testid="offline-sqlite-inspector">
          <div className="flex items-center gap-2">
            <span className="text-caption font-mono text-muted">Offline .kubona.db SQLite header check:</span>
            <Button
              size="compact"
              variant="secondary"
              onClick={() => {
                const picker = document.createElement('input');
                picker.type = 'file';
                picker.accept = '.db,.sqlite,.sqlite3';
                picker.onchange = () => {
                  const f = picker.files?.[0];
                  if (f) void inspectOfflineDbFile(f);
                };
                picker.click();
              }}
            >
              Inspect local .kubona.db
            </Button>
          </div>
          {offlineInfo && (
            <span className="font-mono text-caption text-accent-ink">
              {offlineInfo.fileName} ({offlineInfo.bytes} B · {offlineInfo.validSqlite ? `SQLite3 pg=${offlineInfo.pageSize}` : 'invalid header'} · tables: {offlineInfo.tablesFound.join(', ') || 'none'})
            </span>
          )}
        </div>
      </div>
    </div>
  );
}
