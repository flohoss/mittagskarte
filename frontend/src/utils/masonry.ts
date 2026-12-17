export type MasonryItem = {
  aspectRatio: number;
  columnSpan: number;
};

export type MasonryPlacement = {
  x: number;
  y: number;
  width: number;
  height: number;
  columnSpan: number;
};

export type MasonryLayout = {
  placements: MasonryPlacement[];
  height: number;
};

export function aspectRatioOf(width: number | null, height: number | null) {
  if (!width || !height || !Number.isFinite(width) || !Number.isFinite(height)) {
    return 1;
  }
  return width / height;
}

export const DesktopColumns = 6;
export const TabletColumns = 2;

export function columnCountForWidth(width: number) {
  if (!Number.isFinite(width) || width < 560) {
    return 1;
  }
  if (width < 900) {
    return TabletColumns;
  }
  return DesktopColumns;
}

export function columnSpanFor(aspectRatio: number, columnCount: number) {
  if (columnCount >= DesktopColumns) {
    return aspectRatio < 1 ? 2 : 3;
  }
  if (columnCount === TabletColumns) {
    return aspectRatio < 1 ? 1 : 2;
  }
  return 1;
}

export function masonryLayout(items: readonly MasonryItem[], width: number, columnCount: number, gap: number): MasonryLayout {
  const columns = Math.max(1, Math.floor(columnCount));
  const columnWidth = Math.max(0, (width - gap * (columns - 1)) / columns);
  const heights = new Array<number>(columns).fill(0);
  const placements: MasonryPlacement[] = [];

  for (const item of items) {
    const span = Math.min(Math.max(1, Math.floor(item.columnSpan)), columns);
    const itemWidth = columnWidth * span + gap * (span - 1);
    const height = itemWidth / (item.aspectRatio > 0 && Number.isFinite(item.aspectRatio) ? item.aspectRatio : 1);

    let targetColumn = 0;
    let targetY = Number.POSITIVE_INFINITY;
    for (let start = 0; start + span <= columns; start += 1) {
      let y = 0;
      for (let column = start; column < start + span; column += 1) {
        y = Math.max(y, heights[column]);
      }
      if (y < targetY) {
        targetY = y;
        targetColumn = start;
      }
    }

    for (let column = targetColumn; column < targetColumn + span; column += 1) {
      heights[column] = targetY + height + gap;
    }

    placements.push({
      x: targetColumn * (columnWidth + gap),
      y: targetY,
      width: itemWidth,
      height,
      columnSpan: span,
    });
  }

  return {
    placements,
    height: Math.max(0, ...heights) - gap,
  };
}
