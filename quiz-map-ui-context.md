# Context: the corpoethics *report* (quiz) alignment map

You are working on one page in an existing SvelteKit 2 / Svelte 5 app.
Return revised code for the files below. Do not restructure the app.

Route: `/r/{profileId}/map` — `web/src/routes/r/[id]/map/+page.svelte` (1306 lines)
and `+page.server.ts`.

> This file describes the page **as it stands today**, after the mockups3 redesign.
> It is not a list of things to change.

---

## 1. What the page is

After someone takes the quiz they get a private report at `/r/{id}`. This page is that
report's own alignment map. On two political axes it plots:

- **the reader** ("you"), from their answers to political statements
- **the companies behind the products they listed** (`kind: "owner"`)
- **suggested swaps** (`kind: "alternative"`)
- **every other placed company**, faint, as a backdrop

- **x = economy** (−100 … +100). Right = less government involvement in the economy.
- **y = choices** (−100 … +100). Up = fewer government rules on personal choices.

Position comes from how the lawmakers a company's corporate PAC funded actually voted,
weighted by dollars. **Not** a party label.

The sibling public page is `/map`: all 453 placed companies, no "you" dot, with zoom
and pan. Keep them visually consistent; do not merge them.

---

## 2. The defining fact: almost nothing of the reader's is placeable

Measured from six real reports in production:

```
profile    mode     companies   placed   products
419d1772   both        24          0         6
882a464c   values       1          0         1
c225bef7   values       1          1         1
fa7b4781   both        12          1        12
051be394   both         3          1         3
059c218a   both         6          0         1
```

**3 of 47 — about 6%.** Two of six reports could place nothing at all.

This will not improve soon. Only a company with a **registered federal corporate PAC**
can be placed; foreign-owned companies are barred by law from having one, and most
private companies never form one. Of 280,334 companies and brands in the database only
746 have any PAC money.

**So the sparse and empty cases are the primary design target.** A design that looks
good with 20 dots and sad with 0 is the wrong design for this page.

---

## 3. How the page currently answers that

- **It loads two endpoints in parallel** (`+page.server.ts`): the profile's own map and
  `/v1/politics/map`. The second supplies all 453 placed companies, drawn faintly
  behind with density shading, so the plot is never empty. A failed backdrop load does
  not fail the page.
- **A note above the plot** states plainly how many of this report's companies can be
  placed and why the rest cannot — so an empty plot reads as a finding about corporate
  PAC disclosure, not a broken page.
- **"Your companies — n of m placed"** heads the ranked list, repeating that fact where
  the reader is actually looking.
- **"Nearest on the map"** lists the three placed companies closest to the reader, so
  there is a real answer even when none of their own can be placed.
- **Unplaced rows name the product and the reason**: "Makes your Aveeno · no federal
  corporate PAC on record". The old wording, "Not enough political money to place",
  implied the company spends nothing and was wrong.
- **Legend** counts what it labels — "Behind your products (n)", "Swaps (n)" — plus the
  backdrop and density keys, and an "Uncertainty" toggle drawing ±1 SD ellipses.
- **Product filter** (`Products: …`) with `role="menuitemcheckbox"` items; unchecking a
  product removes its dots immediately.
- **Dashed link lines** join an owner to its alternatives on hover/focus only.

---

## 4. Data

`GET /v1/profiles/{id}/map` plus `GET /v1/politics/map`. Real abridged response:

```json
{
  "profile_id": "419d1772-…",
  "mode": "both",
  "has_political_position": true,
  "you": { "economy": 0, "choices": 17, "answered_economy": 4, "answered_choices": 4 },
  "products": [
    { "id": "Aveeno", "label": "Aveeno", "owner": "cbd3ef39-…",
      "alternatives": ["4e62b00e-…", "e59ea30c-…"] }
  ],
  "companies": [
    { "entity_id": "96c57aa4-…", "slug": "1-step-software-inc",
      "name": "1 Step Software Inc", "kind": "alternative", "product": "Believe",
      "economy": null, "choices": null, "distance": null, "values": 100,
      "placed": false }
  ]
}
```

- `kind` is `"owner"` or `"alternative"`; the same `entity_id` can recur under
  different `product`s.
- `placed: false` means `economy`/`choices`/`distance` are **null**. Most rows.
- `you.economy`/`you.choices` are null until 2 political statements are answered on that
  axis; `has_political_position` gates drawing "you" at all.
- The backdrop rows carry `economy_sd`, `choices_sd`, `dollars_mapped`, `recipients`.

**A data-quality caveat to design around, not hide:** suggested alternatives are
currently poor. That real report offers `1 Step Software Inc`, `1 Up Nutrition` and
`""dirty""` as swaps for a cosmetics brand — alphabetically-first, not relevant. Being
fixed in the backend separately; the UI should not present junk swaps with the same
confidence as good ones.

---

## 5. Design system — use these, do not invent colours

From `src/lib/theme.css`. **One theme only — no dark mode.**

```
--paper #f3e9d2   --card #fbf4e4    --ink #3b2a1e     --ink-2 #5a4636
--muted #6e5a48   --line #d9c4a0    --line-soft #e6d6b6
--fill #eadbbe    --control #8c735a
--orange #b04e17  --orange-2 #d2691e --orange-ink #fff6e6 --orange-soft #f6d9bc
--mustard #e0a526 --mustard-soft #ebcb7a --selected-soft #f7e3b5
--olive #5e6b22   --olive-ink #4f5a1c --olive-soft #dde3b8
--blue #006fa6    --blue-soft #d4e8f3
--rust #9c3b1e    --rust-soft #f2cdbf
```

