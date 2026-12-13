import { describe, expect, it } from 'vitest';
import { modelDrift } from './model-catalogue';

describe('modelDrift (F-34)', () => {
  const live = [
    { id: 'inkling-8bit', provider: 'omlx' },
    { id: 'qwen3-32b', provider: 'omlx' },
    { id: 'nemotron', provider: 'nvidia' },
  ];

  it('flags a model that is not in its provider catalogue', () => {
    expect(modelDrift('omlx', 'inkling-8bt', live)).toBe(true);
  });

  it('accepts a model that is listed', () => {
    expect(modelDrift('omlx', 'inkling-8bit', live)).toBe(false);
  });

  it('does not flag when the catalogue for that provider is unknown', () => {
    expect(modelDrift('strata', 'anything', live)).toBe(false);
  });

  it('does not flag when the probe failed', () => {
    expect(modelDrift('omlx', 'inkling-8bt', live, { omlx: 'timeout' })).toBe(false);
  });

  it('ignores empty ids', () => {
    expect(modelDrift('omlx', '', live)).toBe(false);
  });
});
