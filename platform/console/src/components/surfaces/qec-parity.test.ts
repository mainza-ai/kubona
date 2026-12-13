import { describe, expect, it } from 'vitest';
import { cssOrthogonal, gf2Rank, parseParityMatrix } from './QecDiscoveryStudio';

// F-05: the CSS editor's live algebra is the same check the submit path uses.
describe('CSS parity helpers', () => {
  const steane = '[[1,0,1,0,1,0,1],[0,1,1,0,0,1,1],[0,0,0,1,1,1,1]]';
  it('accepts the Steane CSS pair and derives [[7,1]]', () => {
    const hx = parseParityMatrix(steane);
    const hz = parseParityMatrix(steane);
    expect(cssOrthogonal(hx, hz)).toBe(true);
    expect(gf2Rank(hx)).toBe(3);
    expect(7 - gf2Rank(hx) - gf2Rank(hz)).toBe(1);
  });
  it('rejects a non-orthogonal pair', () => {
    const hx = parseParityMatrix('[[1,1]]');
    const hz = parseParityMatrix('[[1,0]]');
    expect(cssOrthogonal(hx, hz)).toBe(false);
  });
  it('ignores malformed JSON instead of throwing', () => {
    expect(parseParityMatrix('not json')).toEqual([]);
    expect(parseParityMatrix('{"a":1}')).toEqual([]);
  });
});
