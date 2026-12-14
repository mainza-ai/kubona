import { describe, expect, it } from 'vitest';
import {
  formatCI,
  formatDecimal,
  formatDeltaMHa,
  formatEnergyHa,
  formatLER,
  formatPercent,
  formatUSD,
} from './format-science';

describe('format-science shared scientific formatter', () => {
  it('formats Hartree energies and rejects NaN/null safely', () => {
    expect(formatDecimal(1.234)).toBe('1.23');
    expect(formatDecimal(undefined)).toBe('—');
    expect(formatEnergyHa(-1.13727)).toBe('-1.13727 Ha');
    expect(formatEnergyHa(Number.NaN)).toBe('—');
    expect(formatEnergyHa(null)).toBe('—');
  });

  it('formats mHa deltas with optional ± CI', () => {
    expect(formatDeltaMHa(0.048, 0.12)).toBe('+0.05 ± 0.12 mHa');
    expect(formatDeltaMHa(-1.515, 2.28)).toBe('-1.51 ± 2.28 mHa');
    expect(formatDeltaMHa(0.5)).toBe('+0.50 mHa');
    expect(formatDeltaMHa(undefined)).toBe('—');
  });

  it('switches LER to scientific notation below 1e-3 and formats CIs', () => {
    expect(formatLER(0)).toBe('0.0000');
    expect(formatLER(0.01234)).toBe('0.0123');
    expect(formatLER(2.5e-4)).toBe('2.50e-4');
    expect(formatLER(-0.1)).toBe('—');
    expect(formatCI(0.001, 0.003, 0.99)).toBe('[0.0010, 0.0030] (99% CI)');
    expect(formatCI(0.001, 0.003)).toBe('[0.0010, 0.0030]');
    expect(formatCI(null, 0.003)).toBe('—');
  });

  it('formats ratios and USD spend consistently', () => {
    expect(formatPercent(0.9412)).toBe('94.1%');
    expect(formatPercent(undefined)).toBe('—');
    expect(formatUSD(3.2)).toBe('$3.20');
    expect(formatUSD(0.0025)).toBe('$0.0025');
    expect(formatUSD(0)).toBe('$0.00');
    expect(formatUSD(null)).toBe('—');
  });
});
