<script setup lang="ts">
import { computed, useTemplateRef } from 'vue';
import { useElementSize } from '@vueuse/core';
import type { MenuRecord } from '../../models/restaurant';
import { backendClient } from '../../services/backendClient';
import { getMenuDimensions } from '../../utils/menu';
import { aspectRatioOf, columnCountForWidth, columnSpanFor, masonryLayout } from '../../utils/masonry';

const props = defineProps<{
  menus: readonly MenuRecord[];
}>();

const container = useTemplateRef<HTMLElement>('container');
const { width: containerWidth } = useElementSize(container);
const gap = 12;

const dateFormatter = new Intl.DateTimeFormat('de-DE', { dateStyle: 'medium' });
const timeFormatter = new Intl.DateTimeFormat('de-DE', { timeStyle: 'short' });

type MenuTile = {
  menu: MenuRecord;
  previewUrl: string;
  fullUrl: string;
  width: number | null;
  height: number | null;
  aspectRatio: number;
};

const tiles = computed<MenuTile[]>(() =>
  props.menus.map((menu) => {
    const { width, height } = getMenuDimensions(menu);
    return {
      menu,
      previewUrl: backendClient.getMenuPreviewUrl(menu) ?? backendClient.getMenuFileUrl(menu),
      fullUrl: backendClient.getMenuFileUrl(menu),
      width,
      height,
      aspectRatio: aspectRatioOf(width, height),
    };
  })
);

const columnCount = computed(() => columnCountForWidth(containerWidth.value));

const layout = computed(() => {
  const items = tiles.value.map((tile) => ({
    aspectRatio: tile.aspectRatio,
    columnSpan: columnSpanFor(tile.aspectRatio, columnCount.value),
  }));

  return masonryLayout(items, containerWidth.value, columnCount.value, gap);
});

const positionedTiles = computed(() =>
  tiles.value.map((tile, index) => ({ ...tile, placement: layout.value.placements[index] ?? null })).filter((tile) => tile.placement !== null)
);

function formatDate(value: string) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return 'Unbekanntes Datum';
  return dateFormatter.format(date);
}

function formatDateTime(value: string) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return 'Unbekanntes Datum';
  return `${dateFormatter.format(date)}, ${timeFormatter.format(date)} Uhr`;
}
</script>

<template>
  <div ref="container" class="relative w-full" :style="{ height: `${layout.height}px` }">
    <a
      v-for="tile in positionedTiles"
      :key="tile.menu.id"
      :href="tile.fullUrl"
      target="_blank"
      rel="noreferrer"
      :title="formatDateTime(tile.menu.created)"
      class="group absolute block bg-base-200 transition-shadow duration-200 hover:shadow-xl"
      :style="{
        left: `${tile.placement!.x}px`,
        top: `${tile.placement!.y}px`,
        width: `${tile.placement!.width}px`,
        height: `${tile.placement!.height}px`,
      }"
    >
      <img
        :src="tile.previewUrl"
        :alt="`Speisekarte vom ${formatDate(tile.menu.created)}`"
        :width="tile.width ?? undefined"
        :height="tile.height ?? undefined"
        loading="lazy"
        decoding="async"
        class="block h-full w-full object-contain"
      />
      <span
        class="pointer-events-none absolute inset-0 bg-black/50 opacity-0 transition-opacity duration-200 group-hover:opacity-100"
        aria-hidden="true"
      ></span>
      <span class="pointer-events-none absolute inset-x-0 top-4 flex justify-center">
        <span class="whitespace-nowrap rounded-lg bg-neutral/85 px-2 py-1 text-xs font-medium text-neutral-content backdrop-blur">
          {{ formatDateTime(tile.menu.created) }}
        </span>
      </span>
    </a>
  </div>
</template>
