/**
 * Uniform-grid spatial index for fast forgiving touch hit-testing on the
 * alignment map (spec-v5: 22 CSS px from dot edge, 455+ dots).
 */

import type { MapCompany } from './model';

export type HitItem =
	| {
			kind: 'you';
			id: 'you';
			x: number;
			y: number;
			r: number;
			outside: boolean;
	  }
	| {
			kind: 'company';
			id: string;
			company: MapCompany;
			x: number;
			y: number;
			r: number;
			outside: boolean;
	  };

export interface HitGrid {
	cellSize: number;
	maxR: number;
	cells: Map<string, HitItem[]>;
}

const DEFAULT_CELL_SIZE = 44;

function cellKey(cx: number, cy: number): string {
	return `${cx},${cy}`;
}

export function buildHitGrid(items: HitItem[], cellSize = DEFAULT_CELL_SIZE): HitGrid {
	const cells = new Map<string, HitItem[]>();
	let maxR = 0;
	for (const item of items) {
		if (item.r > maxR) maxR = item.r;
		const cx = Math.floor(item.x / cellSize);
		const cy = Math.floor(item.y / cellSize);
		const key = cellKey(cx, cy);
		const bucket = cells.get(key);
		if (bucket) bucket.push(item);
		else cells.set(key, [item]);
	}
	return { cellSize, maxR, cells };
}

/**
 * Returns every item whose edge is within `padPx` CSS px of `(x, y)`.
 * Sorted with `you` first when in range, then nearest center distance first.
 */
export function queryHitGrid(grid: HitGrid, x: number, y: number, padPx = 22): HitItem[] {
	const searchR = padPx + grid.maxR;
	const minCx = Math.floor((x - searchR) / grid.cellSize);
	const maxCx = Math.floor((x + searchR) / grid.cellSize);
	const minCy = Math.floor((y - searchR) / grid.cellSize);
	const maxCy = Math.floor((y + searchR) / grid.cellSize);

	const hits: { item: HitItem; dist: number }[] = [];
	for (let cx = minCx; cx <= maxCx; cx++) {
		for (let cy = minCy; cy <= maxCy; cy++) {
			const bucket = grid.cells.get(cellKey(cx, cy));
			if (!bucket) continue;
			for (const item of bucket) {
				const dist = Math.hypot(item.x - x, item.y - y);
				if (dist - item.r <= padPx) {
					hits.push({ item, dist });
				}
			}
		}
	}

	hits.sort((a, b) => {
		if (a.item.kind === 'you' && b.item.kind !== 'you') return -1;
		if (b.item.kind === 'you' && a.item.kind !== 'you') return 1;
		return a.dist - b.dist;
	});

	return hits.map((h) => h.item);
}
