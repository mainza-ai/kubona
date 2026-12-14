import { describe, expect, it } from 'vitest';
import {
  MORSE_WIDTH_A,
  dissociationEnergyHartree,
  equilibriumBondDistanceAngstrom,
  morseEnergyHartree,
  morseVisualHeight,
} from './morse';

describe('morse potential single source of truth', () => {
  it('returns physical equilibrium bond lengths for all molecules and H2 default', () => {
    expect(equilibriumBondDistanceAngstrom('LiH')).toBe(1.5957);
    expect(equilibriumBondDistanceAngstrom('BeH2')).toBe(1.33);
    expect(equilibriumBondDistanceAngstrom('H2O')).toBe(0.958);
    expect(equilibriumBondDistanceAngstrom('N2')).toBe(1.098);
    expect(equilibriumBondDistanceAngstrom('CO')).toBe(1.128);
    expect(equilibriumBondDistanceAngstrom('H2')).toBe(0.7414);
    expect(equilibriumBondDistanceAngstrom(null)).toBe(0.7414);
  });

  it('returns physical dissociation energies for all molecules and H2 default', () => {
    expect(dissociationEnergyHartree('LiH')).toBe(0.092);
    expect(dissociationEnergyHartree('BeH2')).toBe(0.085);
    expect(dissociationEnergyHartree('CO')).toBe(0.408);
    expect(dissociationEnergyHartree('N2')).toBe(0.364);
    expect(dissociationEnergyHartree('H2O')).toBe(0.18);
    expect(dissociationEnergyHartree('H2')).toBe(0.174);
    expect(dissociationEnergyHartree(undefined)).toBe(0.174);
  });

  it('computes Morse potential energy and smooth saturating visual height', () => {
    expect(MORSE_WIDTH_A).toBe(1.6);
    const ground = -1.137;
    const de = 0.174;
    expect(morseEnergyHartree(0, 0, de, ground)).toBeCloseTo(ground, 10);
    const stretched = morseEnergyHartree(0.5, 0.2, de, ground);
    expect(stretched).toBeGreaterThan(ground);

    expect(morseVisualHeight(ground - 0.1, ground, de)).toBe(0);
    const h = morseVisualHeight(stretched, ground, de);
    expect(h).toBeGreaterThan(0);
    expect(h).toBeLessThan(1.7);
  });
});
