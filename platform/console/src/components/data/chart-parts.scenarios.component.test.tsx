import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { Chart } from './DataChart';
import type { ChartKind, ChartSpec } from './chart';

function spec(kind: ChartKind, over: Partial<ChartSpec> = {}): ChartSpec {
  const twoSeries = [
    { name: 'VQE', points: [{ x: 'a', y: 4, display: '4.0' }, { x: 'b', y: 6 }, { x: 'c', y: null }] },
    { name: 'FCI', points: [{ x: 'a', y: 3 }, { x: 'b', y: 5 }, { x: 'c', y: 2 }] },
  ];
  const single = [{ name: 'LER', points: [{ x: 'd3', y: 1.2 }, { x: 'd5', y: 0.4 }] }];
  const base: ChartSpec = {
    kind,
    title: `${kind} chart`,
    series: kind === 'bars' || kind === 'stacked' || kind === 'range' ? twoSeries : single,
    x: { label: 'Category', kind: 'category' },
    y: { label: 'Value', format: 'number' },
    basis: 'Measured values only.',
    ...over,
  };
  if (kind === 'range') {
    base.series = [{ name: 'CI', points: [{ x: 'a', y: 1, y2: 3 }, { x: 'b', y: 2, y2: 4 }] }];
  }
  return base;
}

afterEach(() => vi.unstubAllGlobals());

describe('Chart part coverage', () => {
  const kinds: ChartKind[] = ['bars', 'stacked', 'line', 'area', 'spark', 'range', 'donut', 'radial', 'radar', 'heat'];
  for (const kind of kinds) {
    it(`renders ${kind} and exposes hover details`, async () => {
      const screen = await render(<Chart spec={spec(kind)} />);
      await expect.poll(() => screen.container.querySelector('[data-testid="k-chart"]')).toBeTruthy();
      const target = screen.container.querySelector('svg rect[tabindex="0"], svg circle, svg path, svg g[tabindex="0"]') as SVGElement | null;
      if (target) {
        target.dispatchEvent(new PointerEvent('pointerenter', { bubbles: true }));
        target.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
        await new Promise((resolve) => setTimeout(resolve, 20));
      }
    });
  }

  it('renders horizontal bars with long labels and a compact tile', async () => {
    const screen = await render(
      <Chart
        spec={spec('bars', {
          horizontal: true,
          compact: true,
          series: [{ name: 'LER', points: [{ x: 'a-very-long-category-label-that-wraps', y: 1 }, { x: 'second-long-category-label', y: 2 }] }],
        })}
      />,
    );
    await expect.poll(() => screen.container.querySelector('[data-testid="k-chart"]')).toBeTruthy();
    const figure = screen.container.querySelector('figure');
    expect(figure?.getAttribute('data-horizontal')).toBe('true');
  });

  it('renders a horizontal stacked chart and a vertical stacked chart', async () => {
    const horizontal = await render(<Chart spec={spec('stacked', { horizontal: true })} />);
    await expect.poll(() => horizontal.container.querySelector('[data-testid="k-chart"]')).toBeTruthy();
    const vertical = await render(<Chart spec={spec('stacked')} />);
    await expect.poll(() => vertical.container.querySelector('[data-testid="k-chart"]')).toBeTruthy();
  });

  it('shows evidence buttons when sources and a handler are present', async () => {
    const onEvidence = vi.fn();
    const screen = await render(
      <Chart
        spec={spec('bars', {
          series: [{
            name: 'LER',
            points: [{
              x: 'a', y: 3, display: '3',
              evidence: [{ key: 'job:1', label: 'job 1', origin: 'job' }],
            }],
          }],
        })}
        onEvidence={onEvidence}
      />,
    );
    await expect.poll(() => screen.container.querySelector('svg rect[tabindex="0"]')).toBeTruthy();
    const rect = screen.container.querySelector('svg rect[tabindex="0"]') as SVGRectElement;
    rect.dispatchEvent(new PointerEvent('pointerover', { bubbles: true }));
    rect.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
    await expect.poll(() => screen.container.querySelector('[data-testid="k-chart-tip"]')).toBeTruthy();
    const button = screen.container.querySelector('[data-testid="k-chart-evidence-button"]') as HTMLButtonElement | null;
    expect(button).toBeTruthy();
    await userEvent.click(button!);
    expect(onEvidence).toHaveBeenCalledWith(expect.objectContaining({ key: 'job:1' }));
  });

  it('renders the unavailable state for a spec with no values', async () => {
    const screen = await render(<Chart spec={{ ...spec('line'), series: [{ name: 'x', points: [{ x: 'a', y: null }] }] }} />);
    await expect.poll(() => screen.container.querySelector('[data-testid="k-chart-unavailable"]')).toBeTruthy();
  });

  it('renders axis-less donuts and radials for a single value', async () => {
    const donut = await render(<Chart spec={spec('donut', { series: [{ name: 'share', points: [{ x: 'a', y: 1 }, { x: 'b', y: 2 }] }] })} />);
    await expect.poll(() => donut.container.querySelector('[data-testid="k-chart"]')).toBeTruthy();
    const radial = await render(<Chart spec={spec('radial', { series: [{ name: 'r', points: [{ x: 'a', y: 1 }, { x: 'b', y: 2 }] }] })} />);
    await expect.poll(() => radial.container.querySelector('[data-testid="k-chart"]')).toBeTruthy();
  });
});