Utilities: `.display`, `.muted-13`, `.muted-14`, `.btn`, `.btn-primary`,
`.btn-secondary`, `.card-box`, `.wrap`. House style: thick ink borders, hard offset
shadows, rounded pills, no gradients.

The public map `/map` uses a 4/3 plot, pill-free icon zoom buttons (`−`, `+`, fit),
drag-and-wheel panning, density shading and ±1 SD ellipses. Borrowing is encouraged.
**This page has no zoom or pan yet** — it is fixed at −100…100.

---

## 6. Hard constraints — breaking these fails the build or the tests

The Playwright suite is unusually strict about geometry here.

1. **`data-testid="alignment-plot"` must stay SQUARE** — `|width − height| ≤ 2px`,
   asserted at **both** 1280px and 390px.
2. **`data-testid="alignment-list-panel"` height must match `.chart-col` height within
   4px** at 1280px. Both the testid and the `.chart-col` class are depended on.
3. Keep these hooks:
   - `data-testid="map-dot-{entity_id}"` on each of the reader's company marks
   - `data-testid="map-dot-you"` on the reader's mark
   - `data-testid="map-tooltip"` — appears on hovering a dot
   - `data-testid="map-link-line"` — hovering one owner yields **exactly one** in the
     test fixture
   - `data-testid="map-own-head"` and `data-testid="map-nearest"`
4. A product filter labelled `Products: …` opening `role="menuitemcheckbox"` items.
5. A link back to the report labelled **"Back to your report"**.
6. **Svelte 5 runes only.** No `export let`, no stores, no `$:`.
7. **No external requests.** No CDN, no fonts, no logo or favicon fetching.
8. Every company reachable by keyboard with a meaningful label.
9. Responsive to 390px, no horizontal page scroll.
10. Server load stays in `+page.server.ts`, and a failed backdrop must not fail the page.

---

## 7. Current source

### `src/routes/r/[id]/map/+page.server.ts`
```ts
import { error } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';

export const load: PageServerLoad = async ({ params, fetch }) => {
	const api = createServerApi(fetch);

	// Two loads in parallel. The report's own map carries the reader's position and
	// their companies; the public map supplies every placed company as background.
	// Without that backdrop this page is usually blank — across six real reports only
	// 3 of 47 companies could be placed, and two reports plotted nothing at all.
	const [own, all] = await Promise.all([
		api.GET('/v1/profiles/{id}/map', { params: { path: { id: params.id } } }),
		api.GET('/v1/politics/map')
	]);

	if (own.response?.status === 404 || own.response?.status === 400) {
		throw error(404, 'This alignment map could not be found.');
	}
	if (own.error || !own.data) {
		throw error(502, own.error?.detail || 'Could not load the alignment map right now.');
	}

	return {
		profileId: params.id,
		map: own.data,
		// A failed backdrop is not worth failing the page over; it just renders empty.
		allCompanies: all.data?.companies ?? []
	};
};
```

