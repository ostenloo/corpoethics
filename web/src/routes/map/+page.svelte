<script lang="ts">
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	type Company = (typeof data.companies)[number];

	const companies = $derived(data.companies ?? []);

	type ViewId = 'data' | 'mid' | 'full';
	let view = $state<ViewId>('data');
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
	// scale that is an unreadable blob in a mostly empty square, so the default view
	// fits the axes to the data. The note above the plot always says which scale is
	// in force, and zero stays marked on both axes at every zoom.
	const bounds = $derived.by(() => {
		if (view === 'full') return { x0: -100, x1: 100, y0: -100, y1: 100 };
		if (view === 'mid') return { x0: -50, x1: 50, y0: -50, y1: 50 };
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

	const views: { id: ViewId; label: string }[] = [
		{ id: 'data', label: 'Zoom to data' },
		{ id: 'mid', label: '±50' },
		{ id: 'full', label: 'Full scale' }
	];

	const note = $derived.by(() => {
		if (view === 'full') {
			return {
				title: 'Full −100…100 scale.',
				text: 'True to the axes, but most companies pile up near the centre. Switch to “Zoom to data” to tell them apart.',
				warn: false
			};
		}
		if (view === 'mid') {
			return {
				title: 'Zoomed to ±50.',
				text: 'A fixed window, so positions stay comparable between visits. Companies outside it are pinned to the edge as hollow dots.',
				warn: false
			};
		}
		const b = bounds;
		return {
			title: 'Axes are zoomed to fit the data.',
			text: `Economy runs ${Math.round(b.x0)} to ${Math.round(b.x1)} and personal choices ${Math.round(b.y0)} to ${Math.round(b.y1)}, not the full −100…100, so distances here are magnified. Zero is still marked on both axes.`,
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
			Array.from({ length: 7 }, (_, i) => {
				const v = lo + ((hi - lo) * i) / 6;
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
	const matches = $derived.by(() => {
		const q = query.trim().toLowerCase();
		if (q.length < 2) return [];
		return companies.filter((c) => c.name.toLowerCase().includes(q)).slice(0, 8);
	});

	const sorted = $derived.by(() => {
		const list = [...companies];
		if (sort === 'economy') list.sort((a, b) => b.economy - a.economy);
		else if (sort === 'choices') list.sort((a, b) => b.choices - a.choices);
		else if (sort === 'name') list.sort((a, b) => a.name.localeCompare(b.name));
		else list.sort((a, b) => (b.dollars_mapped ?? 0) - (a.dollars_mapped ?? 0));
		return list;
	});

	const sorts: { id: typeof sort; label: string }[] = [
		{ id: 'dollars', label: 'Biggest givers ↓' },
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
	<h1 class="display page-h1">Political alignment map</h1>
	<p class="lead">
		Every company we can place from federal corporate PAC giving — <strong>{data.count}</strong> of
		them. A company's position comes from how the lawmakers it funded actually voted, weighted by
		dollars. It is not a party label.
	</p>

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

	<div class="controls">
		<label class="search">
			Find a company
			<input
				type="search"
				bind:value={query}
				placeholder="e.g. PepsiCo"
				autocomplete="off"
				aria-label="Find a company on the map"
			/>
		</label>

		<div role="group" aria-label="Zoom level" class="zoom-group">
			{#each views as v (v.id)}
				<button
					type="button"
					class="zoom-btn"
					class:on={view === v.id}
					aria-pressed={view === v.id}
					onclick={() => (view = v.id)}
				>
					{v.label}
				</button>
			{/each}
		</div>

		<label class="sd-toggle">
			<input type="checkbox" bind:checked={showSd} />
			Show uncertainty for every company
		</label>
	</div>

	{#if matches.length > 0}
		<ul class="matches">
			{#each matches as m (m.entity_id)}
				<li>
					<button type="button" onclick={() => locate(m)}>
						{m.name}
						<span class="muted-13">{signed(m.economy)} / {signed(m.choices)}</span>
					</button>
				</li>
			{/each}
		</ul>
	{/if}

	<p class="view-note" class:warn={note.warn}>
		<strong>{note.title}</strong>
		{note.text}
	</p>

	<div class="map-row">
		<div class="plot-col">
			<div class="plot-grid">
				<div></div>
				<div class="axis-top">↑ Fewer government rules on personal choices</div>

				<div class="y-ticks" aria-hidden="true">
					{#each ticks.y as t (t.v)}
						<span style="top: {t.pos}%" class:zero={t.zero}>{t.label}</span>
					{/each}
				</div>

				<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
				<div
					class="plot-box"
					id="the-plot"
					data-testid="public-alignment-plot"
					role="img"
					aria-label="Scatter plot of {data.count} companies by economy and personal-choices score. The sortable table below lists every company."
					onmouseover={onPlotHover}
					onmouseout={() => (activeId = null)}
					onfocusin={onPlotHover}
					onfocusout={() => (activeId = null)}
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
					<span>← More government in the economy</span>
					<span>Less government in the economy →</span>
				</div>

				<div></div>
				<div class="axis-foot">
					↓ Below the zero line: more government rules on personal choices
				</div>
			</div>
		</div>

		<aside class="side">
			{#if active}
				<div class="detail-card">
					<div class="detail-head">
						<span class="mono-badge small" aria-hidden="true">{monogram(active.name)}</span>
						<a href="/e/{active.slug}" class="detail-name">{active.name} →</a>
					</div>
					<dl class="detail-dl">
						<div>
							<dt>Economy</dt>
							<dd>
								{signed(active.economy)}
								<span class="muted-13">±{Math.round(active.economy_sd ?? 0)}</span>
							</dd>
						</div>
						<div>
							<dt>Personal choices</dt>
							<dd>
								{signed(active.choices)}
								<span class="muted-13">±{Math.round(active.choices_sd ?? 0)}</span>
							</dd>
						</div>
						<div>
							<dt>PAC dollars mapped</dt>
							<dd>{money(active.dollars_mapped ?? 0)}</dd>
						</div>
						<div>
							<dt>Lawmakers funded</dt>
							<dd>{active.recipients ?? 0}</dd>
						</div>
					</dl>
					<p class="detail-note">
						The dashed ellipse is ±1 standard deviation from resampling the lawmakers it funded.
						Fewer lawmakers usually means a wider spread.
					</p>
				</div>
			{:else}
				<div class="detail-card empty">
					<strong>Pick a company</strong>
					<p class="detail-note">
						Hover or tap a dot, search above, or use <em>Locate</em> in the table to see a company's
						numbers here.
					</p>
				</div>
			{/if}

			<div class="legend">
				<strong>Reading the map</strong>
				<span><span class="lg-size" aria-hidden="true"></span>Dot size = PAC dollars mapped</span>
				<span
					><span class="lg-shade" aria-hidden="true"></span>Shading = how many companies sit there</span
				>
				<span><span class="lg-ell" aria-hidden="true"></span>Ellipse = ±1 SD uncertainty</span>
				<span
					><span class="lg-hollow" aria-hidden="true"></span>Hollow dot = outside this zoom, pinned
					to the edge</span
				>
				<span
					><span class="lg-count" aria-hidden="true">123</span>Companies in each quarter of the full
					map</span
				>
			</div>

			<p class="kbd-note">
				Hover or tap a dot for details. Every company is also in the sortable table below, which is
				the keyboard and screen-reader route.
			</p>
		</aside>
	</div>

	<section class="table-section">
		<h2 class="display table-h2">All {data.count} companies</h2>
		<p class="table-lead">
			Bars use the full −100…+100 scale with 0 in the middle, so this list is the unzoomed
			reference.
		</p>

		<div role="group" aria-label="Sort companies" class="sort-group">
			{#each sorts as s (s.id)}
				<button
					type="button"
					class="zoom-btn"
					class:on={sort === s.id}
					aria-pressed={sort === s.id}
					onclick={() => (sort = s.id)}
				>
					{s.label}
				</button>
			{/each}
		</div>

		<div class="table-scroll">
			<table class="co-table">
				<thead>
					<tr>
						<th scope="col">#</th>
						<th scope="col">Company</th>
						<th scope="col">Economy</th>
						<th scope="col">Personal choices</th>
						<th scope="col">Mapped</th>
						<th scope="col">Lawmakers</th>
						<th scope="col"><span class="sr-only">Show on map</span></th>
					</tr>
				</thead>
				<tbody>
					{#each sorted.slice(0, shown) as c, i (c.entity_id)}
						<tr class:is-pinned={highlighted?.entity_id === c.entity_id}>
							<td class="num">{i + 1}</td>
							<td>
								<a href="/e/{c.slug}">{c.name}</a>
								{#if highlighted?.entity_id === c.entity_id}
									<span class="mono-chip" aria-hidden="true">{monogram(c.name)}</span>
								{/if}
							</td>
							<td>
								<span class="bar" aria-hidden="true">
									<span class="bar-zero"></span>
									<span
										class="bar-fill"
										style="left: {barLeft(c.economy)}%; width: {barWidth(c.economy)}%"
									></span>
								</span>
								<span class="val"
									>{signed(c.economy)}
									<span class="muted-13">±{Math.round(c.economy_sd ?? 0)}</span></span
								>
							</td>
							<td>
								<span class="bar" aria-hidden="true">
									<span class="bar-zero"></span>
									<span
										class="bar-fill"
										style="left: {barLeft(c.choices)}%; width: {barWidth(c.choices)}%"
									></span>
								</span>
								<span class="val"
									>{signed(c.choices)}
									<span class="muted-13">±{Math.round(c.choices_sd ?? 0)}</span></span
								>
							</td>
							<td class="num">{money(c.dollars_mapped ?? 0)}</td>
							<td class="num">{c.recipients ?? 0}</td>
							<td>
								<button
									type="button"
									class="locate"
									aria-label="Show {c.name} on the map"
									onclick={() => locate(c)}
								>
									Locate
								</button>
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>

		{#if shown < sorted.length}
			<button type="button" class="more-btn" onclick={() => (shown += 50)}>
				Show 50 more of {sorted.length}
			</button>
		{/if}
	</section>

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

	.mono-badge.small {
		width: 30px;
		height: 30px;
		font-size: 12px;
		border-radius: 8px;
	}

	.controls {
		display: flex;
		flex-wrap: wrap;
		gap: 14px 20px;
		align-items: flex-end;
		margin-bottom: 14px;
	}

	.search {
		display: flex;
		flex-direction: column;
		gap: 6px;
		flex: 1 1 260px;
		font-size: 13px;
		font-weight: 600;
		color: var(--muted);
	}

	.search input {
		padding: 10px 12px;
		border: 2px solid var(--ink);
		border-radius: 10px;
		background: var(--card);
		font: inherit;
		font-size: 15px;
		font-weight: 400;
		color: var(--ink);
		min-width: 0;
	}

	.zoom-group,
	.sort-group {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.sort-group {
		margin-bottom: 12px;
	}

	.zoom-btn {
		min-height: 40px;
		padding: 8px 14px;
		border-radius: 999px;
		border: 2px solid var(--ink);
		background: var(--card);
		color: var(--ink);
		font-size: 13px;
		font-weight: 700;
		cursor: pointer;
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

	.matches {
		list-style: none;
		padding: 0;
		margin: 0 0 14px;
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.matches button {
		border: 1.5px solid var(--line);
		background: var(--card);
		border-radius: 999px;
		padding: 6px 12px;
		font-size: 14px;
		color: var(--ink);
		cursor: pointer;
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

	.map-row {
		display: flex;
		flex-wrap: wrap;
		gap: 28px;
		align-items: flex-start;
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

	.side {
		flex: 1 1 280px;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.detail-card {
		border: 2px solid var(--ink);
		border-radius: 12px;
		background: var(--card);
		box-shadow: 4px 4px 0 var(--ink);
		padding: 14px;
	}

	.detail-card.empty {
		border-style: dashed;
		box-shadow: none;
		color: var(--muted);
	}

	.detail-head {
		display: flex;
		align-items: center;
		gap: 10px;
		margin-bottom: 10px;
	}

	.detail-name {
		font-weight: 800;
		font-size: 16px;
		color: var(--ink);
	}

	.detail-dl {
		margin: 0 0 10px;
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.detail-dl > div {
		display: flex;
		justify-content: space-between;
		gap: 10px;
		font-size: 14px;
		border-bottom: 1px dotted var(--line);
		padding-bottom: 4px;
	}

	.detail-dl dt {
		color: var(--muted);
	}

	.detail-dl dd {
		margin: 0;
		font-weight: 700;
	}

	.detail-note {
		font-size: 12px;
		line-height: 1.5;
		color: var(--muted);
		margin: 0;
	}

	.legend {
		display: flex;
		flex-direction: column;
		gap: 7px;
		font-size: 12px;
		color: var(--ink-2);
		border: 1.5px solid var(--line);
		border-radius: 10px;
		padding: 12px;
		background: var(--card);
	}

	.legend span {
		display: flex;
		align-items: center;
		gap: 8px;
	}

	.lg-size,
	.lg-shade,
	.lg-ell,
	.lg-hollow {
		flex: none;
		width: 14px;
		height: 14px;
		border-radius: 50%;
	}

	.lg-size {
		background: var(--ink-2);
		opacity: 0.75;
	}

	.lg-shade {
		border-radius: 3px;
		background: var(--control);
		opacity: 0.35;
	}

	.lg-ell {
		border: 1px solid var(--control);
	}

	.lg-hollow {
		border: 1.5px solid var(--control);
	}

	.lg-count {
		flex: none;
		padding: 1px 6px;
		font-size: 10px;
		font-weight: 700;
		border: 1.5px solid var(--line);
		border-radius: 999px;
		background: var(--paper);
	}

	.kbd-note {
		font-size: 12px;
		line-height: 1.5;
		color: var(--muted);
		margin: 0;
	}

	.table-section {
		margin-top: 36px;
	}

	.table-h2 {
		font-size: 26px;
		margin: 0 0 4px;
	}

	.table-lead {
		font-size: 13px;
		color: var(--muted);
		margin: 0 0 12px;
	}

	.table-scroll {
		overflow-x: auto;
		border: 2px solid var(--ink);
		border-radius: 10px;
		background: var(--card);
	}

	.co-table {
		width: 100%;
		border-collapse: collapse;
		font-size: 14px;
		min-width: 720px;
	}

	.co-table th {
		text-align: left;
		font-size: 12px;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		color: var(--muted);
		padding: 10px;
		border-bottom: 2px solid var(--ink);
		white-space: nowrap;
	}

	.co-table td {
		padding: 9px 10px;
		border-bottom: 1px solid var(--line-soft);
		vertical-align: middle;
	}

	.co-table tr.is-pinned {
		background: var(--selected-soft);
	}

	.co-table td.num {
		text-align: right;
		font-variant-numeric: tabular-nums;
		white-space: nowrap;
	}

	.co-table a {
		font-weight: 600;
		color: var(--ink);
	}

	.mono-chip {
		margin-left: 6px;
		padding: 0 5px;
		border-radius: 5px;
		border: 1.5px solid var(--ink);
		background: var(--mustard);
		font-size: 10px;
		font-weight: 800;
	}

	.bar {
		position: relative;
		display: block;
		width: 110px;
		height: 7px;
		background: var(--fill);
		border-radius: 3px;
		margin-bottom: 3px;
	}

	.bar-zero {
		position: absolute;
		left: 50%;
		top: -2px;
		bottom: -2px;
		width: 1.5px;
		background: var(--control);
	}

	.bar-fill {
		position: absolute;
		top: 0;
		bottom: 0;
		background: var(--orange-2);
		border-radius: 3px;
	}

	.val {
		font-size: 12px;
		font-variant-numeric: tabular-nums;
		white-space: nowrap;
	}

	.locate {
		border: 1.5px solid var(--ink);
		background: var(--card);
		border-radius: 999px;
		padding: 5px 12px;
		font-size: 12px;
		font-weight: 700;
		color: var(--ink);
		cursor: pointer;
		white-space: nowrap;
	}

	.locate:hover {
		background: var(--selected-soft);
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
