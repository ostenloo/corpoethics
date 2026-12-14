/**
 * Alignment-map view model: pure functions only, so they can be unit-tested and
 * mirrored in Rust.
 *
 * MIRRORED IN: web/wasm/alignment-map/src/view.rs
 * A change here without the matching change there will fail the parity test.
 *
 * Axis convention (spec-v4 §3A): positive means MORE government on both axes.
 */

export interface MapCompany {
	entity_id: string;
	slug: string;
	name: string;
	kind?: string;
	economy: number;
	choices: number;
	economy_sd?: number;
	choices_sd?: number;
	recipients?: number;
	dollars_mapped?: number;
}

export interface Bounds {
	x0: number;
	x1: number;
	y0: number;
	y1: number;
}

export interface View {
	zoom: number;
	panX: number;
	panY: number;
}

export const MIN_ZOOM = 0.05;
export const FIT_VIEW: View = { zoom: 1, panX: 0, panY: 0 };

/**
 * The zoom button ladder, as a percentage of the fitted window.
 *
 * Supersedes a geometric x0.7 step, which read 143%, 204%, 291%, 416% and then a
 * partial clamped step at each end. The buttons snap to the next rung rather than
 * multiplying, so a pinch to 237% still steps to 200% or 300%. 2000% is exactly
 * MIN_ZOOM; the widest view is data-dependent and gets a rung of its own.
 */
export const ZOOM_PCTS = [25, 50, 75, 100, 150, 200, 300, 500, 750, 1000, 1500, 2000];
const FULL: Bounds = { x0: -100, x1: 100, y0: -100, y1: 100 };

function percentile(sorted: number[], p: number): number {
	if (sorted.length === 0) return 0;
	const i = Math.min(sorted.length - 1, Math.max(0, Math.round(p * (sorted.length - 1))));
	return sorted[i];
}

/**
 * A robust fit: the 2nd–98th percentile rather than min/max.
 *
 * On live data the extremes are −86.7 and +90.8 while two thirds of companies sit
 * within ±25 of the origin, so a min/max fit leaves the cluster filling about 15% of
 * the plot. Widened to include "you" and the highlighted company so neither is ever
 * pinned at fit, then clamped to ±100 — the fit can never be wider than the real
 * scale, and the tick labels along both axes show the window it settled on.
 */
export function fitBounds(
	points: { economy: number; choices: number }[],
	extra: { economy: number; choices: number }[] = []
): Bounds {
	if (points.length === 0 && extra.length === 0) return { ...FULL };

	let x0: number, x1: number, y0: number, y1: number;
	if (points.length > 0) {
		const xs = points.map((p) => p.economy).sort((a, b) => a - b);
		const ys = points.map((p) => p.choices).sort((a, b) => a - b);
		x0 = percentile(xs, 0.02);
		x1 = percentile(xs, 0.98);
		y0 = percentile(ys, 0.02);
		y1 = percentile(ys, 0.98);
	} else {
		x0 = x1 = extra[0].economy;
		y0 = y1 = extra[0].choices;
	}

	for (const e of extra) {
		x0 = Math.min(x0, e.economy);
		x1 = Math.max(x1, e.economy);
		y0 = Math.min(y0, e.choices);
		y1 = Math.max(y1, e.choices);
	}

	const padAxis = (lo: number, hi: number): [number, number] => {
		const r = hi - lo || 1;
		return [lo - r * 0.08, hi + r * 0.08];
	};
	[x0, x1] = padAxis(x0, x1);
	[y0, y1] = padAxis(y0, y1);

	return {
		x0: Math.max(-100, x0),
		x1: Math.min(100, x1),
		y0: Math.max(-100, y0),
		y1: Math.min(100, y1)
	};
}

/**
 * The widest useful zoom: where the window first covers all of −100…100.
 *
 * Uses 100 + |centre|, not 100 − |centre|. With the latter an off-centre fit stops
 * before the window reaches the far side, so the outermost companies can never be
 * brought into view.
 */
export function maxZoomFor(f: Bounds): number {
	const hx = (f.x1 - f.x0) / 2 || 1;
	const hy = (f.y1 - f.y0) / 2 || 1;
	const cx = (f.x0 + f.x1) / 2;
	const cy = (f.y0 + f.y1) / 2;
	return Math.max((100 + Math.abs(cx)) / hx, (100 + Math.abs(cy)) / hy, 1);
}