### `src/routes/r/[id]/map/+page.svelte`
```svelte
<script lang="ts">
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	const map = $derived(data.map);
	const profileId = $derived(data.profileId);

	let selectedProducts = $state<Record<string, boolean>>({});
	let menuOpen = $state(false);
	let activeId = $state<string | null>(null); // entity_id or 'you'
	let showSd = $state(false);

	$effect(() => {
		const next: Record<string, boolean> = {};
		for (const p of map.products ?? []) {
			next[p.id] = true;
		}
		selectedProducts = next;
	});

	const products = $derived(map.products ?? []);
	const companies = $derived(map.companies ?? []);

	const shownProducts = $derived(products.filter((p) => selectedProducts[p.id]));
	const allOn = $derived(products.length > 0 && shownProducts.length === products.length);
	const noneOn = $derived(shownProducts.length === 0);

	const menuLabel = $derived.by(() => {
		if (allOn) return 'All';
		if (noneOn) return 'None';
		if (shownProducts.length === 1) return shownProducts[0].label;
		return `${shownProducts.length} of ${products.length}`;
	});

	const visibleEntityIds = $derived.by(() => {
		const set = new Set<string>();
		for (const p of shownProducts) {
			set.add(p.owner);
			for (const aid of p.alternatives ?? []) {
				set.add(aid);
			}
		}
		return set;
	});

	const companyById = $derived.by(() => {
		const m = new Map<string, (typeof companies)[number]>();
		for (const c of companies) {
			if (!m.has(c.entity_id) || c.kind === 'owner') {
				m.set(c.entity_id, c);
			}
		}
		return m;
	});

	const placedDots = $derived(
		companies.filter(
			(c) =>
				c.placed &&
				c.economy != null &&
				c.choices != null &&
				visibleEntityIds.has(c.entity_id)
		)
	);

	const unplacedList = $derived(
		companies.filter((c) => !c.placed && visibleEntityIds.has(c.entity_id))
	);

	const rankedPlaced = $derived(
		[...placedDots].sort((a, b) => (a.distance ?? 9999) - (b.distance ?? 9999))
	);

	// ── backdrop ─────────────────────────────────────────────────────────────
	// Every placed company in the database, drawn faintly behind the reader's own.
	// Across six real reports only 3 of 47 of a reader's companies could be placed
	// and two reports plotted nothing at all, so without this the page is blank and
	// reads as broken rather than as a finding.
	const allCompanies = $derived(data.allCompanies ?? []);

	const mineIds = $derived(new Set(companies.map((c) => c.entity_id)));

	const backdrop = $derived(
		allCompanies.filter((c) => !mineIds.has(c.entity_id))
	);

	const maxDollars = $derived(Math.max(1, ...allCompanies.map((c) => c.dollars_mapped ?? 0)));

	function backdropSize(c: { dollars_mapped?: number }): number {
		return 4 + Math.sqrt((c.dollars_mapped ?? 0) / maxDollars) * 8;
	}

	// Density shading, so a cluster of 150 does not read like a cluster of 15.
	const CELLS = 12;
	const backdropCells = $derived.by(() => {
		const counts = new Map<string, number>();
		for (const c of allCompanies) {
			const cx = Math.min(CELLS - 1, Math.floor(((c.economy + 100) / 200) * CELLS));
			const cy = Math.min(CELLS - 1, Math.floor(((100 - c.choices) / 200) * CELLS));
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
				op: 0.05 + (n / max) * 0.22
			};
		});
	});

	// When few or none of the reader's own companies are placed, the nearest placed
	// companies to them are still a real answer to "who stands where I do".
	const nearestToYou = $derived.by(() => {
		if (!map.has_political_position) return [];
		const ye = map.you?.economy ?? 0;
		const yc = map.you?.choices ?? 0;
		return backdrop
			.map((c) => ({
				c,
				d: Math.round(Math.hypot(c.economy - ye, c.choices - yc))
			}))
			.sort((a, b) => a.d - b.d)
			.slice(0, 3);
	});

	// Each dot is really an ellipse: ±1 SD from resampling the lawmakers funded.
	const bdEllipses = $derived.by(() => {
		if (!showSd) return [];
		return allCompanies.map((c) => ({
			id: c.entity_id,
			l: (c.economy + 100) / 2,
			b: (c.choices + 100) / 2,
			w: ((c.economy_sd ?? 0) * 2) / 2,
			h: ((c.choices_sd ?? 0) * 2) / 2
		}));
	});

	const placedCount = $derived(companies.filter((c) => c.placed).length);
	const ownerCount = $derived(companies.filter((c) => c.kind === 'owner').length);
	const altCount = $derived(companies.filter((c) => c.kind === 'alternative').length);

	// "Not enough political money" overclaims: it implies the company spends nothing.
	// What we actually know is that no federal corporate PAC is on record.
	function unplacedReason(): string {
		return 'no federal corporate PAC on record';
	}

	const youX = $derived(map.you?.economy ?? 0);
	const youY = $derived(map.you?.choices ?? 0);
	const youAnswered = $derived(
		(map.you?.answered_economy ?? 0) + (map.you?.answered_choices ?? 0)
	);

	function pct(v: number): string {
		return `${(v + 100) / 2}%`;
	}

	function signed(v: number): string {
		const r = Math.round(v);
		return r > 0 ? `+${r}` : String(r);
	}

	function shortName(name: string): string {
		if (name.length <= 20) return name;
		return name.slice(0, 18).trim() + '…';
	}

	// Dashed ink links connecting owner <-> alternatives ONLY on hover/focus/click.
	const activeLinks = $derived.by(() => {
		if (!activeId || activeId === 'you') return [];
		const out: { left: string; bottom: string; len: string; angle: string }[] = [];
		for (const p of shownProducts) {
			const owner = companyById.get(p.owner);
			if (!owner || !owner.placed || owner.economy == null || owner.choices == null) continue;
			for (const aid of p.alternatives ?? []) {
				if (activeId !== p.owner && activeId !== aid) continue;
				const alt = companyById.get(aid);
				if (!alt || !alt.placed || alt.economy == null || alt.choices == null) continue;
				const dx = (alt.economy - owner.economy) / 2;
				const dy = (alt.choices - owner.choices) / 2;
				out.push({
					left: pct(owner.economy),
					bottom: pct(owner.choices),
					len: `${Math.sqrt(dx * dx + dy * dy)}%`,
					angle: `${(-Math.atan2(dy, dx) * 180) / Math.PI}deg`
				});
			}
		}
		return out;
	});

	const tooltip = $derived.by(() => {
		if (!activeId) return null;
		if (activeId === 'you') {
			return {
				name: 'You',
				kind: `From your answers to ${youAnswered} questions`,
				x: signed(youX),
				y: signed(youY),
				line1: 'Self-description isn’t used here',
				line2: '',
				left: pct(youX),
				bottom: `calc(${pct(youY)} + 22px)`,
				shift: youX > 10 ? 'translateX(-100%)' : 'none'
			};
		}
		const hit = placedDots.find((c) => c.entity_id === activeId);
		if (!hit || hit.economy == null || hit.choices == null) return null;
		return {
			name: hit.name,
			kind: `${hit.kind === 'owner' ? 'Makes your' : 'Swap for'} ${hit.product}`,
			x: signed(hit.economy),
			y: signed(hit.choices),
			line1: hit.distance != null ? `${hit.distance} points from you` : '',
			line2: hit.values != null ? `Values match: ${hit.values}%` : '',
			left: pct(hit.economy),
			bottom: `calc(${pct(hit.choices)} + 22px)`,
			shift: hit.economy > 10 ? 'translateX(-100%)' : 'none'
		};
	});

	function toggleAll() {
		const next: Record<string, boolean> = {};
		const target = !allOn;
		for (const p of products) next[p.id] = target;
		selectedProducts = next;
		activeId = null;
	}

	function toggleProduct(id: string) {
		selectedProducts = { ...selectedProducts, [id]: !selectedProducts[id] };
		activeId = null;
	}
</script>

<svelte:head>
	<title>Alignment map · corpoethics</title>
</svelte:head>

<main class="wrap map-main">
	<div class="map-top">
		<div class="map-intro">
			<div class="eyebrow">Your report · Alignment map</div>
			<div class="eyebrow-line">Your report · Alignment map</div>
			<h1 class="display map-h1">Where you and the companies behind your stuff stand</h1>
			<p class="map-lead">
				Everyone is placed on the same scale. Your dot comes from your answers. A company’s dot
				comes from how the lawmakers it funds voted on the same questions, weighted by how much
				money each one got. The closer a dot is to yours, the more closely that company’s political
				money matches your views.
			</p>
		</div>
		<a href="/r/{profileId}" class="btn btn-secondary back-btn">← Back to your report</a>
	</div>

	{#if !map.has_political_position}
		<section class="card-shadow empty-map">
			<h2 class="display">No political position on this report</h2>
			<p>
				This report doesn’t include political answers yet. You can add political questions anytime
				by editing your answers.
			</p>
			<a href="/r/{profileId}" class="btn btn-primary">Back to your report</a>
		</section>
	{:else}
		<section aria-label="Alignment map" class="card-shadow map-shell">
			<!-- Left: square plot -->
			<div class="chart-col">
				<div class="chart-head">
					<h2 class="chart-h2">Positions on the economy and on personal choices, −100 to 100</h2>
					<div class="legend">
						<span class="leg-item">
							<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="#3B2A1E" stroke-width="2.5" aria-hidden="true">
								<circle cx="12" cy="12" r="9" />
								<circle cx="12" cy="12" r="3.5" fill="#3B2A1E" />
							</svg>
							You
						</span>
						<span class="leg-item">
							<span class="leg-owner" aria-hidden="true"></span>
							Behind your products ({ownerCount})
						</span>
						<span class="leg-item">
							<span class="leg-alt" aria-hidden="true"></span>
							Swaps ({altCount})
						</span>
						<span class="leg-item">
							<span class="leg-bd" aria-hidden="true"></span>
							All {backdrop.length} placed companies, sized by PAC dollars
						</span>
						<span class="leg-item">
							<span class="leg-shade" aria-hidden="true"></span>
							Where most sit
						</span>
						<label class="leg-toggle">
							<input type="checkbox" bind:checked={showSd} />
							Uncertainty
						</label>
					</div>
				</div>

				<p class="map-note">
					<strong>
						{placedCount} of {companies.length}
						{companies.length === 1 ? 'company' : 'companies'} in this report can be placed.
					</strong>
					Only a company with a registered federal corporate PAC has a position, so the rest have
					no dot. The faint field behind is every placed company, for scale.
				</p>

				<div class="plot-stack">
					<div class="axis-row">
						<div class="y-spacer"></div>
						<div class="axis-center">
							<strong>↑ Fewer government rules on personal choices</strong><br />
							e.g. abortion access, legal marijuana, fewer gun restrictions
						</div>
					</div>

					<div class="axis-row">
						<div class="y-ticks" aria-hidden="true">
							<span>100</span>
							<span>0</span>
							<span>−100</span>
						</div>

						<div class="plot-box" data-testid="alignment-plot">
							<!-- Every placed company, faint, so the plot is never empty -->
							{#each backdropCells as k (k.k)}
								<div
									class="bd-cell"
									aria-hidden="true"
									style="left: {k.l}%; top: {k.t}%; width: {k.w}%; height: {k.h}%; opacity: {k.op}"
								></div>
							{/each}
							{#each bdEllipses as e (e.id)}
								<div
									class="bd-ellipse"
									aria-hidden="true"
									style="left: {e.l}%; bottom: {e.b}%; width: {e.w}%; height: {e.h}%"
								></div>
							{/each}
							{#each backdrop as c (c.entity_id)}
								{@const s = backdropSize(c)}
								<span
									class="bd-dot"
									aria-hidden="true"
									title="{c.name} · economy {signed(c.economy)}, choices {signed(c.choices)}"
									style="left: {pct(c.economy)}; bottom: {pct(c.choices)}; width: {s}px; height: {s}px; margin: 0 0 {-s /
										2}px {-s / 2}px"
								></span>
							{/each}

							<!-- Gridlines every 50, darker 0 lines -->
							<div aria-hidden="true" class="grid-h" style="top: 25%"></div>
							<div aria-hidden="true" class="grid-h zero" style="top: 50%"></div>
							<div aria-hidden="true" class="grid-h" style="top: 75%"></div>
							<div aria-hidden="true" class="grid-v" style="left: 25%"></div>
							<div aria-hidden="true" class="grid-v zero" style="left: 50%"></div>
							<div aria-hidden="true" class="grid-v" style="left: 75%"></div>

							<!-- Hover/focus dashed link lines -->
							{#each activeLinks as link, i (i)}
								<div
									aria-hidden="true"
									class="link-line"
									data-testid="map-link-line"
									style="left: {link.left}; bottom: {link.bottom}; width: {link.len}; transform: rotate({link.angle})"
								></div>
							{/each}

							<!-- Company dots -->
							{#each placedDots as c (c.entity_id + '-' + c.kind)}
								{@const isOwner = c.kind === 'owner'}
								{@const isSel = activeId === c.entity_id}
								{@const eco = c.economy ?? 0}
								{@const cho = c.choices ?? 0}
								<div
									class="dot-anchor"
									style="left: {pct(eco)}; bottom: {pct(cho)}"
								>
									<button
										type="button"
										class="dot-btn"
										data-testid="map-dot-{c.entity_id}"
										aria-label="{c.name}, {isOwner ? 'Makes your' : 'Swap for'} {c.product}. Economy {signed(eco)}, personal choices {signed(cho)}, {c.distance ?? 0} points from you.{c.values != null ? ` Values match ${c.values}%.` : ''}"
										onmouseenter={() => (activeId = c.entity_id)}
										onmouseleave={() => (activeId = null)}
										onfocus={() => (activeId = c.entity_id)}
										onblur={() => (activeId = null)}
										onclick={() => (activeId = isSel ? null : c.entity_id)}
									>
										<span
											class="dot-mark"
											class:owner={isOwner}
											class:alt={!isOwner}
											class:selected={isSel}
										></span>
									</button>
									<span
										aria-hidden="true"
										class="dot-label"
										class:flip-left={eco > 40}
									>
										{shortName(c.name)}
									</span>
								</div>
							{/each}

							<!-- You target mark -->
							<div class="dot-anchor" style="left: {pct(youX)}; bottom: {pct(youY)}">
								<button
									type="button"
									class="dot-btn"
									data-testid="map-dot-you"
									aria-label="You. Economy {signed(youX)}, personal choices {signed(youY)}, from your answers."
									onmouseenter={() => (activeId = 'you')}
									onmouseleave={() => (activeId = null)}
									onfocus={() => (activeId = 'you')}
									onblur={() => (activeId = null)}
									onclick={() => (activeId = activeId === 'you' ? null : 'you')}
								>
									<svg width="24" height="24" viewBox="0 0 24 24" fill="#FBF4E4" stroke="#3B2A1E" stroke-width="2.5" aria-hidden="true">
										<circle cx="12" cy="12" r="9" />
										<circle cx="12" cy="12" r="3.5" fill="#3B2A1E" />
									</svg>
								</button>
								<span aria-hidden="true" class="you-label" class:flip-left={youX > 40}>You</span>
							</div>

							<!-- Tooltip -->
							{#if tooltip}
								<div
									role="status"
									class="map-tooltip"
									data-testid="map-tooltip"
									style="left: {tooltip.left}; bottom: {tooltip.bottom}; transform: {tooltip.shift}"
								>
									<span class="tip-name">{tooltip.name}</span>
									<span class="tip-kind">{tooltip.kind}</span>
									<span class="tip-coords">
										Economy: <strong>{tooltip.x}</strong> · Personal choices: <strong>{tooltip.y}</strong>
									</span>
									{#if tooltip.line1}
										<span class="tip-line">{tooltip.line1}</span>
									{/if}
									{#if tooltip.line2}
										<span class="tip-line">{tooltip.line2}</span>
									{/if}
								</div>
							{/if}
						</div>
					</div>

					<div class="axis-row">
						<div class="y-spacer"></div>
						<div class="x-ticks" aria-hidden="true">
							<span>−100</span>
							<span>0</span>
							<span>100</span>
						</div>
					</div>

					<div class="axis-row">
						<div class="y-spacer"></div>
						<div class="x-labels">
							<span class="x-left">
								<strong>← More active government</strong><br />
								e.g. higher corporate taxes, more regulation, a higher minimum wage, easier unionizing
							</span>
							<span class="x-right">
								<strong>More market-led →</strong><br />
								e.g. lower corporate taxes, less regulation, wages set by the market
							</span>
						</div>
					</div>

					<div class="axis-row">
						<div class="y-spacer"></div>
						<div class="axis-center">
							<strong>↓ More government rules on personal choices</strong><br />
							e.g. abortion limits, drug bans, gun background checks
						</div>
					</div>
				</div>
			</div>

			<!-- Right: Closest to you panel (matches chart height on desktop) -->
			<div class="list-col" data-testid="alignment-list-panel">
				<div class="list-head-box">
					<h2 class="display list-h2">Closest to you</h2>
					<button
						type="button"
						class="filter-btn"
						aria-haspopup="true"
						aria-expanded={menuOpen}
						onclick={() => (menuOpen = !menuOpen)}
					>
						<span class="filter-prefix">Products:</span>
						<span class="filter-val">{menuLabel}</span>
						<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="#3B2A1E" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
							<path d="M6 9l6 6 6-6" />
						</svg>
					</button>

					{#if menuOpen}
						<div
							role="group"
							aria-label="Products to show"
							class="filter-menu"
							onmouseleave={() => (menuOpen = false)}
						>
							<button
								type="button"
								role="menuitemcheckbox"
								aria-checked={allOn ? 'true' : noneOn ? 'false' : 'mixed'}
								class="menu-row bold"
								onclick={toggleAll}
							>
								<span class="chk-box" class:on={allOn || !noneOn}>
									{#if allOn}
										<svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="#FBF4E4" stroke-width="4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
											<path d="M5 12l5 5 9-10" />
										</svg>
									{:else if !noneOn}
										<svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="#FBF4E4" stroke-width="4" stroke-linecap="round" aria-hidden="true">
											<path d="M6 12h12" />
										</svg>
									{/if}
								</span>
								All products
							</button>
							{#each products as p (p.id)}
								{@const on = !!selectedProducts[p.id]}
								<button
									type="button"
									role="menuitemcheckbox"
									aria-checked={on ? 'true' : 'false'}
									class="menu-row"
									onclick={() => toggleProduct(p.id)}
								>
									<span class="chk-box" class:on>
										{#if on}
											<svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="#FBF4E4" stroke-width="4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
												<path d="M5 12l5 5 9-10" />
											</svg>
										{/if}
									</span>
									{p.label}
								</button>
							{/each}
						</div>
					{/if}
				</div>

				<div class="near-head" data-testid="map-own-head">
					<span>Your companies</span>
					<span class="near-tag">{placedCount} of {companies.length} placed</span>
				</div>

				<ol class="ranked-list">
					{#each rankedPlaced as c, idx (c.entity_id + '-' + c.kind)}
						{@const isOwner = c.kind === 'owner'}
						{@const isSel = activeId === c.entity_id}
						<li
							class="rank-row"
							class:highlighted={isSel}
							onmouseenter={() => (activeId = c.entity_id)}
							onmouseleave={() => (activeId = null)}
						>
							<span class="display rank-num" class:active={isSel}>{idx + 1}</span>
							<a
								href="/e/{c.slug || c.entity_id}"
								class="rank-name"
								onfocus={() => (activeId = c.entity_id)}
								onblur={() => (activeId = null)}
							>
								{c.name}
							</a>
							<span class="dist-pill">{c.distance ?? 0} pts</span>
							<span class="rank-sub">
								<span
									class="sub-mark"
									class:owner={isOwner}
									class:alt={!isOwner}
									aria-hidden="true"
								></span>
								<span class="sub-text">
									{isOwner ? 'Makes your' : 'Swap for'} {c.product}
								</span>
							</span>
						</li>
					{/each}

					{#each unplacedList as c (c.entity_id + '-unplaced')}
						<li class="rank-row unplaced">
							<span class="display rank-num">—</span>
							<a href="/e/{c.slug || c.entity_id}" class="rank-name">{c.name}</a>
							<span class="dist-pill">—</span>
							<span class="rank-sub">
								<span class="sub-text">
									{c.kind === 'owner' ? 'Makes your' : 'Swap for'} {c.product} · {unplacedReason()}
								</span>
							</span>
						</li>
					{/each}

					{#if rankedPlaced.length === 0 && unplacedList.length === 0}
						<li class="empty-rank">Select a product above to see its companies.</li>
					{/if}
				</ol>

				{#if nearestToYou.length > 0}
					<!-- When few or none of the reader's own companies can be placed, the
					     companies nearest to them are still a real answer. -->
					<div class="near-head">
						<span>Nearest on the map</span>
						<span class="near-tag">Not yours</span>
					</div>
					<ol class="rank-list near-list" data-testid="map-nearest">
						{#each nearestToYou as n (n.c.entity_id)}
							<li class="rank-row">
								<span class="bd-mark" aria-hidden="true"></span>
								<a href="/e/{n.c.slug}" class="rank-name">{n.c.name}</a>
								<span class="dist-pill">{n.d} pts</span>
								<span class="rank-sub">
									<span class="sub-text">
										Economy {signed(n.c.economy)} · choices {signed(n.c.choices)}
									</span>
								</span>
							</li>
						{/each}
					</ol>
				{/if}
			</div>
		</section>
	{/if}
</main>

<style>

	.eyebrow-line {
		font-size: 13px;
		font-weight: 700;
		letter-spacing: 0.12em;
		text-transform: uppercase;
		color: var(--orange);
		margin-bottom: 8px;
	}

	.map-note {
		margin: 0 0 12px;
		padding: 9px 13px;
		font-size: 13px;
		line-height: 1.5;
		background: var(--card);
		border: 1.5px solid var(--line);
		border-radius: 10px;
	}

	.leg-bd {
		width: 10px;
		height: 10px;
		border-radius: 50%;
		background: var(--control);
		opacity: 0.45;
	}

	.leg-shade {
		width: 12px;
		height: 12px;
		border-radius: 3px;
		background: var(--control);
		opacity: 0.3;
	}

	.leg-toggle {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		font-size: 12px;
		font-weight: 600;
		color: var(--ink-2);
		cursor: pointer;
	}

	.leg-toggle input {
		width: 16px;
		height: 16px;
		accent-color: var(--orange);
	}

	.bd-ellipse {
		position: absolute;
		transform: translate(-50%, 50%);
		border-radius: 50%;
		border: 1px solid var(--control);
		opacity: 0.25;
		pointer-events: none;
	}

	.bd-cell {
		position: absolute;
		background: var(--control);
		pointer-events: none;
	}

	.bd-dot {
		position: absolute;
		border-radius: 50%;
		background: var(--control);
		opacity: 0.3;
		pointer-events: none;
	}

	.bd-mark {
		width: 9px;
		height: 9px;
		border-radius: 50%;
		background: var(--control);
		opacity: 0.55;
		justify-self: center;
	}

	.near-head {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: 8px;
		margin-top: 14px;
		padding-top: 12px;
		border-top: 1.5px solid var(--line);
		font-size: 11px;
		font-weight: 800;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--muted);
	}

	.near-tag {
		font-weight: 700;
		color: var(--control);
	}

	.near-list {
		margin-top: 6px;
	}
	.map-main {
		padding-top: 32px;
		padding-bottom: 64px;
		display: flex;
		flex-direction: column;
		gap: 28px;
	}

	.map-top {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-start;
		justify-content: space-between;
		gap: 20px;
	}

	.map-intro {
		display: flex;
		flex-direction: column;
		gap: 10px;
		max-width: 700px;
	}

	.map-h1 {
		font-size: clamp(30px, 4vw, 40px);
		line-height: 1.08;
	}

	.map-lead {
		font-size: 16px;
		line-height: 1.5;
		color: var(--ink-2);
	}

	.back-btn {
		flex: none;
	}

	.empty-map {
		padding: 36px;
		max-width: 600px;
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: 14px;
	}

	.map-shell {
		display: flex;
		flex-wrap: wrap;
		align-items: stretch;
		overflow: hidden;
	}

	.chart-col {
		flex: 999 1 560px;
		min-width: 0;
		padding: 24px;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.chart-head {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
	}

	.chart-h2 {
		font-size: 16px;
		font-weight: 600;
	}

	.legend {
		display: flex;
		flex-wrap: wrap;
		gap: 16px;
		font-size: 13px;
		color: var(--ink-2);
	}

	.leg-item {
		display: inline-flex;
		align-items: center;
		gap: 6px;
	}

	.leg-owner {
		width: 12px;
		height: 12px;
		border-radius: 50%;
		background: var(--orange);
		border: 2px solid var(--card);
		box-shadow: 0 0 0 1px var(--orange);
	}

	.leg-alt {
		width: 11px;
		height: 11px;
		border-radius: 2px;
		transform: rotate(45deg);
		background: var(--blue);
		border: 2px solid var(--card);
		box-shadow: 0 0 0 1px var(--blue);
	}

	.plot-stack {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.axis-row {
		display: flex;
		gap: 8px;
	}

	.y-spacer {
		width: 36px;
		flex: none;
	}

	.y-ticks {
		width: 36px;
		flex: none;
		align-self: stretch;
		display: flex;
		flex-direction: column;
		justify-content: space-between;
		align-items: flex-end;
		font-size: 11px;
		color: var(--muted);
	}

	.axis-center {
		flex: 1;
		text-align: center;
		font-size: 12px;
		line-height: 1.4;
		color: var(--ink-2);
	}

	.axis-center strong,
	.x-labels strong {
		color: var(--ink);
	}

	.plot-box {
		position: relative;
		flex: 1;
		min-width: 0;
		aspect-ratio: 1 / 1;
		border: 1.5px solid var(--control);
		background: var(--card);
	}

	.grid-h {
		position: absolute;
		left: 0;
		right: 0;
		height: 1px;
		background: var(--line-soft);
	}

	.grid-h.zero {
		height: 1.5px;
		background: var(--control);
	}

	.grid-v {
		position: absolute;
		top: 0;
		bottom: 0;
		width: 1px;
		background: var(--line-soft);
	}

	.grid-v.zero {
		width: 1.5px;
		background: var(--control);
	}

	.link-line {
		position: absolute;
		height: 0;
		border-top: 2px dashed var(--ink);
		transform-origin: 0 0;
		pointer-events: none;
	}

	.dot-anchor {
		position: absolute;
		width: 0;
		height: 0;
	}

	.dot-btn {
		position: absolute;
		left: -22px;
		top: -22px;
		width: 44px;
		height: 44px;
		border: none;
		background: transparent;
		padding: 0;
		display: flex;
		align-items: center;
		justify-content: center;
	}

	.dot-mark {
		border: 2px solid var(--card);
	}

	.dot-mark.owner {
		width: 12px;
		height: 12px;
		border-radius: 50%;
		background: var(--orange);
		box-shadow: 0 0 0 1px var(--orange);
	}

	.dot-mark.owner.selected {
		box-shadow: 0 0 0 3px var(--orange);
	}

	.dot-mark.alt {
		width: 11px;
		height: 11px;
		border-radius: 2px;
		transform: rotate(45deg);
		background: var(--blue);
		box-shadow: 0 0 0 1px var(--blue);
	}

	.dot-mark.alt.selected {
		box-shadow: 0 0 0 3px var(--blue);
	}

	.dot-label {
		position: absolute;
		top: -9px;
		left: 14px;
		white-space: nowrap;
		font-size: 12px;
		font-weight: 500;
		color: var(--ink);
		pointer-events: none;
	}

	.you-label {
		position: absolute;
		top: -10px;
		left: 16px;
		font-size: 13px;
		font-weight: 700;
		color: var(--ink);
		pointer-events: none;
	}

	.dot-label.flip-left,
	.you-label.flip-left {
		left: auto;
		right: 16px;
	}

	.map-tooltip {
		position: absolute;
		width: 248px;
		background: var(--ink);
		color: var(--card);
		border-radius: 10px;
		padding: 12px 14px;
		display: flex;
		flex-direction: column;
		gap: 4px;
		pointer-events: none;
		z-index: 5;
	}

	.tip-name {
		font-size: 14px;
		font-weight: 600;
	}

	.tip-kind {
		font-size: 12px;
		color: var(--line-soft);
	}

	.tip-coords {
		font-size: 13px;
		margin-top: 4px;
	}

	.tip-line {
		font-size: 13px;
	}

	.x-ticks {
		flex: 1;
		display: flex;
		justify-content: space-between;
		font-size: 11px;
		color: var(--muted);
	}

	.x-labels {
		flex: 1;
		display: flex;
		justify-content: space-between;
		gap: 20px;
		font-size: 12px;
		line-height: 1.4;
		color: var(--ink-2);
	}

	.x-left {
		max-width: 46%;
	}

	.x-right {
		max-width: 46%;
		text-align: right;
	}

	/* Right list column */
	.list-col {
		flex: 1 1 280px;
		min-width: 0;
		min-height: 360px;
		border-left: 2px solid var(--ink);
		display: flex;
		flex-direction: column;
	}

	.list-head-box {
		flex: none;
		position: relative;
		display: flex;
		flex-direction: column;
		gap: 10px;
		padding: 20px 20px 12px;
		border-bottom: 1px solid var(--line);
	}

	.list-h2 {
		font-size: 22px;
	}

	.filter-btn {
		height: 44px;
		width: 100%;
		border-radius: 10px;
		border: 2px solid var(--ink);
		background: var(--card);
		color: var(--ink);
		padding: 0 12px;
		display: flex;
		align-items: center;
		gap: 8px;
		font-size: 14px;
	}

	.filter-prefix {
		color: var(--muted);
	}

	.filter-val {
		flex: 1;
		text-align: left;
		font-weight: 600;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.filter-menu {
		position: absolute;
		left: 20px;
		right: 20px;
		top: 112px;
		z-index: 10;
		background: var(--card);
		border: 2px solid var(--ink);
		border-radius: 12px;
		box-shadow: 4px 4px 0 var(--ink);
		padding: 6px;
		display: flex;
		flex-direction: column;
	}

	.menu-row {
		min-height: 44px;
		border: none;
		border-radius: 8px;
		background: transparent;
		color: var(--ink);
		text-align: left;
		padding: 4px 10px;
		display: flex;
		align-items: center;
		gap: 10px;
		font-size: 14px;
		font-weight: 500;
	}

	.menu-row:hover {
		background: var(--selected-soft);
	}

	.menu-row.bold {
		font-weight: 600;
	}

	.chk-box {
		width: 18px;
		height: 18px;
		border-radius: 4px;
		border: 2px solid var(--ink);
		background: var(--card);
		display: flex;
		align-items: center;
		justify-content: center;
		flex: none;
	}

	.chk-box.on {
		background: var(--ink);
	}

	.ranked-list {
		flex: 1 1 0;
		min-height: 0;
		overflow-y: auto;
		list-style: none;
		padding: 8px 20px 12px;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.rank-row {
		display: grid;
		grid-template-columns: 24px minmax(0, 1fr) auto;
		column-gap: 10px;
		row-gap: 4px;
		align-items: center;
		padding: 10px 8px;
		margin: 0 -8px;
		border-radius: 10px;
	}

	.rank-row.highlighted {
		background: var(--selected-soft);
	}

	.rank-row.unplaced {
		opacity: 0.78;
	}

	.rank-num {
		grid-row: 1 / span 2;
		align-self: center;
		text-align: right;
		font-size: 17px;
		color: var(--control);
	}

	.rank-num.active {
		color: var(--orange);
	}

	.rank-name {
		min-width: 0;
		font-size: 14px;
		font-weight: 600;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
		text-decoration: none;
	}

	.rank-name:hover {
		text-decoration: underline;
	}

	.dist-pill {
		justify-self: end;
		font-size: 12px;
		font-weight: 600;
		font-variant-numeric: tabular-nums;
		padding: 2px 8px;
		border-radius: 999px;
		background: var(--fill);
		white-space: nowrap;
	}

	.rank-sub {
		grid-column: 2 / span 2;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: 6px;
		font-size: 12px;
		color: var(--muted);
		white-space: nowrap;
		overflow: hidden;
	}

	.sub-mark {
		flex: none;
		width: 8px;
		height: 8px;
	}

	.sub-mark.owner {
		border-radius: 50%;
		background: var(--orange);
	}

	.sub-mark.alt {
		border-radius: 2px;
		transform: rotate(45deg);
		background: var(--blue);
	}

	.sub-text {
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.empty-rank {
		padding: 20px 4px;
		font-size: 14px;
		color: var(--muted);
	}

	@media (max-width: 720px) {
		.list-col {
			border-left: none;
			border-top: 2px solid var(--ink);
		}
		.ranked-list {
			flex: none;
			overflow-y: visible;
		}
	}
</style>
```

---

## 8. What to return

Full replacement contents for `+page.svelte` (and `+page.server.ts` only if the load
must change). Keep comments explaining non-obvious choices, and say explicitly how your
design behaves when **zero** of the reader's companies are placed — the most common case.
