# Context: the corpoethics public alignment map

You are working on one page in an existing SvelteKit 2 / Svelte 5 app.
Return revised code for the files below. Do not restructure the app.

Route: `/map` — `web/src/routes/map/+page.svelte` (1402 lines) and `+page.server.ts`.
Live: https://corpoethics.com/map · https://corpoethics.com/map?company=pepsico

> This file describes the page **as it stands today**, after the mockups3 redesign.
> It is not a list of things to change.

---

## 1. What the page is

A public scatter plot of US companies on two political axes:

- **x = economy** (−100 … +100). Right = less government involvement in the economy.
- **y = choices** (−100 … +100). Up = fewer government rules on personal choices.

A company's position comes from how the lawmakers its corporate PAC funded actually
voted, weighted by dollars. It is **not** a party label and the page must not imply one.

Readers arrive two ways:
1. **Navbar → "Alignment map"** — browsing.
2. **A company page** (`/e/google`) → `/map?company=<slug>` — they want to find *that*
   company among the rest. It is highlighted, never filtered to.

A sibling page, `/r/{id}/map`, is one reader's own report map and has a "you" dot.
Keep the two visually consistent; do not merge them.

---

## 2. The data, and the problem it creates

`GET /v1/politics/map`, loaded server-side. Real response:

```json
{
  "count": 453,
  "companies": [
    { "entity_id": "9a6b754e-…", "slug": "general-dynamics", "name": "General Dynamics",
      "kind": "company", "economy": 16, "choices": 4.9,
      "economy_sd": 4.2, "choices_sd": 2.9,
      "recipients": 262, "dollars_mapped": 3874700,
      "cycle_from": 2024, "cycle_to": 2026 }
  ]
}
```

Sorted by `dollars_mapped` descending. Measured distribution of the live 453:

```
economy   min  -86.7   p5  -13.1   p50  11.6   p95  72.4   max  90.8
choices   min  -26.2   p5  -11.8   p50   1.9   p95  18.7   max  40.6

within ±25 of centre:  298 of 453  (66%)
within ±10 of centre:  158 of 453  (35%)
```

`choices` spans only −26…+41 of a −100…100 axis, and two thirds of companies sit near
the origin. On the full scale this is an unreadable blob in a mostly empty square.
**That is why the page opens fitted to the data rather than at true scale.**

---

## 3. What the page currently does

- **Layout.** One card (`border-radius: 26px`, `box-shadow: 6px 6px 0 var(--mustard)`)
  split into a plot column and a company sidebar, stacking below 880px.
- **Zoom.** Three icon buttons: `−` zoom out, `+` zoom in, and a frame icon for fit.
  `zoom` is a multiple of the data-fitted window, stepping ×0.7 each press and staying
  centred on the data. Zoom out stops once the window covers −100…100; zoom in stops
  at 0.2×. Each end disables its button.
- **Pan.** Dragging the plot moves it, as does the wheel/trackpad. **The wheel is only
  captured when zoomed in** — at fit the whole field is on screen, so taking the wheel
  there would trap the page scroll. Pan is clamped to the slack zooming created; fit
  resets pan and zoom together. Drag is tracked on `window`, not via pointer capture.
- **Honesty note.** Above the plot, restating the live axis range at every step:
  "Axes are fitted to the data" / "Zoomed in" / "Zoomed out". A magnified view is never
  presented as the true scale, and 0 stays marked on both axes at every zoom.
- **Marks.** Dot area ∝ `dollars_mapped`. Density shading behind the dots. Optional
  ±1 SD ellipses from `economy_sd`/`choices_sd` behind an "Uncertainty" checkbox.
  Companies outside the window are pinned to the edge as hollow dots. Top 7 givers in
  view get name labels. Quadrant counts in the corners are always over the full map.
- **Highlight.** `?company=<slug>` rings the company permanently, with a monogram and
  name tag, and a note naming it. If the slug has no position, a different note says so.
- **Sidebar.** Searchable, sortable list of all 453 (`Biggest givers` / `Economy score` /
  `Personal-choices score` / `A–Z`), 50 at a time with "Show all". Each row links to
  `/e/{slug}` and has a locate button that selects the dot.
- **Accessibility.** Dots are `aria-hidden` decoration; hover is delegated from one
  listener on the plot rather than 453. **The sidebar is the keyboard and
  screen-reader route** and must stay so.

---

## 4. Design system — use these, do not invent colours

From `src/lib/theme.css`, "70s print palette". **One theme only — no dark mode. Do not
add `prefers-color-scheme`.**

```
--paper #f3e9d2   --card #fbf4e4    --ink #3b2a1e     --ink-2 #5a4636
--muted #6e5a48   --line #d9c4a0    --line-soft #e6d6b6
--fill #eadbbe    --control #8c735a
--orange #b04e17  --orange-2 #d2691e --orange-ink #fff6e6 --orange-soft #f6d9bc
--mustard #e0a526 --mustard-soft #ebcb7a --selected-soft #f7e3b5
--olive #5e6b22   --olive-ink #4f5a1c --olive-soft #dde3b8
--blue #006fa6    --blue-soft #d4e8f3
--rust #9c3b1e    --rust-soft #f2cdbf
--font-display, --font-sans, --font-mono
```

Utilities: `.display`, `.muted-13`, `.muted-14`, `.btn`, `.btn-primary`, `.card-box`,
`.wrap`. House style: thick ink borders, hard offset shadows, rounded pills, no
gradients, no glassmorphism.

---

## 5. Hard constraints — breaking these fails the build or the tests