/**
 * The ladder in zoom multiples, ascending - which is descending magnification.
 *
 * Rungs outside [MIN_ZOOM, maxZoom] are dropped, and the widest view is appended as
 * its own rung so it is never an unreachable gap past the last round one.
 */
export function zoomRungs(maxZoom: number): number[] {
	const hi = Math.max(maxZoom, MIN_ZOOM);
	const out: number[] = [];
	for (let i = ZOOM_PCTS.length - 1; i >= 0; i--) {
		const z = 100 / ZOOM_PCTS[i];
		if (z >= MIN_ZOOM - 1e-9 && z <= hi + 1e-9) out.push(z);
	}
	if (out.length === 0 || hi - out[out.length - 1] > 0.02) out.push(hi);
	if (out[0] - MIN_ZOOM > 0.02) out.unshift(MIN_ZOOM);
	return out;
}

/** The next rung in or out. `dir` is +1 to magnify, which is a *smaller* multiple. */
export function nextZoom(current: number, dir: 1 | -1, maxZoom: number): number {
	const rungs = zoomRungs(maxZoom);
	if (dir > 0) {
		for (let i = rungs.length - 1; i >= 0; i--) if (rungs[i] < current - 0.001) return rungs[i];
		return rungs[0];
	}
	for (const z of rungs) if (z > current + 0.001) return z;
	return rungs[rungs.length - 1];
}

function clampPanAcrossScale(lo: number, hi: number, zoom: number, pan: number): number {
	const half = ((hi - lo) / 2) * zoom;
	if (half >= 100) return 0;
	const centre = (lo + hi) / 2;
	return Math.min(Math.max(pan, -100 + half - centre), 100 - half - centre);
}

/** Clamp zoom and pan, snapping the zoom multiple to 1 when very close. */
export function clampView(f: Bounds, v: View, maxZoom: number, panAcrossScale = false): View {
	let zoom = Math.min(Math.max(v.zoom, MIN_ZOOM), Math.max(maxZoom, MIN_ZOOM));
	// Pinch and ctrl-wheel are continuous, so snap to the 100% zoom level.
	if (Math.abs(zoom - 1) < 0.02) zoom = 1;

	if (panAcrossScale) {
		return {
			zoom,
			panX: clampPanAcrossScale(f.x0, f.x1, zoom, v.panX),
			panY: clampPanAcrossScale(f.y0, f.y1, zoom, v.panY)
		};
	}

	const hxFit = (f.x1 - f.x0) / 2;
	const hyFit = (f.y1 - f.y0) / 2;
	// Slack only exists when zoomed in. Clamping the *stored* pan (rather than only
	// when drawing) avoids a dead zone after dragging past the edge.
	const mx = zoom >= 1 ? 0 : hxFit * (1 - zoom);
	const my = zoom >= 1 ? 0 : hyFit * (1 - zoom);
	return {
		zoom,
		panX: Math.min(Math.max(v.panX, -mx), mx),
		panY: Math.min(Math.max(v.panY, -my), my)
	};
}

export function viewBounds(f: Bounds, v: View): Bounds {
	const cx = (f.x0 + f.x1) / 2 + v.panX;
	const cy = (f.y0 + f.y1) / 2 + v.panY;
	const hx = ((f.x1 - f.x0) / 2) * v.zoom;
	const hy = ((f.y1 - f.y0) / 2) * v.zoom;
	return { x0: cx - hx, x1: cx + hx, y0: cy - hy, y1: cy + hy };
}

/** Zoom while keeping the data point under (fx, fy) fixed. fx/fy are 0…1 from top-left. */
export function zoomAt(
	f: Bounds,
	v: View,
	factor: number,
	fx: number,
	fy: number,
	maxZoom: number,
	panAcrossScale = false
): View {
	const b = viewBounds(f, v);
	const px = b.x0 + (b.x1 - b.x0) * fx;
	const py = b.y1 - (b.y1 - b.y0) * fy;

	const zoom = Math.min(Math.max(v.zoom * factor, MIN_ZOOM), Math.max(maxZoom, MIN_ZOOM));
	const hx = ((f.x1 - f.x0) / 2) * zoom;
	const hy = ((f.y1 - f.y0) / 2) * zoom;
	const cx = px - (fx - 0.5) * 2 * hx;
	const cy = py + (fy - 0.5) * 2 * hy;

	const fcx = (f.x0 + f.x1) / 2;
	const fcy = (f.y0 + f.y1) / 2;
	return clampView(f, { zoom, panX: cx - fcx, panY: cy - fcy }, maxZoom, panAcrossScale);
}

