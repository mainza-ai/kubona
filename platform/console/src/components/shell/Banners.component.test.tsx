import { describe, expect, it } from 'vitest';
import { describeCreateFailure } from './Banners';

describe('Banners helpers (H-03)', () => {
  it('never reports success when createSession returned null', () => {
    expect(describeCreateFailure({ id: 's1' } as never, null)).toBeNull();
    expect(describeCreateFailure(null, new Error('offline'))).toContain('offline');
    const detail = describeCreateFailure(null, null) ?? '';
    expect(detail).toContain('nothing was created');
    expect(detail).toContain('failed');
  });
});