1. Keep these hooks, which Playwright asserts:
   - `data-testid="public-alignment-plot"` on the plot
   - `data-testid="map-dot-{entity_id}"` on each dot
   - `data-testid="map-highlight"` / `map-highlight-missing` on the arrival notes
   - `data-testid="map-company-list"` on the sidebar
   - exactly one element with class `pin-ring`, and one `pin-mono` whose text is the
     2-char monogram, when a company is highlighted
   - buttons named exactly **"Zoom in"**, **"Zoom out"**, **"Fit to data"**; fit carries
     `aria-pressed`
   - the class `pannable` on the plot when zoomed in, absent at fit
   - note strings "Axes are fitted to the data." / "Zoomed in." / "Zoomed out."
   - `.x-ticks span` — the suite drags the plot and asserts the first tick label changes
2. **Svelte 5 runes only** — `$state`, `$derived`, `$derived.by`, `$props`. No
   `export let`, no stores, no `$:`.
3. **No external requests.** No CDN, no Google Fonts, no logo or favicon fetching.
   Favicons would leak which company each reader is viewing to a third party; the
   monogram is deliberate.
4. Keyboard and screen reader: if dots stay decorative, the sidebar must remain a full
   equivalent.
5. Responsive to 390px, no horizontal page scroll.
6. **Keep the honesty footnote** — only companies with a registered federal corporate
   PAC can appear, foreign-owned companies are barred by law from having one, and most
   private companies never form one, so absence is not a statement about a company's
   politics. Load-bearing, not boilerplate.
7. Server load stays in `+page.server.ts`.

---

## 6. Current source

### `src/routes/map/+page.server.ts`
```ts
import { error } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';

export const load: PageServerLoad = async ({ url, fetch }) => {
	const api = createServerApi(fetch);
	const { data, error: apiErr } = await api.GET('/v1/politics/map');

	if (apiErr || !data) {
		throw error(502, 'Could not load the alignment map right now.');
	}

	// ?company=<slug> highlights one company without filtering the rest away: the
	// point of arriving here from a company page is to see it among all the others.
	const highlight = url.searchParams.get('company');

	return {
		companies: data.companies ?? [],
		count: data.count ?? 0,
		highlight
	};
};
```