/** Pan by a pixel delta. Positive dx/dy move the field right and down, following the pointer. */
export function panPixels(
	f: Bounds,
	v: View,
	dx: number,
	dy: number,
	w: number,
	h: number,
	maxZoom: number,
	panAcrossScale = false
): View {
	if (w <= 0 || h <= 0) return v;
	const b = viewBounds(f, v);
	return clampView(
		f,
		{
			zoom: v.zoom,
			panX: v.panX - dx * ((b.x1 - b.x0) / w),
			panY: v.panY + dy * ((b.y1 - b.y0) / h)
		},
		maxZoom,
		panAcrossScale
	);
}

/** Centre the window on a data point, used by the sidebar when it is out of view. */
export function centreOn(
	f: Bounds, v: View, x: number, y: number, maxZoom: number, panAcrossScale = false
): View {
	const fcx = (f.x0 + f.x1) / 2;
	const fcy = (f.y0 + f.y1) / 2;
	return clampView(f, { zoom: v.zoom, panX: x - fcx, panY: y - fcy }, maxZoom, panAcrossScale);
}

/**
 * Bring a data point inside the window, for the sidebar's locate button.
 *
 * Panning cannot always do it, and `centreOn` alone was a no-op for exactly the
 * companies the button exists to find. The pan slack is `hxFit · (1 − zoom)` and the
 * half-window is `hxFit · zoom`, so their sum is `hxFit` at every zoom: panning can
 * only ever reach inside the *fitted* box, and at fit there is no slack at all. The
 * fit is the 2nd-98th percentile, so reaching its extremes on desktop may require
 * widening the window. On mobile the window can pan across the full score scale.
 */
export function reveal(
	f: Bounds, v: View, x: number, y: number, maxZoom: number, panAcrossScale = false
): View {
	const b = viewBounds(f, v);
	// Already on screen: leave the reader's view exactly where they put it.
	if (x >= b.x0 && x <= b.x1 && y >= b.y0 && y <= b.y1) return v;
	if (panAcrossScale) return centreOn(f, v, x, y, maxZoom, true);

	const hxFit = (f.x1 - f.x0) / 2 || 1;
	const hyFit = (f.y1 - f.y0) / 2 || 1;
	const cx = (f.x0 + f.x1) / 2;
	const cy = (f.y0 + f.y1) / 2;
	const reach = Math.max(Math.abs(x - cx) / hxFit, Math.abs(y - cy) / hyFit);
	// Inside the fitted box, so panning gets there at whatever zoom they are on.
	if (reach <= 1) return centreOn(f, v, x, y, maxZoom);
	// Outside it: widen, never magnify, by the least that contains the point plus the
	// 8% breathing room fitBounds pads with, so the dot does not land on the frame.
	// maxZoomFor guarantees the clamp still reaches anything within -100..100.
	return clampView(f, { zoom: Math.max(v.zoom, reach * 1.08), panX: 0, panY: 0 }, maxZoom);
}

export interface Tick {
	v: number;
	pos: number; // 0…100 % across the window
	label: string;
	zero: boolean;
}

const TICK_STEPS = [1, 2, 5, 10, 20, 25, 50];

function stepFor(range: number): number {
	for (const s of TICK_STEPS) {
		const n = Math.floor(range / s);
		if (n >= 4 && n <= 6) return s;
	}
	// Nothing lands in 4–6, so take the step that gets closest to 5 ticks.
	let best = TICK_STEPS[0];
	let bestErr = Infinity;
	for (const s of TICK_STEPS) {
		const err = Math.abs(range / s - 5);
		if (err < bestErr) {
			bestErr = err;
			best = s;
		}
	}
	return best;
}

/**
 * Round-number ticks, so 0 is always a tick when it is in view.
 *
 * Quarter-point ticks gave labels like +46, +27, +7 and put the "zero" gridline at +2,
 * which made the page's claim that zero is marked simply false.
 */
export function ticks(lo: number, hi: number): Tick[] {
	const range = hi - lo;
	if (!(range > 0)) return [];
	const step = stepFor(range);
	const out: Tick[] = [];
	const first = Math.ceil(lo / step) * step;
	for (let v = first; v <= hi + 1e-9; v += step) {
		const value = Math.abs(v) < 1e-9 ? 0 : v;
		out.push({
			v: value,
			pos: ((value - lo) / range) * 100,
			label: value === 0 ? '0' : `${value > 0 ? '+' : ''}${Math.round(value)}`,
			zero: value === 0
		});
	}
	return out;
}

