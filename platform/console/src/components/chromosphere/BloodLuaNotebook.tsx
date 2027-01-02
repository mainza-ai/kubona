'use client';

/**
 * Safe `@budget`-Sandboxed Blood `pkg/lua` Scientific Notebook Cell + `pkg/math/tex` SVG Renderer
 * (`PUB-01` / `PUB-05`). Runs strictly inside Blood's 50,000-instruction / 256 KiB memory sandbox.
 */

import React, { useEffect, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import {
  evalBloodLuaNotebook,
  probeBloodVisualCapability,
  renderBloodTexSvg,
  type BloodLuaEvalResult,
} from '@/lib/blood-visual';

const PRESET_CELLS = [
  {
    label: 'H2 Correlation Energy (mHa)',
    code: 'return (rhf_ha - fci_ha) * 1000.0',
    tex: 'E_{\\text{corr}} = (E_{\\text{RHF}} - E_{\\text{FCI}}) \\times 10^3 \\text{ mHa}',
  },
  {
    label: 'Chemical Accuracy Gate Check',
    code: 'local err = math.abs((-1.1369 - fci_ha) * 1000.0); return err',
    tex: '|E_{\\text{VQE}} - E_{\\text{FCI}}| \\le 1.6\\text{ mHa}',
  },
  {
    label: 'BB-[[72,12,6]] Encoding Rate',
    code: 'local n, k, d = 72, 12, 6; return (k * d * d) / n',
    tex: '\\text{FOM} = \\frac{k \\cdot d^2}{n} = \\frac{12 \\cdot 36}{72} = 6.0',
  },
];

export default function BloodLuaNotebook({
  fciHa = -1.137306,
  rhfHa = -1.116999,
}: {
  fciHa?: number;
  rhfHa?: number;
}) {
  const [supported, setSupported] = useState<boolean>(false);
  const [code, setCode] = useState<string>(PRESET_CELLS[0].code);
  const [tex, setTex] = useState<string>(PRESET_CELLS[0].tex);
  const [luaRes, setLuaRes] = useState<BloodLuaEvalResult | null>(null);
  const [texSvg, setTexSvg] = useState<string>('');
  const [busy, setBusy] = useState<boolean>(false);
  const [err, setErr] = useState<string>('');

  useEffect(() => {
    let active = true;
    void probeBloodVisualCapability().then((ok) => {
      if (active) setSupported(ok);
    });
    return () => {
      active = false;
    };
  }, []);

  if (!supported) return null;

  const runCell = async () => {
    setBusy(true);
    setErr('');
    try {
      const [res, eq] = await Promise.all([
        evalBloodLuaNotebook(code, fciHa, rhfHa),
        renderBloodTexSvg(tex, 18, true).catch(() => null),
      ]);
      setLuaRes(res);
      if (eq?.svg) setTexSvg(eq.svg);
    } catch (e) {
      setErr(e instanceof Error ? e.message : 'Blood Lua execution failed');
    } finally {
      setBusy(false);
    }
  };

  return (
    <section
      className="chromo-optical-bench p-4 space-y-3"
      data-testid="blood-lua-notebook"
      aria-label="Blood Sandboxed Lua Scientific Notebook and TeX Typesetter"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="text-body-strong font-semibold text-text">
            Blood Sandboxed Scientific Cell (`pkg/lua` + `pkg/math/tex`)
          </h3>
          <Badge tone="info">@budget 50k ops · 256 KiB cap</Badge>
        </div>
        <div className="flex flex-wrap gap-1.5">
          {PRESET_CELLS.map((p) => (
            <Button
              key={p.label}
              size="compact"
              variant="ghost"
              onClick={() => {
                setCode(p.code);
                setTex(p.tex);
              }}
            >
              {p.label}
            </Button>
          ))}
        </div>
      </div>

      <div className="grid grid-cols-1 lg:grid-cols-2 gap-3">
        <div className="space-y-1.5">
          <label className="block text-caption font-mono text-muted" htmlFor="blood-lua-code">
            Lua 5.4 Expression (`fci_ha={fciHa.toFixed(6)}`, `rhf_ha={rhfHa.toFixed(6)}`)
          </label>
          <textarea
            id="blood-lua-code"
            value={code}
            onChange={(e) => setCode(e.target.value)}
            rows={3}
            className="w-full rounded-control border border-border bg-field px-3 py-2 font-mono text-[12px] text-text focus:border-accent focus:outline-none"
          />
        </div>
        <div className="space-y-1.5">
          <label className="block text-caption font-mono text-muted" htmlFor="blood-tex-expr">
            Pure-Blood TeXbook Appendix G Equation (`pkg/math/tex`)
          </label>
          <textarea
            id="blood-tex-expr"
            value={tex}
            onChange={(e) => setTex(e.target.value)}
            rows={3}
            className="w-full rounded-control border border-border bg-field px-3 py-2 font-mono text-[12px] text-text focus:border-accent focus:outline-none"
          />
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-3">
        <Button size="compact" variant="primary" onClick={runCell} disabled={busy}>
          {busy ? 'Evaluating…' : 'Run Blood Lua + Typeset TeX'}
        </Button>
        {luaRes && (
          <div className="flex flex-wrap items-center gap-2 font-mono text-[12px]">
            <Badge tone="success">Result: {luaRes.result}</Badge>
            <span className="text-muted">engine={luaRes.engine}</span>
          </div>
        )}
        {err && <span className="text-caption text-danger-ink font-mono">{err}</span>}
      </div>

      {texSvg && (
        <div
          className="rounded-card border border-border bg-canvas p-3 overflow-x-auto"
          data-testid="blood-tex-svg-output"
          // SVG is generated purely server-side by Blood `pkg/math/tex` with XML escaping.
          dangerouslySetInnerHTML={{ __html: texSvg }}
        />
      )}
    </section>
  );
}