### `src/routes/map/+page.svelte`
```svelte
<script lang="ts">
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	type Company = (typeof data.companies)[number];

	const companies = $derived(data.companies ?? []);

	let showSd = $state(false);
	let activeId = $state<string | null>(null);
	let query = $state('');
	let sort = $state<'dollars' | 'economy' | 'choices' | 'name'>('dollars');
	let shown = $state(50);

	// The company a reader arrived with, if any. Highlighted, never filtered to.
	const highlighted = $derived(
		data.highlight ? (companies.find((c) => c.slug === data.highlight) ?? null) : null
	);

	const active = $derived(
		activeId ? (companies.find((c) => c.entity_id === activeId) ?? null) : highlighted
	);

	// ── scale ────────────────────────────────────────────────────────────────
	// The data is badly clustered: `choices` spans only about −26…+41 of a −100…100
	// axis, and two thirds of companies sit within ±25 of the origin. On the full
	// scale that is an unreadable blob in a mostly empty square, so the view starts
	// fitted to the data. The note above the plot always says which scale is in
	// force, and zero stays marked on both axes at every zoom.
	//
	// zoom is a multiple of the fitted window: 1 = fit, below 1 = closer in, above 1
	// = wider out, capped where the window reaches the full −100…100 scale.
	let zoom = $state(1);

	const fitBounds = $derived.by(() => {
		if (companies.length === 0) return { x0: -100, x1: 100, y0: -100, y1: 100 };
		const xs = companies.map((c) => c.economy);
		const ys = companies.map((c) => c.choices);
		const pad = (lo: number, hi: number): [number, number] => {
			const r = hi - lo || 1;
			return [lo - r * 0.08, hi + r * 0.08];
		};
		const [x0, x1] = pad(Math.min(...xs), Math.max(...xs));
		const [y0, y1] = pad(Math.min(...ys), Math.max(...ys));
		return { x0, x1, y0, y1 };
	});

	// Widest useful zoom: the point where the window first covers −100…100 on both
	// axes. Going past that only adds empty margin.
	const maxZoom = $derived.by(() => {
		const f = fitBounds;
		const hx = (f.x1 - f.x0) / 2 || 1;
		const hy = (f.y1 - f.y0) / 2 || 1;
		const cx = (f.x0 + f.x1) / 2;
		const cy = (f.y0 + f.y1) / 2;
		return Math.max(
			(100 - Math.abs(cx)) / hx,
			(100 - Math.abs(cy)) / hy,
			1
		);
	});

	const MIN_ZOOM = 0.2;

	// Pan offset in data units. Only meaningful once zoomed in, since at fit or wider
	// the whole field is already on screen.
	let panX = $state(0);
	let panY = $state(0);
	let plotEl = $state<HTMLElement | null>(null);

	const bounds = $derived.by(() => {
		const f = fitBounds;
		const hx = ((f.x1 - f.x0) / 2) * zoom;
		const hy = ((f.y1 - f.y0) / 2) * zoom;
		// Clamp panning to the slack zooming in created, so the view can cross the
		// data but never wander off into empty space.
		const mx = Math.max(0, (f.x1 - f.x0) / 2 - hx);
		const my = Math.max(0, (f.y1 - f.y0) / 2 - hy);
		const cx = (f.x0 + f.x1) / 2 + Math.max(-mx, Math.min(mx, panX));
		const cy = (f.y0 + f.y1) / 2 + Math.max(-my, Math.min(my, panY));
		return { x0: cx - hx, x1: cx + hx, y0: cy - hy, y1: cy + hy };
	});

	const canPan = $derived(zoom < 0.999);

	// ── panning ──────────────────────────────────────────────────────────────
	let dragging = $state(false);
	let dragFrom: { x: number; y: number; px: number; py: number } | null = null;

	function unitsPerPixel() {
		const b = bounds;
		const r = plotEl?.getBoundingClientRect();
		if (!r || r.width === 0 || r.height === 0) return { ux: 0, uy: 0 };
		return { ux: (b.x1 - b.x0) / r.width, uy: (b.y1 - b.y0) / r.height };
	}

	function onPointerDown(e: PointerEvent) {
		if (!canPan || e.button !== 0) return;
		e.preventDefault();
		dragging = true;
		dragFrom = { x: e.clientX, y: e.clientY, px: panX, py: panY };

		// Listen on the window rather than relying on pointer capture: the pointer
		// routinely leaves the plot mid-drag, and capture on a role="img" container
		// does not reliably deliver the moves.
		const move = (ev: PointerEvent) => {
			if (!dragFrom) return;
			const { ux, uy } = unitsPerPixel();
			// Drag right moves the window left, so the field follows the cursor.
			panX = dragFrom.px - (ev.clientX - dragFrom.x) * ux;
			panY = dragFrom.py + (ev.clientY - dragFrom.y) * uy;
		};
		const up = () => {
			dragging = false;
			dragFrom = null;
			window.removeEventListener('pointermove', move);
			window.removeEventListener('pointerup', up);
			window.removeEventListener('pointercancel', up);
		};
		window.addEventListener('pointermove', move);
		window.addEventListener('pointerup', up);
		window.addEventListener('pointercancel', up);
	}

	// The wheel is only taken over once zoomed in. At fit the whole field is already
	// visible, so swallowing the wheel would trap the page scroll for no benefit.
	function onWheel(e: WheelEvent) {
		if (!canPan) return;
		e.preventDefault();
		const { ux, uy } = unitsPerPixel();
		panX += e.deltaX * ux;
		panY -= e.deltaY * uy;
	}

	const atFit = $derived(Math.abs(zoom - 1) < 0.001);
	const canZoomIn = $derived(zoom > MIN_ZOOM + 0.001);
	const canZoomOut = $derived(zoom < maxZoom - 0.001);

	function zoomIn() {
		zoom = Math.max(MIN_ZOOM, zoom * 0.7);
	}

	function zoomOut() {
		zoom = Math.min(maxZoom, zoom / 0.7);
	}

	function zoomFit() {
		zoom = 1;
		panX = 0;
		panY = 0;
	}

	const note = $derived.by(() => {
		const b = bounds;
		const span = `Economy runs ${Math.round(b.x0)} to ${Math.round(b.x1)} and personal choices ${Math.round(b.y0)} to ${Math.round(b.y1)}`;
		if (atFit) {
			return {
				title: 'Axes are fitted to the data.',
				text: `${span}, not the full −100…100, so distances here are magnified. Zero is still marked on both axes.`,
				warn: true
			};
		}
		if (zoom > 1) {
			return {
				title: 'Zoomed out.',
				text: `${span}. Closer to the true scale, but companies crowd together. Press the fit button to return.`,
				warn: false
			};
		}
		return {
			title: 'Zoomed in.',
			text: `${span}. Drag or scroll the plot to move around; companies outside the window are pinned to the edge as hollow dots. Press the fit button to return.`,
			warn: true
		};
	});

	function xPct(v: number): number {
		const b = bounds;
		return ((v - b.x0) / (b.x1 - b.x0)) * 100;
	}

	function yPct(v: number): number {
		const b = bounds;
		return (1 - (v - b.y0) / (b.y1 - b.y0)) * 100;
	}

	function clamp(n: number): number {
		return Math.max(0, Math.min(100, n));
	}

	// ── dots ─────────────────────────────────────────────────────────────────
	const maxDollars = $derived(Math.max(1, ...companies.map((c) => c.dollars_mapped ?? 0)));

	function dotSize(c: Company): number {
		// Area ∝ dollars, so radius is a square root; clamped so the smallest givers
		// stay visible and the largest do not swallow their neighbours.
		return 5 + Math.sqrt((c.dollars_mapped ?? 0) / maxDollars) * 11;
	}

	const dots = $derived.by(() =>
		companies.map((c) => {
			const rawL = xPct(c.economy);
			const rawT = yPct(c.choices);
			return {
				c,
				l: clamp(rawL),
				t: clamp(rawT),
				outside: rawL < 0 || rawL > 100 || rawT < 0 || rawT > 100,
				size: dotSize(c)
			};
		})
	);

	// Density shading under the dots: without it a cluster of 150 overlapping dots
	// reads the same as a cluster of 15.
	const CELLS = 12;
	const cells = $derived.by(() => {
		const counts = new Map<string, number>();
		for (const d of dots) {
			if (d.outside) continue;
			const cx = Math.min(CELLS - 1, Math.floor((d.l / 100) * CELLS));
			const cy = Math.min(CELLS - 1, Math.floor((d.t / 100) * CELLS));
			const k = `${cx}:${cy}`;
			counts.set(k, (counts.get(k) ?? 0) + 1);
		}
		const max = Math.max(1, ...counts.values());
		return [...counts].map(([k, n]) => {
			const [cx, cy] = k.split(':').map(Number);
			return {
				k,
				l: (cx / CELLS) * 100,
				t: (cy / CELLS) * 100,
				w: 100 / CELLS,
				h: 100 / CELLS,
				op: 0.07 + (n / max) * 0.33
			};
		});
	});

	// Label only the biggest givers that are actually in view — at 453 points every
	// label would overlap.
	const labels = $derived.by(() =>
		dots
			.filter((d) => !d.outside)
			.slice(0, 7)
			.map((d) => ({
				id: d.c.entity_id,
				text: d.c.name.length > 18 ? d.c.name.slice(0, 17) + '…' : d.c.name,
				l: d.l,
				t: d.t,
				tx: d.l > 65 ? 'translate(-100%, -170%)' : 'translate(6px, -170%)'
			}))
	);

	const ticks = $derived.by(() => {
		const b = bounds;
		const mk = (lo: number, hi: number, axis: 'x' | 'y') =>
			Array.from({ length: 5 }, (_, i) => {
				const v = lo + ((hi - lo) * i) / 4;
				return {
					v,
					pos: axis === 'x' ? xPct(v) : yPct(v),
					label: `${Math.round(v) > 0 ? '+' : ''}${Math.round(v)}`,
					zero: Math.abs(v) < (hi - lo) / 24
				};
			});
		return { x: mk(b.x0, b.x1, 'x'), y: mk(b.y0, b.y1, 'y') };
	});

	// Quadrant counts are always over the FULL map, so they do not shift with zoom.
	const corners = $derived.by(() => {
		const q = (fx: (n: number) => boolean, fy: (n: number) => boolean) =>
			companies.filter((c) => fx(c.economy) && fy(c.choices)).length;
		return [
			{ pos: 'top:8px;left:8px', n: q((x) => x < 0, (y) => y >= 0) },
			{ pos: 'top:8px;right:8px', n: q((x) => x >= 0, (y) => y >= 0) },
			{ pos: 'bottom:8px;left:8px', n: q((x) => x < 0, (y) => y < 0) },
			{ pos: 'bottom:8px;right:8px', n: q((x) => x >= 0, (y) => y < 0) }
		];
	});

	const pin = $derived.by(() => {
		if (!highlighted) return null;
		const b = bounds;
		const l = xPct(highlighted.economy);
		const t = yPct(highlighted.choices);
		return {
			c: highlighted,
			l: clamp(l),
			t: clamp(t),
			outside: l < 0 || l > 100 || t < 0 || t > 100,
			ew: (((highlighted.economy_sd ?? 0) * 2) / (b.x1 - b.x0)) * 100,
			eh: (((highlighted.choices_sd ?? 0) * 2) / (b.y1 - b.y0)) * 100
		};
	});

	const ellipses = $derived.by(() => {
		if (!showSd) return [];
		const b = bounds;
		return dots
			.filter((d) => !d.outside)
			.map((d) => ({
				id: d.c.entity_id,
				l: d.l,
				t: d.t,
				w: (((d.c.economy_sd ?? 0) * 2) / (b.x1 - b.x0)) * 100,
				h: (((d.c.choices_sd ?? 0) * 2) / (b.y1 - b.y0)) * 100
			}));
	});

	// ── search and table ─────────────────────────────────────────────────────
	const sorted = $derived.by(() => {
		const list = [...companies];
		if (sort === 'economy') list.sort((a, b) => b.economy - a.economy);
		else if (sort === 'choices') list.sort((a, b) => b.choices - a.choices);
		else if (sort === 'name') list.sort((a, b) => a.name.localeCompare(b.name));
		else list.sort((a, b) => (b.dollars_mapped ?? 0) - (a.dollars_mapped ?? 0));
		return list;
	});

	// The sidebar list is also the search result: typing filters it rather than
	// opening a separate chip row.
	const visibleRows = $derived.by(() => {
		const q = query.trim().toLowerCase();
		if (q.length >= 2) return sorted.filter((c) => c.name.toLowerCase().includes(q)).slice(0, 60);
		return sorted.slice(0, shown);
	});

	const sorts: { id: typeof sort; label: string }[] = [
		{ id: 'dollars', label: 'Biggest givers' },
		{ id: 'economy', label: 'Economy score' },
		{ id: 'choices', label: 'Personal-choices score' },
		{ id: 'name', label: 'A–Z' }
	];

	// One delegated listener instead of 453: the dots are decorative, so hover is a
	// mouse-only enhancement and the table is the keyboard/screen-reader route.
	function onPlotHover(e: MouseEvent | FocusEvent) {
		const el = (e.target as HTMLElement | null)?.closest<HTMLElement>('.dot');
		activeId = el?.dataset.id ?? null;
	}

	function locate(c: Company) {
		activeId = c.entity_id;
		if (typeof document !== 'undefined') {
			document.getElementById('the-plot')?.scrollIntoView({ behavior: 'smooth', block: 'center' });
		}
	}

	// ── formatting ───────────────────────────────────────────────────────────
	// No logos in the data, and fetching favicons would mean a third-party request
	// per company from the reader's browser. A monogram is self-contained.
	function monogram(name: string): string {
		const w = name.replace(/[^A-Za-z0-9 ]/g, ' ').split(/\s+/).filter(Boolean);
		if (w.length === 0) return '?';
		if (w.length === 1) return w[0].slice(0, 2).toUpperCase();
		return (w[0][0] + w[1][0]).toUpperCase();
	}

	function signed(v: number): string {
		return `${v > 0 ? '+' : ''}${Math.round(v)}`;
	}

	function money(v: number): string {
		if (v >= 1_000_000) return `$${(v / 1_000_000).toFixed(1)}M`;
		if (v >= 1_000) return `$${Math.round(v / 1_000)}K`;
		return `$${Math.round(v)}`;
	}

	// Mini bars use the full −100…100 scale, so the table stays the unzoomed reference.
	function barLeft(v: number): number {
		return v >= 0 ? 50 : 50 + v / 2;
	}
	function barWidth(v: number): number {
		return Math.abs(v) / 2;
	}
</script>

<svelte:head>
	<title>Political alignment map · corpoethics</title>
	<meta
		name="description"
		content="Where every company with federal corporate PAC giving sits on the economy and personal-choice axes."
	/>
</svelte:head>

<main class="wrap" id="main-content">
	<div class="page-head">
		<div>
			<div class="eyebrow">Alignment map · {data.count} companies</div>
			<h1 class="display page-h1">Where the companies with PAC money stand</h1>
			<p class="lead">
				Every company is placed on the same scale as the quiz. A company's dot comes from how the
				lawmakers its PAC funds voted on the same questions, weighted by how much money each one
				got. It is not a party label.
			</p>
		</div>
		<a href="/quiz" class="quiz-cta">Take the quiz to add your dot →</a>
	</div>

	{#if highlighted}
		<div class="highlight-note" data-testid="map-highlight">
			<span class="mono-badge" aria-hidden="true">{monogram(highlighted.name)}</span>
			<span>
				Showing <strong>{highlighted.name}</strong> among all {data.count} placed companies — it's
				the ringed dot. Economy <strong>{signed(highlighted.economy)}</strong>, personal choices
				<strong>{signed(highlighted.choices)}</strong>.
			</span>
		</div>
	{:else if data.highlight}
		<div class="highlight-note muted" data-testid="map-highlight-missing">
			That company has no federal corporate PAC giving on record, so it cannot be placed. The full
			map is below.
		</div>
	{/if}

	<div class="map-card">
		<section class="plot-col">
			<h2 class="chart-h2">Positions on the economy and on personal choices</h2>

			<div class="legend-row">
				{#if highlighted}
					<span><span class="lg-pin" aria-hidden="true"></span>{highlighted.name}</span>
				{/if}
				<span><span class="lg-size" aria-hidden="true"></span>Companies, sized by PAC dollars</span>
				<span><span class="lg-shade" aria-hidden="true"></span>Where most sit</span>
				<label class="sd-toggle">
					<input type="checkbox" bind:checked={showSd} />
					Uncertainty
				</label>
			</div>

			<div class="zoom-row">
				<span class="zoom-label">Zoom</span>
				<div role="group" aria-label="Zoom" class="zoom-group">
					<button
						type="button"
						class="zoom-btn"
						aria-label="Zoom out"
						title="Zoom out"
						disabled={!canZoomOut}
						onclick={zoomOut}
					>
						<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true">
							<path d="M3.5 8h9" />
						</svg>
					</button>
					<button
						type="button"
						class="zoom-btn"
						aria-label="Zoom in"
						title="Zoom in"
						disabled={!canZoomIn}
						onclick={zoomIn}
					>
						<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true">
							<path d="M8 3.5v9M3.5 8h9" />
						</svg>
					</button>
					<button
						type="button"
						class="zoom-btn"
						class:on={atFit}
						aria-label="Fit to data"
						aria-pressed={atFit}
						title="Fit to data"
						onclick={zoomFit}
					>
						<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
							<path d="M2 5.5V2.5h3M11 2.5h3v3M14 10.5v3h-3M5 13.5H2v-3" />
						</svg>
					</button>
				</div>
			</div>

			<p class="view-note" class:warn={note.warn}>
				<strong>{note.title}</strong>
				{note.text}
			</p>

			<div class="plot-grid">
				<div></div>
				<div class="axis-top">
					<div>↑ Fewer government rules on personal choices</div>
					<div class="axis-eg">e.g. abortion access, legal marijuana, fewer gun restrictions</div>
				</div>

				<div class="y-ticks" aria-hidden="true">
					{#each ticks.y as t (t.v)}
						<span style="top: {t.pos}%" class:zero={t.zero}>{t.label}</span>
					{/each}
				</div>

				<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
				<div
					class="plot-box"
					class:pannable={canPan}
					class:dragging
					id="the-plot"
					bind:this={plotEl}
					data-testid="public-alignment-plot"
					role="img"
					aria-label="Scatter plot of {data.count} companies by economy and personal-choices score. The company list beside the plot names every one of them."
					onmouseover={onPlotHover}
					onmouseout={() => (activeId = null)}
					onfocusin={onPlotHover}
					onfocusout={() => (activeId = null)}
					onpointerdown={onPointerDown}
					onwheel={onWheel}
				>
					{#each cells as k (k.k)}
						<div
							class="cell"
							aria-hidden="true"
							style="left: {k.l}%; top: {k.t}%; width: {k.w}%; height: {k.h}%; opacity: {k.op}"
						></div>
					{/each}

					{#each ticks.x as t (t.v)}
						<div class="grid-v" class:zero={t.zero} aria-hidden="true" style="left: {t.pos}%"></div>
					{/each}
					{#each ticks.y as t (t.v)}
						<div class="grid-h" class:zero={t.zero} aria-hidden="true" style="top: {t.pos}%"></div>
					{/each}

					{#each ellipses as e (e.id)}
						<div
							class="sd-ellipse"
							aria-hidden="true"
							style="left: {e.l}%; top: {e.t}%; width: {e.w}%; height: {e.h}%"
						></div>
					{/each}

					{#if pin && !pin.outside}
						<div
							class="pin-ellipse"
							aria-hidden="true"
							style="left: {pin.l}%; top: {pin.t}%; width: {pin.ew}%; height: {pin.eh}%"
						></div>
					{/if}

					{#each dots as d (d.c.entity_id)}
						{@const isActive = active?.entity_id === d.c.entity_id}
						<span
							class="dot"
							class:outside={d.outside}
							class:active={isActive}
							aria-hidden="true"
							data-id={d.c.entity_id}
							data-testid="map-dot-{d.c.entity_id}"
							title="{d.c.name} · economy {signed(d.c.economy)}, choices {signed(d.c.choices)}"
							style="left: {d.l}%; top: {d.t}%; width: {d.size}px; height: {d.size}px; margin: {-d.size /
								2}px 0 0 {-d.size / 2}px"
						></span>
					{/each}

					{#each labels as b (b.id)}
						<span
							class="dot-label"
							aria-hidden="true"
							style="left: {b.l}%; top: {b.t}%; transform: {b.tx}">{b.text}</span
						>
					{/each}

					{#if pin}
						<div class="pin-anchor" style="left: {pin.l}%; top: {pin.t}%">
							<span class="pin-ring" aria-hidden="true"></span>
							<span class="pin-core" aria-hidden="true"></span>
							<span class="pin-tags">
								<span class="pin-mono" aria-hidden="true">{monogram(pin.c.name)}</span>
								<span class="pin-name">{pin.c.name}</span>
							</span>
						</div>
					{/if}

					{#each corners as q, i (i)}
						<span class="corner" style={q.pos} aria-hidden="true">{q.n}</span>
					{/each}
				</div>

				<div></div>
				<div class="x-ticks" aria-hidden="true">
					{#each ticks.x as t (t.v)}
						<span style="left: {t.pos}%" class:zero={t.zero}>{t.label}</span>
					{/each}
				</div>

				<div></div>
				<div class="axis-bottom">
					<span>
						<strong>← More active government</strong><br />
						e.g. higher corporate taxes, more regulation, a higher minimum wage
					</span>
					<span class="right">
						<strong>More market-led →</strong><br />
						e.g. lower corporate taxes, less regulation, wages set by the market
					</span>
				</div>

				<div></div>
				<div class="axis-foot">
					<div>↓ More government rules on personal choices</div>
					<div class="axis-eg">e.g. abortion limits, drug bans, gun background checks</div>
				</div>
			</div>
		</section>

		<aside class="side" data-testid="map-company-list">
			<div class="side-head">
				<h2 class="display side-h2">Companies</h2>
				<label class="side-search">
					<svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8">
						<circle cx="7" cy="7" r="5" /><path d="M11 11l4 4" />
					</svg>
					<span class="sr-only">Find a company</span>
					<input
						type="search"
						bind:value={query}
						placeholder="Find a company, e.g. PepsiCo"
						autocomplete="off"
					/>
				</label>
				<label class="side-sort">
					<span class="sr-only">Sort companies</span>
					Sort:
					<select bind:value={sort}>
						{#each sorts as o (o.id)}
							<option value={o.id}>{o.label}</option>
						{/each}
					</select>
				</label>
			</div>

			<div class="side-rows">
				{#each visibleRows as c (c.entity_id)}
					{@const isPin = highlighted?.entity_id === c.entity_id}
					<div class="row" class:is-pin={isPin}>
						<span class="row-dot" class:pin={isPin} aria-hidden="true"></span>
						<div class="row-main">
							<a href="/e/{c.slug}">{c.name}</a>
							<div class="row-meta">
								Economy {signed(c.economy)}
								<span class="muted-13">±{Math.round(c.economy_sd ?? 0)}</span>
								· choices {signed(c.choices)}
								<span class="muted-13">±{Math.round(c.choices_sd ?? 0)}</span>
							</div>
							<div class="row-meta">
								{money(c.dollars_mapped ?? 0)} to {c.recipients ?? 0} lawmakers
							</div>
						</div>
						<button
							type="button"
							class="row-locate"
							aria-label="Show {c.name} on the map"
							onclick={() => locate(c)}
						>
							<svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6">
								<circle cx="8" cy="8" r="4.5" /><path d="M8 1v3M8 12v3M1 8h3M12 8h3" />
							</svg>
						</button>
					</div>
				{/each}

				{#if visibleRows.length === 0}
					<p class="row-empty">No company matches “{query}”.</p>
				{/if}
			</div>

			{#if !query.trim() && shown < sorted.length}
				<button type="button" class="more-btn" onclick={() => (shown = sorted.length)}>
					Show all {sorted.length} companies
				</button>
			{/if}
		</aside>
	</div>

	<p class="footnote">
		Only companies with a registered federal corporate PAC can appear here. Foreign-owned companies
		are barred by law from having one, and most private companies never form one, so absence from
		this map is not a statement about a company's politics.
	</p>
</main>

<style>
	.wrap {
		max-width: 1160px;
		margin: 0 auto;
		padding: 24px 16px 64px;
	}

	.page-h1 {
		font-size: 40px;
		line-height: 1.1;
		margin: 0 0 10px;
	}

	.lead {
		font-size: 16px;
		line-height: 1.5;
		margin: 0 0 16px;
		max-width: 72ch;
	}

	.highlight-note {
		display: flex;
		align-items: center;
		gap: 12px;
		font-size: 15px;
		line-height: 1.45;
		padding: 10px 14px;
		border: 1.5px solid var(--line);
		background: var(--card);
		border-radius: 10px;
		margin: 0 0 16px;
	}

	.highlight-note.muted {
		color: var(--muted);
	}

	.mono-badge {
		flex: none;
		width: 40px;
		height: 40px;
		border-radius: 10px;
		border: 2px solid var(--ink);
		background: var(--mustard);
		color: var(--ink);
		display: inline-flex;
		align-items: center;
		justify-content: center;
		font-weight: 800;
	}





	.zoom-group,


	.zoom-btn {
		width: 38px;
		height: 38px;
		padding: 0;
		border-radius: 10px;
		border: 2px solid var(--ink);
		background: var(--card);
		color: var(--ink);
		display: inline-flex;
		align-items: center;
		justify-content: center;
		cursor: pointer;
	}

	.zoom-btn:hover:not(:disabled) {
		background: var(--selected-soft);
	}

	.zoom-btn:disabled {
		opacity: 0.4;
		cursor: default;
	}

	.zoom-group {
		gap: 6px;
	}

	.zoom-btn.on {
		background: var(--orange);
		color: var(--orange-ink);
		box-shadow: 2px 2px 0 var(--ink);
	}

	.sd-toggle {
		display: flex;
		align-items: center;
		gap: 8px;
		min-height: 40px;
		font-size: 13px;
		font-weight: 600;
		color: var(--ink-2);
		cursor: pointer;
	}

	.sd-toggle input {
		width: 18px;
		height: 18px;
		accent-color: var(--orange);
	}



	.view-note {
		margin: 0 0 18px;
		padding: 10px 14px;
		font-size: 13px;
		line-height: 1.5;
		color: var(--ink);
		background: var(--card);
		border: 1.5px solid var(--line);
		border-radius: 10px;
	}

	.view-note.warn {
		background: var(--selected-soft);
		border-color: var(--mustard);
	}


	.plot-col {
		flex: 999 1 560px;
		min-width: 0;
	}

	.plot-grid {
		display: grid;
		grid-template-columns: 34px minmax(0, 1fr);
		column-gap: 8px;
		row-gap: 8px;
	}

	.axis-top,
	.axis-foot {
		text-align: center;
		font-size: 13px;
		font-weight: 700;
		color: var(--ink-2);
	}

	.axis-foot {
		font-weight: 600;
		color: var(--muted);
	}

	.axis-bottom {
		display: flex;
		justify-content: space-between;
		font-size: 12px;
		font-weight: 600;
		color: var(--muted);
		gap: 10px;
	}

	.y-ticks {
		position: relative;
		font-size: 11px;
		color: var(--muted);
	}

	.y-ticks span {
		position: absolute;
		right: 0;
		transform: translateY(-50%);
	}

	.x-ticks {
		position: relative;
		height: 14px;
		font-size: 11px;
		color: var(--muted);
	}

	.x-ticks span {
		position: absolute;
		transform: translateX(-50%);
	}

	.y-ticks span.zero,
	.x-ticks span.zero {
		font-weight: 800;
		color: var(--ink);
	}

	.plot-box {
		position: relative;
		aspect-ratio: 4 / 3;
		background: var(--card);
		border: 2.5px solid var(--ink);
		border-radius: 6px;
		box-shadow: 4px 4px 0 var(--ink);
		overflow: hidden;
	}

	.plot-box.pannable {
		cursor: grab;
		touch-action: none;
	}

	.plot-box.dragging {
		cursor: grabbing;
	}

	.cell {
		position: absolute;
		background: var(--control);
		pointer-events: none;
	}

	.grid-h,
	.grid-v {
		position: absolute;
		background: var(--line-soft);
		pointer-events: none;
	}

	.grid-h {
		left: 0;
		right: 0;
		height: 1px;
		margin-top: -1px;
	}

	.grid-v {
		top: 0;
		bottom: 0;
		width: 1px;
		margin-left: -1px;
	}

	.grid-h.zero,
	.grid-v.zero {
		background: var(--control);
	}

	.grid-h.zero {
		height: 2px;
	}

	.grid-v.zero {
		width: 2px;
	}

	.sd-ellipse {
		position: absolute;
		transform: translate(-50%, -50%);
		border-radius: 50%;
		border: 1px solid var(--control);
		opacity: 0.3;
		pointer-events: none;
	}

	.pin-ellipse {
		position: absolute;
		transform: translate(-50%, -50%);
		border-radius: 50%;
		background: var(--orange-soft);
		border: 1.5px dashed var(--orange);
		opacity: 0.85;
		pointer-events: none;
	}

	.dot {
		position: absolute;
		border-radius: 50%;
		background: var(--ink-2);
		opacity: 0.75;
		box-shadow: 0 0 0 1px var(--card);
		box-sizing: border-box;
		cursor: pointer;
	}

	.dot.outside {
		background: transparent;
		border: 1.5px solid var(--control);
		opacity: 0.9;
	}

	.dot.active {
		background: var(--orange-2);
		opacity: 1;
		z-index: 6;
	}

	.dot-label {
		position: absolute;
		padding: 1px 5px;
		font-size: 11px;
		font-weight: 600;
		line-height: 15px;
		background: var(--card);
		border: 1px solid var(--line);
		border-radius: 4px;
		white-space: nowrap;
		color: var(--ink);
		pointer-events: none;
	}

	.pin-anchor {
		position: absolute;
		width: 0;
		height: 0;
		z-index: 8;
	}

	.pin-ring {
		position: absolute;
		left: -15px;
		top: -15px;
		width: 30px;
		height: 30px;
		border-radius: 50%;
		border: 3px solid var(--orange);
		box-shadow: 0 0 0 1.5px var(--card);
		box-sizing: border-box;
	}

	.pin-core {
		position: absolute;
		left: -5px;
		top: -5px;
		width: 10px;
		height: 10px;
		border-radius: 50%;
		background: var(--orange);
	}

	.pin-tags {
		position: absolute;
		left: 18px;
		top: -11px;
		display: flex;
		gap: 5px;
		align-items: center;
		white-space: nowrap;
	}

	.pin-mono {
		padding: 1px 5px;
		border-radius: 6px;
		border: 1.5px solid var(--ink);
		background: var(--mustard);
		font-size: 11px;
		font-weight: 800;
		box-shadow: 2px 2px 0 var(--ink);
	}

	.pin-name {
		padding: 1px 6px;
		border-radius: 4px;
		border: 1.5px solid var(--ink);
		background: var(--selected-soft);
		font-size: 12px;
		font-weight: 800;
	}

	.corner {
		position: absolute;
		padding: 3px 9px;
		font-size: 11px;
		font-weight: 700;
		color: var(--ink-2);
		background: var(--paper);
		border: 1.5px solid var(--line);
		border-radius: 999px;
		white-space: nowrap;
	}













	.lg-size,
	.lg-shade,
	
	.lg-size {
		background: var(--ink-2);
		opacity: 0.75;
	}

	.lg-shade {
		border-radius: 3px;
		background: var(--control);
		opacity: 0.35;
	}






















	.more-btn {
		margin-top: 12px;
		border: 2px solid var(--ink);
		background: var(--card);
		border-radius: 999px;
		padding: 10px 18px;
		font-size: 14px;
		font-weight: 700;
		color: var(--ink);
		cursor: pointer;
		box-shadow: 2px 2px 0 var(--ink);
	}

	.footnote {
		margin-top: 28px;
		font-size: 13px;
		line-height: 1.5;
		color: var(--muted);
		border-top: 1px solid var(--line);
		padding-top: 12px;
	}

	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		padding: 0;
		margin: -1px;
		overflow: hidden;
		clip: rect(0, 0, 0, 0);
		white-space: nowrap;
		border: 0;
	}

	.page-head {
		display: flex;
		flex-wrap: wrap;
		gap: 16px 24px;
		align-items: flex-start;
		justify-content: space-between;
		margin-bottom: 18px;
	}

	.eyebrow {
		font-size: 14px;
		font-weight: 700;
		letter-spacing: 0.12em;
		text-transform: uppercase;
		color: var(--orange);
		margin-bottom: 10px;
	}

	.quiz-cta {
		flex: none;
		padding: 10px 18px;
		border-radius: 999px;
		border: 2px solid var(--ink);
		background: var(--orange);
		color: var(--orange-ink);
		box-shadow: 2px 2px 0 var(--ink);
		font-weight: 700;
		font-size: 14px;
		text-decoration: none;
	}

	.map-card {
		display: flex;
		flex-wrap: wrap;
		background: var(--card);
		border: 2.5px solid var(--ink);
		border-radius: 26px;
		box-shadow: 6px 6px 0 var(--mustard);
		overflow: hidden;
	}

	.plot-col {
		flex: 999 1 560px;
		min-width: 0;
		padding: 20px;
	}

	.chart-h2 {
		font-size: 15px;
		font-weight: 700;
		margin: 0 0 12px;
		color: var(--ink-2);
	}

	.legend-row,
	.zoom-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px 16px;
		margin-bottom: 10px;
		font-size: 12px;
		color: var(--ink-2);
	}

	.legend-row > span {
		display: inline-flex;
		align-items: center;
		gap: 7px;
	}

	.zoom-label {
		font-size: 12px;
		font-weight: 700;
		color: var(--muted);
	}

	.lg-pin {
		width: 13px;
		height: 13px;
		border-radius: 50%;
		border: 3px solid var(--orange);
		box-sizing: border-box;
	}

	.side {
		flex: 1 1 320px;
		min-width: 0;
		border-left: 2px solid var(--ink);
		display: flex;
		flex-direction: column;
		background: var(--paper);
	}

	.side-head {
		padding: 16px;
		border-bottom: 1.5px solid var(--line);
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.side-h2 {
		font-size: 20px;
		margin: 0;
	}

	.side-search {
		display: flex;
		align-items: center;
		gap: 8px;
		border: 2px solid var(--ink);
		border-radius: 10px;
		background: var(--card);
		padding: 0 10px;
		color: var(--muted);
	}

	.side-search input {
		flex: 1;
		min-width: 0;
		border: none;
		background: transparent;
		padding: 9px 0;
		font: inherit;
		font-size: 14px;
		color: var(--ink);
	}

	.side-search input:focus {
		outline: none;
	}

	.side-sort {
		font-size: 13px;
		font-weight: 600;
		color: var(--muted);
		display: flex;
		align-items: center;
		gap: 6px;
	}

	.side-sort select {
		flex: 1;
		min-width: 0;
		border: 1.5px solid var(--control);
		border-radius: 8px;
		background: var(--card);
		padding: 6px 8px;
		font: inherit;
		font-size: 13px;
		font-weight: 700;
		color: var(--ink);
	}

	.side-rows {
		flex: 1;
		overflow-y: auto;
		max-height: 620px;
	}

	.row {
		display: flex;
		align-items: flex-start;
		gap: 10px;
		padding: 10px 14px;
		border-bottom: 1px solid var(--line-soft);
	}

	.row.is-pin {
		background: var(--selected-soft);
	}

	.row-dot {
		flex: none;
		margin-top: 5px;
		width: 9px;
		height: 9px;
		border-radius: 50%;
		background: var(--ink-2);
		opacity: 0.7;
	}

	.row-dot.pin {
		background: var(--orange);
		opacity: 1;
		box-shadow: 0 0 0 2.5px var(--orange-soft);
	}

	.row-main {
		flex: 1;
		min-width: 0;
	}

	.row-main a {
		font-weight: 700;
		font-size: 14px;
		color: var(--ink);
	}

	.row-meta {
		font-size: 12px;
		color: var(--muted);
		font-variant-numeric: tabular-nums;
	}

	.row-locate {
		flex: none;
		width: 30px;
		height: 30px;
		border-radius: 50%;
		border: 1.5px solid var(--control);
		background: var(--card);
		color: var(--ink-2);
		display: inline-flex;
		align-items: center;
		justify-content: center;
		cursor: pointer;
	}

	.row-locate:hover {
		background: var(--selected-soft);
		color: var(--ink);
	}

	.row-empty {
		padding: 16px;
		font-size: 13px;
		color: var(--muted);
		margin: 0;
	}

	.axis-eg {
		font-weight: 400;
		font-size: 11px;
		color: var(--muted);
		margin-top: 2px;
	}

	.axis-bottom .right {
		text-align: right;
	}

	@media (max-width: 880px) {
		.side {
			border-left: 0;
			border-top: 2px solid var(--ink);
		}
	}

	@media (max-width: 640px) {
		.page-h1 {
			font-size: 28px;
		}
		.plot-grid {
			grid-template-columns: 26px minmax(0, 1fr);
		}
		.pin-tags {
			display: none;
		}
	}
</style>
```

---

## 7. What to return

Full replacement contents for `+page.svelte` (and `+page.server.ts` only if the load
must change). Keep the comments explaining non-obvious choices, and say what you traded
off between readability and honesty of the axes.
