# Context: improve the UI of the corpoethics *report* alignment map

You are improving one page in an existing SvelteKit 2 / Svelte 5 app.
Return revised code for the files below. Do not restructure the app.

Route: `/r/{profileId}/map` — files `web/src/routes/r/[id]/map/+page.svelte` (1040
lines) and `+page.server.ts`.

---

## 1. What the page is

After someone takes the quiz they get a private report at `/r/{id}`. This page is
that report's **own** alignment map. It plots, on two political axes:

- **the reader** ("you"), from their answers to political statements
- **the companies that own the products they listed**
- **suggested alternatives** to those products

- **x = economy** (−100 … +100). Right = less government involvement in the economy.
- **y = choices** (−100 … +100). Up = fewer government rules on personal choices.

A company's position comes from how the lawmakers its corporate PAC funded actually
voted, weighted by dollars. It is **not** a party label and must not imply one.

This is a *different page* from the public map at `/map`, which plots all 453 placed
companies and has no "you" dot. Both exist on purpose. Keep them visually consistent
but do not merge them.

---

## 2. THE core problem: this map is usually empty

Measured from six real reports in production just now:

```
profile    mode     companies   placed   products
419d1772   both        24          0         6
882a464c   values       1          0         1
c225bef7   values       1          1         1
fa7b4781   both        12          1        12
051be394   both         3          1         3
059c218a   both         6          0         1
```

**3 of 47 companies placed — about 6%.** Two of the six reports plot *nothing at all*.

This is not a bug you can fix in the UI, and it will not improve soon. Only a company
with a **registered federal corporate PAC** can be placed; foreign-owned companies are
barred by law from having one, and most private companies never form one. Of 280,334
companies and brands in the database only 746 have any PAC money at all.

So: **the sparse and empty cases are the primary design target, not an edge case.**
A design that looks good with 20 dots and sad with 0 is the wrong design here.

Questions worth answering in the redesign:
- What should a reader see when **nothing** is placeable? Right now they get an empty
  square, which reads as broken rather than as a finding.
- The unplaced companies are the *majority* of the content. They currently sit in a
  secondary list below the ranked one. Should they be the main event?
- "Not enough political money to place" is the current phrasing and it is misleading —
  it implies the company spends nothing. The honest statement is "no federal corporate
  PAC on record". For a foreign-owned company the honest statement is stronger still:
  it is legally barred from having one, which is a real finding about the company.

---

## 3. Data

`GET /v1/profiles/{id}/map`, loaded server-side. Real response, abridged:

```json
{
  "profile_id": "419d1772-9cbb-445c-8115-f93bfdec2b64",
  "mode": "both",
  "has_political_position": true,
  "you": { "economy": 0, "choices": 17, "answered_economy": 4, "answered_choices": 4 },
  "products": [
    {
      "id": "Aveeno",
      "label": "Aveeno",
      "owner": "cbd3ef39-9519-4195-94b1-97b34d8cb159",
      "alternatives": ["4e62b00e-…", "e59ea30c-…", "7658beb7-…"]
    }
  ],
  "companies": [
    {
      "entity_id": "96c57aa4-1d7a-4c6d-aee8-9f8314530efb",
      "slug": "1-step-software-inc",
      "name": "1 Step Software Inc",
      "kind": "alternative",
      "product": "Believe",
      "economy": null,
      "choices": null,
      "distance": null,
      "values": 100,
      "placed": false
    }
  ]
}
```

Field notes:
- `kind` is `"owner"` (makes something the reader uses) or `"alternative"` (a suggested
  swap). The same `entity_id` can appear more than once under different `product`s.
- `placed: false` means `economy`/`choices`/`distance` are **null**. Most rows.
- `distance` is points from the reader on the 2D plane; `values` is a 0–100 values match.
- `you.economy` / `you.choices` are null until the reader answers at least 2 political
  statements on that axis. `has_political_position` tells you whether to draw "you".

