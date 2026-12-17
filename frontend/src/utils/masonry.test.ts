import { describe, expect, it } from 'vitest';
import { aspectRatioOf, columnCountForWidth, columnSpanFor, masonryLayout } from './masonry';

describe('aspectRatioOf', () => {
  it('falls back to a square ratio for missing or invalid dimensions', () => {
    expect(aspectRatioOf(null, null)).toBe(1);
    expect(aspectRatioOf(0, 1200)).toBe(1);
    expect(aspectRatioOf(Number.NaN, 1200)).toBe(1);
    expect(aspectRatioOf(600, Number.POSITIVE_INFINITY)).toBe(1);
  });

  it('keeps the natural ratio of long menus so tiles are never cropped', () => {
    expect(aspectRatioOf(1200, 4800)).toBe(0.25);
    expect(aspectRatioOf(2560, 1440)).toBeCloseTo(1.78);
  });
});

describe('columnCountForWidth', () => {
  it('uses a single column on phones and grows conservatively on desktop', () => {
    expect(columnCountForWidth(400)).toBe(1);
    expect(columnCountForWidth(Number.NaN)).toBe(1);
    expect(columnCountForWidth(600)).toBe(2);
    expect(columnCountForWidth(1440)).toBe(2);
    expect(columnCountForWidth(1600)).toBe(3);
  });
});

describe('columnSpanFor', () => {
  it('lets landscape menus span more columns than portrait menus', () => {
    expect(columnSpanFor(0.4, 3)).toBe(1);
    expect(columnSpanFor(1.7, 3)).toBe(2);
    expect(columnSpanFor(1.7, 1)).toBe(1);
  });
});

describe('masonryLayout', () => {
  it('stacks portrait menus into a single column below each other', () => {
    const layout = masonryLayout(
      [
        { aspectRatio: 0.5, columnSpan: 1 },
        { aspectRatio: 0.5, columnSpan: 1 },
      ],
      400,
      1,
      10
    );

    expect(layout.placements.map((placement) => [placement.x, placement.y])).toEqual([
      [0, 0],
      [0, 810],
    ]);
    expect(layout.height).toBe(1610);
  });

  it('places the next tile in the shortest column', () => {
    const layout = masonryLayout(
      [
        { aspectRatio: 0.5, columnSpan: 1 },
        { aspectRatio: 0.5, columnSpan: 1 },
        { aspectRatio: 0.5, columnSpan: 1 },
      ],
      410,
      2,
      10
    );

    expect(layout.placements.map((placement) => [placement.x, placement.y])).toEqual([
      [0, 0],
      [210, 0],
      [0, 410],
    ]);
  });

  it('gives landscape menus the full row width when they span all columns', () => {
    const layout = masonryLayout([{ aspectRatio: 2, columnSpan: 2 }], 410, 2, 10);

    expect(layout.placements[0]).toMatchObject({ x: 0, width: 410, height: 205 });
  });

  it('drops a spanning tile below the columns it bridges', () => {
    const layout = masonryLayout(
      [
        { aspectRatio: 0.5, columnSpan: 1 },
        { aspectRatio: 0.5, columnSpan: 1 },
        { aspectRatio: 2, columnSpan: 2 },
      ],
      630,
      3,
      10
    );

    const [first, , spanning] = layout.placements;
    expect(spanning.y).toBeGreaterThan(first.y);
    expect(spanning.width).toBeGreaterThan(first.width);
  });
});
