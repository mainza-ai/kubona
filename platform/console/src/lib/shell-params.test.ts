import { describe, expect, it } from 'vitest';
import { buildShellSearch, isGalleryView, parseShellParams, tabForSurface } from './shell-params';

describe('Preview Gallery URL state', () => {
  it('parses a gallery widget view only on the gallery tab', () => {
    const parsed = parseShellParams('?surface=proofs&tab=gallery&widget=proofs');
    expect(parsed.surface).toBe('proofs');
    expect(parsed.proofsTab).toBe('gallery');
    expect(parsed.galleryView).toBe('proofs');
  });

  it('ignores a widget parameter on other tabs and invalid values', () => {
    expect(parseShellParams('?surface=proofs&tab=manuscripts&widget=proofs').galleryView).toBe('all');
    expect(parseShellParams('?surface=proofs&tab=gallery&widget=nonsense').galleryView).toBe('all');
    expect(parseShellParams('').galleryView).toBe('all');
  });

  it('round-trips the gallery view through the shell search string', () => {
    expect(buildShellSearch('proofs', 'gallery', 'receipts')).toBe('?surface=proofs&tab=gallery&widget=receipts');
    expect(buildShellSearch('proofs', 'gallery', 'all')).toBe('?surface=proofs&tab=gallery');
    expect(buildShellSearch('proofs', 'manuscripts', 'receipts')).toBe('?surface=proofs&tab=manuscripts');
    expect(parseShellParams(buildShellSearch('proofs', 'gallery', 'states')).galleryView).toBe('states');
  });

  it('exposes the controlled vocabulary', () => {
    for (const view of ['all', 'receipts', 'molecule', 'circuit', 'proofs', 'states', 'spend']) {
      expect(isGalleryView(view)).toBe(true);
    }
    expect(isGalleryView('pills')).toBe(false);
    expect(isGalleryView(null)).toBe(false);
  });

  it('parses the dedicated BioAlign surface and round-trips its search string', () => {
    const parsed = parseShellParams('?surface=bio');
    expect(parsed.surface).toBe('bio');
    expect(buildShellSearch('bio', null)).toBe('?surface=bio');
    expect(tabForSurface('bio', { proofsTab: 'manuscripts', meshTab: 'mesh', arenaView: 'workbench' })).toBeNull();
  });

  it('parses the dedicated Chemistry Studio surface and round-trips its search string', () => {
    const parsed = parseShellParams('?surface=chemistry');
    expect(parsed.surface).toBe('chemistry');
    expect(buildShellSearch('chemistry', null)).toBe('?surface=chemistry');
    expect(tabForSurface('chemistry', { proofsTab: 'manuscripts', meshTab: 'mesh', arenaView: 'workbench' })).toBeNull();
  });

  it('redirects legacy recorder/manifold surfaces to their tabs (G-02)', () => {
    const rec = parseShellParams('?surface=recorder');
    expect(rec.surface).toBe('mesh');
    expect(rec.meshTab).toBe('recorder');
    const man = parseShellParams('?surface=manifold');
    expect(man.surface).toBe('proofs');
    expect(man.proofsTab).toBe('manifold');
  });

  it('redirects the legacy fleet surface to Operations → Fleet (G-01)', () => {
    const parsed = parseShellParams('?surface=fleet');
    expect(parsed.surface).toBe('mesh');
    expect(parsed.meshTab).toBe('fleet');
    // The canonical route is unchanged.
    const canonical = parseShellParams('?surface=mesh&tab=fleet');
    expect(canonical.surface).toBe('mesh');
    expect(canonical.meshTab).toBe('fleet');
  });
});