**A data-quality caveat you should design around, not hide:** the suggested
alternatives are currently poor. That real report offers `1 Step Software Inc`,
`1 Up Nutrition` and `""dirty""` as alternatives to a cosmetics brand — they look
alphabetically-first rather than relevant. That is a backend problem being fixed
separately, but the UI should not present junk alternatives with the same confidence
as good ones.

---

## 4. Design system — use these, do not invent colours

Global custom properties from `src/lib/theme.css`, "70s print palette".
**One theme only — there is no dark mode. Do not add `prefers-color-scheme`.**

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

Utility classes available: `.display`, `.muted-13`, `.muted-14`, `.btn`,
`.btn-primary`, `.btn-secondary`, `.card-box`, `.wrap`.

House style: thick ink borders, hard offset shadows (`box-shadow: 4px 4px 0
var(--ink)`), rounded pills, no gradients, no glassmorphism.

The sibling page `/map` was just redesigned and uses: a 4/3 plot with
`border: 2.5px solid var(--ink)` and `box-shadow: 4px 4px 0 var(--ink)`, pill zoom
buttons, density shading, dot area ∝ PAC dollars, dashed ±1 SD ellipses, and a
monogram marker for a highlighted company. Borrowing from it is encouraged.

---

## 5. Hard constraints — breaking any of these fails the build or the tests

The Playwright suite asserts all of the following. They are unusually strict about
geometry, so check them before returning.

1. **`data-testid="alignment-plot"` must be SQUARE** — `|width − height| ≤ 2px`,
   asserted at **both** 1280px and 390px viewports.
2. **`data-testid="alignment-list-panel"` height must match `.chart-col` height**
   within **4px** at 1280px. Both the testid and the `.chart-col` class name are
   depended upon.
3. Keep these hooks:
   - `data-testid="map-dot-{entity_id}"` on each company mark
   - `data-testid="map-dot-you"` on the reader's mark
   - `data-testid="map-tooltip"` — appears on hovering a dot
   - `data-testid="map-link-line"` — the dashed line from an owner to its
     alternatives; hovering one owner must yield **exactly one** link line in the
     fixture used by the test
4. A product filter control labelled `Products: …` opens a menu of
   `role="menuitemcheckbox"` items; unchecking a product must remove its dots
   immediately.
5. A link back to the report labelled **"Back to your report"**.
6. **Svelte 5 runes only** — `$state`, `$derived`, `$derived.by`, `$props`. No
   `export let`, no stores, no `$:`.
7. **No external requests.** No CDN, no Google Fonts, no logo or favicon fetching.
8. Keyboard and screen reader: every company must stay reachable with a meaningful
   label. If dots become decorative, provide an equivalent list.
9. Responsive to 390px with no horizontal page scroll.
10. Server load stays in `+page.server.ts`.

---

## 6. Current source

### `src/routes/r/[id]/map/+page.server.ts`
```ts
import { error } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';

export const load: PageServerLoad = async ({ params, fetch }) => {
	const api = createServerApi(fetch);
	const { data, error: apiErr, response } = await api.GET('/v1/profiles/{id}/map', {
		params: { path: { id: params.id } }
	});

	if (response?.status === 404 || response?.status === 400) {
		throw error(404, 'This alignment map could not be found.');
	}
	if (apiErr || !data) {
		throw error(502, apiErr?.detail || 'Could not load the alignment map right now.');
	}

	return {
		profileId: params.id,
		map: data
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
							Behind your products
						</span>
						<span class="leg-item">
							<span class="leg-alt" aria-hidden="true"></span>
							Suggested alternatives
						</span>
					</div>
				</div>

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
								<span class="sub-text">Not enough political money to place</span>
							</span>
						</li>
					{/each}

					{#if rankedPlaced.length === 0 && unplacedList.length === 0}
						<li class="empty-rank">Select a product above to see its companies.</li>
					{/if}
				</ol>
			</div>
		</section>
	{/if}
</main>

<style>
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

## 7. What to return

Full replacement contents for `+page.svelte` (and `+page.server.ts` only if you
genuinely need to change the load). Keep comments explaining non-obvious choices.
Say explicitly how your design behaves when **zero** companies are placed, since that
is the most common case.
