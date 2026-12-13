/**
 * Shared scientific number and uncertainty formatter (P5.0 / P5.1).
 *
 * Replaces ad-hoc `.toFixed(...)` calls across console surfaces with consistent,
 * finite-checked, unit-bearing output suitable for `font-mono tabular-nums`.
 */

export function isFiniteNumber(v: unknown): v is number {
  return typeof v === 'number' && Number.isFinite(v);
}

/** Format an energy in Hartree (Ha) with fixed 5 decimals (or em-dash when unavailable). */
export function formatEnergyHa(v: unknown, decimals = 5): string {
  if (!isFiniteNumber(v)) return '—';
  return `${v.toFixed(decimals)} Ha`;
}

/** Format an energy discrepancy in millihartree (mHa) with optional ± uncertainty. */
export function formatDeltaMHa(delta: unknown, ci95?: unknown, decimals = 2): string {
  if (!isFiniteNumber(delta)) return '—';
  const sign = delta > 0 ? '+' : '';
  const base = `${sign}${delta.toFixed(decimals)}`;
  if (isFiniteNumber(ci95)) {
    return `${base} ± ${Math.abs(ci95).toFixed(decimals)} mHa`;
  }
  return `${base} mHa`;
}

/** Format a logical error rate (LER) using scientific notation below 1e-3. */
export function formatLER(v: unknown): string {
  if (!isFiniteNumber(v) || v < 0) return '—';
  if (v === 0) return '0.0000';
  if (v < 1e-3) return v.toExponential(2);
  return v.toFixed(4);
}

/** Format a confidence interval `[low, high]` with optional confidence level label. */
export function formatCI(low: unknown, high: unknown, level?: unknown): string {
  if (!isFiniteNumber(low) || !isFiniteNumber(high)) return '—';
  const body = `[${formatLER(low)}, ${formatLER(high)}]`;
  if (isFiniteNumber(level) && level > 0 && level < 1) {
    return `${body} (${Math.round(level * 100)}% CI)`;
  }
  return body;
}

/** Format a probability or ratio in [0, 1] as a percentage. */
export function formatPercent(ratio: unknown, decimals = 1): string {
  if (!isFiniteNumber(ratio)) return '—';
  return `${(ratio * 100).toFixed(decimals)}%`;
}

/** Format a finite number with fixed decimal places (em-dash when unavailable). */
export function formatDecimal(v: unknown, decimals = 2): string {
  if (!isFiniteNumber(v)) return '—';
  return v.toLocaleString('en-US', { minimumFractionDigits: decimals, maximumFractionDigits: decimals });
}

/** Format USD spend with 2 decimals (4 decimals for sub-cent nonzero amounts). */
export function formatUSD(usd: unknown): string {
  if (!isFiniteNumber(usd)) return '—';
  if (usd > 0 && usd < 0.01) return `$${usd.toFixed(4)}`;
  return `$${usd.toFixed(2)}`;
}