/** True only when 0 is inside the window; drawn as its own line, not "the nearest tick". */
export function zeroPos(lo: number, hi: number): number | null {
	if (lo > 0 || hi < 0) return null;
	return ((0 - lo) / (hi - lo)) * 100;
}

export function distance(
	a: { economy: number; choices: number },
	b: { economy: number; choices: number }
): number {
	return Math.hypot(a.economy - b.economy, a.choices - b.choices);
}

export function dotDiameter(dollars: number, max: number): number {
	return (7 + Math.sqrt((dollars || 0) / (max || 1)) * 10) * 1.2;
}

// ── formatting ─────────────────────────────────────────────────────────────

export function monogram(name: string): string {
	const w = name.replace(/[^A-Za-z0-9 ]/g, ' ').split(/\s+/).filter(Boolean);
	if (w.length === 0) return '?';
	if (w.length === 1) return w[0].slice(0, 2).toUpperCase();
	return (w[0][0] + w[1][0]).toUpperCase();
}

export function signed(v: number): string {
	const r = Math.round(v);
	return r > 0 ? `+${r}` : String(r);
}

export function money(v: number): string {
	if (v >= 1_000_000) return `$${(v / 1_000_000).toFixed(1)}M`;
	if (v >= 1_000) return `$${Math.round(v / 1_000)}K`;
	return `$${Math.round(v)}`;
}

export function shortName(name: string, max = 20): string {
	return name.length <= max ? name : name.slice(0, max - 2).trim() + '…';
}

// FEC files names in capitals, so "BOEING CO" sits next to "The Home Depot".
// Long-term this belongs in the backend's canonical name; see spec-v4 §6A.8.
const ACRONYMS = new Set([
	'AT&T', 'UPS', 'UBS', 'IBM', '3M', 'CVS', 'HP', 'GE', 'PNC', 'BNY', 'USAA', 'KPMG',
	'EY', 'PWC', 'AIG', 'BP', 'GM', 'JPMORGAN', 'NRG', 'CSX', 'TJX', 'DTE', 'PPG', 'PPL'
]);
// Deliberately excludes GROUP and HOLDINGS: in "Halvard Group" or "Lumen Holdings"
// those are part of the name, not a legal-form suffix.
const SUFFIXES = /[,.]?\s+(CO|CORP|INC|LLC|LLP|LP|COMPANY|CORPORATION)\.?$/i;

export function displayName(name: string): string {
	let out = name.trim();
	// Only touch names that are shouting; mixed-case names are already canonical.
	const isAllCaps = out === out.toUpperCase() && /[A-Z]{2}/.test(out);
	if (isAllCaps) {
		out = out
			.split(/\s+/)
			.map((w) => {
				const bare = w.replace(/[.,]/g, '');
				if (ACRONYMS.has(bare)) return w;
				if (bare.length <= 1) return w;
				return w.charAt(0) + w.slice(1).toLowerCase();
			})
			.join(' ');
	}
	const stripped = out.replace(SUFFIXES, '');
	// Never strip a name down to nothing.
	return stripped.trim().length >= 2 ? stripped.trim() : out;
}

// ── label placement (spec-v4 §6A.2) ─────────────────────────────────────────
//
// Only the reader's selected companies are labelled (the marked ones plus the
// company they arrived with); nothing is auto-labelled. Even so, a handful of
// those can stack on top of each other in the dense centre where none could be
// read. Placement is greedy: try eight positions around the dot, then one
// leader-line spot, then give up. A dropped label beats an unreadable pile.

export interface LabelInput {
	id: string;
	text: string;
	x: number;
	y: number;
	r: number;
	mine: boolean;
}

export interface Circle {
	x: number;
	y: number;
	r: number;
}

export interface PlacedLabel {
	id: string;
	text: string;
	x: number;
	y: number;
	anchor: 'start' | 'end' | 'middle';
	mine: boolean;
	leader: { x1: number; y1: number; x2: number; y2: number } | null;
}

interface Rect {
	x: number;
	y: number;
	w: number;
	h: number;
}

const LABEL_H = 18;
const ASCENT = 13;

/** Text is not measured during layout, so width is estimated from the glyph count. */
function labelWidth(text: string): number {
	return text.length * 6.4 + 12;
}

