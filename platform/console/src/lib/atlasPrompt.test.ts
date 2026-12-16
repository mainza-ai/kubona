import { describe, it, expect } from 'vitest';
import { defaultAtlasLensPrompt } from './atlasPrompt';

describe('defaultAtlasLensPrompt', () => {
  it('embeds the target system in the canonical prompt preview', () => {
    const prompt = defaultAtlasLensPrompt('H2');
    expect(prompt).toContain('crystalline H2 quantum potential energy landscape');
    expect(prompt).toContain('6500K recessed lighting');
    expect(prompt).toContain('floor-to-ceiling quartz observation windows');
  });

  it('falls back to No target for blank input', () => {
    expect(defaultAtlasLensPrompt('  ')).toContain('crystalline No target quantum');
  });
});
