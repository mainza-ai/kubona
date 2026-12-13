import { describe, expect, it } from 'vitest';
import {
  cameraShowsAnyObject,
  computeFitCamera,
  contractPlacement,
  DEFAULT_CAMERA,
  dropSpot,
  estimateCardHeight,
  freeSpot,
  getNodeRenderSize,
  layoutBounds,
  readCamera,
  readPositions,
  readSizes,
  totalOverlapArea,
  workbenchPayload,
  zoomCameraAtPoint,
} from './workbench-model';

type Rect = { x: number; y: number; width: number; height: number };

describe('freeSpot placement', () => {
  it('keeps a preferred spot that already fits and snaps to the grid', () => {
    expect(freeSpot({ width: 100, height: 50 }, { x: 13, y: 21 }, [])).toEqual({ x: 16, y: 24 });
  });

  it('walks outward when the preferred spot is occupied', () => {
    const spot = freeSpot({ width: 100, height: 50 }, { x: 0, y: 0 }, [{ x: 0, y: 0, width: 200, height: 100 }]);
    expect(spot).not.toEqual({ x: 0, y: 0 });
  });

  it('clamps to both bounds when every candidate overflows', () => {
    const obstacles: Rect[] = [
      { x: -4000, y: -4000, width: 9000, height: 9000 },
    ];
    const spot = freeSpot({ width: 50, height: 50 }, { x: 100, y: 100 }, obstacles, 8, {
      minX: 10, maxX: 50, minY: 20, maxY: 60,
    });
    expect(spot.x).toBeGreaterThanOrEqual(10);
    expect(spot.x).toBeLessThanOrEqual(50);
    expect(spot.y).toBeGreaterThanOrEqual(20);
    expect(spot.y).toBeLessThanOrEqual(60);
  });

  it('applies single-sided bounds independently', () => {
    const onlyMin = freeSpot({ width: 40, height: 40 }, { x: -100, y: -100 }, [], 8, { minX: 12, minY: 24 });
    expect(onlyMin.x).toBe(12);
    expect(onlyMin.y).toBe(24);
    const onlyMax = freeSpot({ width: 40, height: 40 }, { x: 500, y: 500 }, [], 8, { maxX: 64, maxY: 96 });
    expect(onlyMax.x).toBe(64);
    expect(onlyMax.y).toBe(96);
  });

  it('drops a moved rect through the same search', () => {
    expect(dropSpot({ x: 5, y: 5, width: 80, height: 40 }, [])).toEqual({ x: 8, y: 8 });
  });
});

describe('layout bounds and contracts', () => {
  it('measures an empty layout and a populated layout', () => {
    expect(layoutBounds([])).toMatchObject({ width: 1800, height: 1500 });
    const bounds = layoutBounds([
      { position: { x: 10, y: 20 }, size: { width: 100, height: 50 } },
      { position: { x: -5, y: 40 }, size: { width: 20, height: 10 } },
    ]);
    expect(bounds).toEqual({ x: -5, y: 20, width: 115, height: 50 });
  });

  it('contracts placement around negative and oversized layouts', () => {
    const tiny = contractPlacement([{ position: { x: 0, y: 0 }, size: { width: 10, height: 10 } }], 100);
    expect(tiny.minX).toBeLessThanOrEqual(-400);
    expect(tiny.maxX).toBeGreaterThanOrEqual(1800);
    const huge = contractPlacement([{ position: { x: 5000, y: 5000 }, size: { width: 4000, height: 4000 } }], 0);
    expect(huge.maxX).toBe(9000);
    expect(huge.maxY).toBe(9000);
  });

  it('reports overlap area', () => {
    expect(totalOverlapArea([
      { position: { x: 0, y: 0 }, size: { width: 100, height: 100 } },
      { position: { x: 50, y: 50 }, size: { width: 100, height: 100 } },
      { position: { x: 500, y: 500 }, size: { width: 10, height: 10 } },
    ])).toBe(2500);
  });
});