function rectFor(cx: number, cy: number, w: number, anchor: PlacedLabel['anchor']): Rect {
	const x = anchor === 'start' ? cx : anchor === 'end' ? cx - w : cx - w / 2;
	return { x, y: cy - ASCENT, w, h: LABEL_H };
}

function hitsRect(a: Rect, b: Rect): boolean {
	return a.x < b.x + b.w && a.x + a.w > b.x && a.y < b.y + b.h && a.y + a.h > b.y;
}

function hitsCircle(r: Rect, c: Circle): boolean {
	const nx = Math.max(r.x, Math.min(c.x, r.x + r.w));
	const ny = Math.max(r.y, Math.min(c.y, r.y + r.h));
	const dx = c.x - nx;
	const dy = c.y - ny;
	return dx * dx + dy * dy < c.r * c.r;
}

function inside(r: Rect, w: number, h: number): boolean {
	return r.x >= 2 && r.y >= 2 && r.x + r.w <= w - 2 && r.y + r.h <= h - 2;
}

/**
 * Greedy placement in priority order (spec-v4 §6A.2). `protect` holds the fixed
 * marks a label may never cover — the reader's position and the highlight.
 *
 * A label may overlap lower-priority dots: protecting every dot in the field
 * leaves no free space in the dense centre, so the biggest givers all get dropped
 * and the labels drift out to whichever small companies happen to sit in empty
 * space. Only dots already passed over block a later label.
 *
 * `fieldCap` bounds how many field-company (non-`mine`) labels may be placed;
 * the reader's own companies are always attempted. Items arrive in priority
 * order, so the cap is checked only on field items.
 */
export function placeLabels(
	items: LabelInput[],
	protect: Circle[],
	w: number,
	h: number,
	fieldCap: number
): PlacedLabel[] {
	const placed: PlacedLabel[] = [];
	const taken: Rect[] = [];
	const blocked: Circle[] = [...protect];
	let fieldPlaced = 0;

	const free = (r: Rect) =>
		inside(r, w, h) && !taken.some((t) => hitsRect(r, t)) && !blocked.some((c) => hitsCircle(r, c));

	for (const it of items) {
		if (!it.mine && fieldPlaced >= fieldCap) break;
		const tw = labelWidth(it.text);
		const g = it.r;
		// Higher priority than everything that follows, so it blocks later labels.
		blocked.push({ x: it.x, y: it.y, r: it.r + 2 });

		// Right and left first: they read best and keep the label on the dot's baseline.
		const candidates: [number, number, PlacedLabel['anchor']][] = [
			[g + 5, 4, 'start'],
			[-(g + 5), 4, 'end'],
			[0, -(g + 7), 'middle'],
			[0, g + 15, 'middle'],
			[g + 4, -(g + 4), 'start'],
			[-(g + 4), -(g + 4), 'end'],
			[g + 4, g + 12, 'start'],
			[-(g + 4), g + 12, 'end']
		];

		let done = false;
		for (const [dx, dy, anchor] of candidates) {
			const bx = it.x + dx;
			const by = it.y + dy;
			const r = rectFor(bx, by, tw, anchor);
			if (!free(r)) continue;
			taken.push(r);
			placed.push({ id: it.id, text: it.text, x: bx, y: by, anchor, mine: it.mine, leader: null });
			if (!it.mine) fieldPlaced += 1;
			done = true;
			break;
		}
		if (done) continue;

		// One leader-line attempt: the nearest free spot within 60px of the dot.
		for (const dist of [24, 36, 48, 60]) {
			for (let i = 0; i < 16 && !done; i++) {
				const a = (i / 16) * Math.PI * 2;
				const bx = it.x + Math.cos(a) * dist;
				const by = it.y + Math.sin(a) * dist + 4;
				const anchor: PlacedLabel['anchor'] = Math.cos(a) < 0 ? 'end' : 'start';
				const r = rectFor(bx, by, tw, anchor);
				if (!free(r)) continue;
				taken.push(r);
				placed.push({
					id: it.id,
					text: it.text,
					x: bx,
					y: by,
					anchor,
					mine: it.mine,
					leader: {
						x1: it.x + Math.cos(a) * it.r,
						y1: it.y + Math.sin(a) * it.r,
						x2: bx - (anchor === 'end' ? -2 : 2),
						y2: by - 4
					}
				});
				if (!it.mine) fieldPlaced += 1;
				done = true;
			}
			if (done) break;
		}
		// Still nowhere: drop it.
	}

	return placed;
}