describe('camera helpers', () => {
  const objects = [{ position: { x: 0, y: 0 }, size: { width: 400, height: 300 } }];

  it('treats an empty or unmeasured viewport as showing everything', () => {
    expect(cameraShowsAnyObject(DEFAULT_CAMERA, { width: 800, height: 600 }, [])).toBe(true);
    expect(cameraShowsAnyObject(DEFAULT_CAMERA, { width: 0, height: 0 }, objects)).toBe(true);
  });

  it('detects visible and off-screen objects, including invalid zoom', () => {
    expect(cameraShowsAnyObject({ x: 0, y: 0, zoom: 1 }, { width: 800, height: 600 }, objects)).toBe(true);
    expect(cameraShowsAnyObject({ x: -10000, y: -10000, zoom: 1 }, { width: 800, height: 600 }, objects)).toBe(false);
    expect(cameraShowsAnyObject({ x: 0, y: 0, zoom: 0 }, { width: 800, height: 600 }, objects)).toBe(true);
  });

  it('fits small, large, minimap and short-viewport boxes', () => {
    expect(computeFitCamera({ x: 0, y: 0, width: 200, height: 100 }, { width: 800, height: 600 }).zoom).toBeLessThanOrEqual(1.15);
    const clamped = computeFitCamera({ x: 0, y: 0, width: 5000, height: 5000 }, { width: 800, height: 600 });
    expect(clamped.zoom).toBeGreaterThanOrEqual(0.25);
    const minimap = computeFitCamera({ x: 0, y: 0, width: 1000, height: 800 }, { width: 900, height: 700 }, { minimapOpen: true });
    expect(minimap.zoom).toBeGreaterThan(0);
    const shortViewport = computeFitCamera({ x: 0, y: 0, width: 400, height: 300 }, { width: 500, height: 300 }, { minimapOpen: true });
    expect(shortViewport.zoom).toBeGreaterThan(0);
    const floored = computeFitCamera({ x: 0, y: 0, width: 1000, height: 5000 }, { width: 2000, height: 800 }, { minZoom: 0.6 });
    expect(floored.zoom).toBe(0.6);
  });

  it('zooms around a focal point and clamps both directions', () => {
    const zoomed = zoomCameraAtPoint({ x: 10, y: 20, zoom: 1 }, 2, { x: 100, y: 100 });
    expect(zoomed.zoom).toBe(2);
    expect(zoomed.x).toBe(-80);
    const clampedHigh = zoomCameraAtPoint({ x: 0, y: 0, zoom: 1 }, 99, { x: 0, y: 0 });
    expect(clampedHigh.zoom).toBe(2.5);
    const clampedLow = zoomCameraAtPoint({ x: 0, y: 0, zoom: 0 }, 0.01, { x: 0, y: 0 });
    expect(clampedLow.zoom).toBe(0.25);
  });

  it('reads camera documents with nested, clamped and invalid shapes', () => {
    expect(readCamera(null)).toEqual(DEFAULT_CAMERA);
    expect(readCamera({ workbench: { camera: { x: 1, y: 2, zoom: 9 } } })).toEqual({ x: 1, y: 2, zoom: 2.5 });
    expect(readCamera({ camera: { x: 1 } })).toEqual(DEFAULT_CAMERA);
    expect(readCamera({ workbench: 'nope' })).toEqual(DEFAULT_CAMERA);
    expect(readCamera({ camera: { x: 1, y: 2, zoom: 0.01 } })).toEqual({ x: 1, y: 2, zoom: 0.25 });
  });

  it('reads positions and sizes defensively', () => {
    expect(readPositions(null)).toEqual({});
    expect(readPositions({ workbench: {} })).toEqual({});
    expect(readPositions({ workbench: { objects: 'x' } })).toEqual({});
    expect(readPositions({
      workbench: {
        objects: {
          a: { x: 1.234, y: 2.345 },
          b: { x: 2e9, y: 0 },
          c: null,
          d: { x: 'nope', y: 1 },
        },
      },
    })).toEqual({ a: { x: 1.23, y: 2.35 } });
    expect(readSizes(null)).toEqual({});
    expect(readSizes({ workbench: { objects: { a: { width: 200, height: 100 }, b: { width: -1, height: 100 }, c: {}, d: { width: 5000, height: 100 } } } })).toEqual({ a: { width: 200, height: 100 } });
  });

  it('round-trips a workbench payload with and without sizes', () => {
    const payload = workbenchPayload({ x: 1.234, y: 2.345, zoom: 1.23456 }, { a: { x: 1, y: 2 }, b: { x: 3, y: 4 } }, { a: { width: 10.005, height: 20 } });
    expect(payload).toMatchObject({ version: 1, camera: { x: 1.23, y: 2.35, zoom: 1.235 } });
    const objects = payload.objects as Record<string, Record<string, number>>;
    expect(objects.a).toEqual({ x: 1, y: 2, width: 10.01, height: 20 });
    expect(objects.b).toEqual({ x: 3, y: 4 });
  });

  it('estimates card and node sizes for every optional block', () => {
    const base = estimateCardHeight({ title: 'T', detail: 'd', factsCount: 1, basis: '', sourcesCount: 0, hasChart: false, hasHero: false, hasCode: false, codeLines: 0, comparisonRows: 0, runsCount: 0, minHeight: 140 });
    expect(base).toBeGreaterThanOrEqual(140);
    const rich = estimateCardHeight({
      title: 'T', detail: 'long detail '.repeat(20), factsCount: 6, basis: 'b', sourcesCount: 3,
      hasChart: true, hasHero: true, hasCode: true, codeLines: 40, comparisonRows: 4, runsCount: 6, minHeight: 0,
    });
    expect(rich).toBeGreaterThan(base);
    const object = {
      title: 'A fairly long card title that wraps to more than one line of text',
      detail: 'detail text that is long enough to wrap across several lines of the card body',
      facts: [{ label: 'a', value: '1' }, { label: 'b', value: '2' }, { label: 'c', value: '3' }],
      size: { width: 320, height: 210 },
      chart: undefined,
      meta: { hero: { value: 'hero', label: 'Hero' } },
    };
    expect(getNodeRenderSize(object, 'standard')).toEqual({ width: 320, height: 210 });
    const overview = getNodeRenderSize(object, 'overview');
    expect(overview.width).toBe(320);
    expect(overview.height).toBeGreaterThanOrEqual(112);
    const explicit = getNodeRenderSize(object, 'overview', { width: 500, height: 400 });
    expect(explicit).toEqual({ width: 500, height: 400 });
    const chartOverview = getNodeRenderSize({ ...object, meta: {}, chart: { kind: 'line' } as never }, 'overview');
    expect(chartOverview.height).toBeGreaterThan(overview.height);
  });
});
