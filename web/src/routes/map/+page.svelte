<script lang="ts">
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	type Company = (typeof data.companies)[number];

	const companies = $derived(data.companies ?? []);

	let activeId = $state<string | null>(null);
	let query = $state('');

	// The company a reader arrived with, if any. Highlighted, never filtered to.
	const highlighted = $derived(
		data.highlight ? (companies.find((c) => c.slug === data.highlight) ?? null) : null
	);

	const matches = $derived.by(() => {
		const q = query.trim().toLowerCase();
		if (q.length < 2) return [];
		return companies.filter((c) => c.name.toLowerCase().includes(q)).slice(0, 8);
	});

	const active = $derived(
		activeId ? (companies.find((c) => c.entity_id === activeId) ?? null) : highlighted
	);

	// −100…100 to a 0…100% offset inside the plot box.
	function pct(v: number): string {
		return `${((v + 100) / 2).toFixed(2)}%`;
	}

	function signed(v: number): string {
		return v > 0 ? `+${Math.round(v)}` : `${Math.round(v)}`;
	}

	// Companies have no logos in the data, and fetching favicons would mean a
	// third-party request per dot from the reader's browser. A monogram is
	// self-contained and good enough to recognise the one you arrived with.
	function monogram(name: string): string {
		const words = name.replace(/[^A-Za-z0-9 ]/g, ' ').split(/\s+/).filter(Boolean);
		if (words.length === 0) return '?';
		if (words.length === 1) return words[0].slice(0, 2).toUpperCase();
		return (words[0][0] + words[1][0]).toUpperCase();
	}

	function money(v: number): string {
		if (v >= 1_000_000) return `$${(v / 1_000_000).toFixed(1)}M`;
		if (v >= 1_000) return `$${Math.round(v / 1_000)}K`;
		return `$${Math.round(v)}`;
	}
</script>

<svelte:head>
	<title>Political alignment map · corpoethics</title>
	<meta
		name="description"
		content="Where every company with federal PAC giving sits on the economy and personal-choice axes."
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
		<p class="highlight-note" data-testid="map-highlight">
			<span class="mono-badge" aria-hidden="true">{monogram(highlighted.name)}</span>
			<span>
				Showing <strong>{highlighted.name}</strong> among all
				{data.count} placed companies — it is the ringed dot.
			</span>
		</p>
	{:else if data.highlight}
		<p class="highlight-note muted" data-testid="map-highlight-missing">
			That company has no federal corporate PAC giving on record, so it cannot be placed. The full
			map is below.
		</p>
	{/if}

	<label class="search">
		<span class="search-label">Find a company</span>
		<input
			type="search"
			bind:value={query}
			placeholder="e.g. PepsiCo"
			autocomplete="off"
			aria-label="Find a company on the map"
		/>
	</label>
	{#if matches.length > 0}
		<ul class="matches">
			{#each matches as m (m.entity_id)}
				<li>
					<button type="button" onclick={() => (activeId = m.entity_id)}>
						{m.name} <span class="muted-13">{signed(m.economy)} / {signed(m.choices)}</span>
					</button>
				</li>
			{/each}
		</ul>
	{/if}

	<div class="plot-stack">
		<div class="axis-row">
			<div class="y-spacer"></div>
			<div class="axis-center">
				<strong>↑ Fewer government rules on personal choices</strong>
			</div>
		</div>

		<div class="axis-row">
			<div class="y-ticks" aria-hidden="true">
				<span>100</span>
				<span>0</span>
				<span>−100</span>
			</div>

			<div class="plot-box" data-testid="public-alignment-plot">
				<div aria-hidden="true" class="grid-h" style="top: 25%"></div>
				<div aria-hidden="true" class="grid-h zero" style="top: 50%"></div>
				<div aria-hidden="true" class="grid-h" style="top: 75%"></div>
				<div aria-hidden="true" class="grid-v" style="left: 25%"></div>
				<div aria-hidden="true" class="grid-v zero" style="left: 50%"></div>
				<div aria-hidden="true" class="grid-v" style="left: 75%"></div>

				{#each companies as c (c.entity_id)}
					{@const isActive = active?.entity_id === c.entity_id}
					{@const isPinned = highlighted?.entity_id === c.entity_id}
					<div
						class="dot-anchor"
						class:pinned-anchor={isPinned}
						style="left: {pct(c.economy)}; bottom: {pct(c.choices)}"
					>
						{#if isPinned}
							<span class="pin-ring" aria-hidden="true"></span>
							<span class="pin-mono" aria-hidden="true">{monogram(c.name)}</span>
						{/if}
						<button
							type="button"
							class="dot-btn"
							data-testid="map-dot-{c.entity_id}"
							aria-label="{c.name}. Economy {signed(c.economy)}, personal choices {signed(
								c.choices
							)}."
							onmouseenter={() => (activeId = c.entity_id)}
							onmouseleave={() => (activeId = null)}
							onfocus={() => (activeId = c.entity_id)}
							onblur={() => (activeId = null)}
						>
							<span
								class="dot-mark"
								class:active={isActive}
								class:pinned={isPinned}
								aria-hidden="true"
							></span>
						</button>
					</div>
				{/each}

				{#if active}
					<div
						class="tip"
						style="left: {pct(active.economy)}; bottom: calc({pct(
							active.choices
						)} + 22px); transform: {active.economy > 10 ? 'translateX(-100%)' : 'none'}"
					>
						<a href="/e/{active.slug}" class="tip-name">{active.name}</a>
						<span class="tip-line">
							economy {signed(active.economy)} · choices {signed(active.choices)}
						</span>
						<span class="tip-line muted-13">
							{money(active.dollars_mapped ?? 0)} mapped · {active.recipients ?? 0} lawmakers
						</span>
					</div>
				{/if}
			</div>
		</div>

		<div class="axis-row">
			<div class="y-spacer"></div>
			<div class="x-ticks" aria-hidden="true">
				<span>−100</span><span>0</span><span>100</span>
			</div>
		</div>
		<div class="axis-row">
			<div class="y-spacer"></div>
			<div class="axis-center">
				<strong>→ Less government involvement in the economy</strong>
			</div>
		</div>
	</div>

	<p class="footnote">
		Only companies with a registered federal corporate PAC can appear here. Foreign-owned companies
		are barred by law from having one, and most private companies never form one, so absence from
		this map is not a statement about a company's politics.
	</p>
</main>

<style>
	.wrap {
		max-width: 920px;
		margin: 0 auto;
		padding: 24px 16px 64px;
	}

	.page-h1 {
		font-size: 34px;
		margin: 0 0 8px;
	}

	.lead {
		font-size: 16px;
		line-height: 1.5;
		color: var(--ink);
		margin: 0 0 16px;
	}

	.highlight-note {
		font-size: 15px;
		padding: 10px 14px;
		border: 1.5px solid var(--line);
		background: var(--card);
		border-radius: 8px;
		margin: 0 0 16px;
		display: flex;
		align-items: center;
		gap: 12px;
	}

	.mono-badge {
		flex: none;
		width: 38px;
		height: 38px;
		border-radius: 10px;
		border: 2px solid var(--ink);
		background: var(--mustard, #e0a526);
		color: var(--ink);
		display: inline-flex;
		align-items: center;
		justify-content: center;
		font-weight: 800;
		font-size: 15px;
		letter-spacing: 0.5px;
	}

	/* The company a reader arrived with stays marked without hovering - otherwise
	   it is one indistinguishable dot among hundreds. */
	.pinned-anchor {
		z-index: 4;
	}

	.pin-ring {
		position: absolute;
		left: -13px;
		top: -13px;
		width: 26px;
		height: 26px;
		border-radius: 50%;
		border: 2.5px solid var(--orange-2, #c75b2a);
		pointer-events: none;
	}

	.pin-mono {
		position: absolute;
		left: 17px;
		top: -9px;
		padding: 1px 5px;
		border-radius: 6px;
		border: 1.5px solid var(--ink);
		background: var(--mustard, #e0a526);
		color: var(--ink);
		font-size: 11px;
		font-weight: 800;
		letter-spacing: 0.4px;
		white-space: nowrap;
		pointer-events: none;
	}

	.dot-mark.pinned {
		background: var(--orange-2, #c75b2a);
		opacity: 1;
		width: 9px;
		height: 9px;
	}

	.highlight-note.muted {
		color: var(--muted);
	}

	.search {
		display: flex;
		flex-direction: column;
		gap: 6px;
		margin-bottom: 8px;
	}

	.search-label {
		font-size: 13px;
		font-weight: 600;
		color: var(--muted);
	}

	.search input {
		padding: 10px 12px;
		border: 1.5px solid var(--line);
		border-radius: 8px;
		background: var(--card);
		color: var(--ink);
		font-size: 15px;
	}

	.matches {
		list-style: none;
		padding: 0;
		margin: 0 0 16px;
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

	.plot-stack {
		display: flex;
		flex-direction: column;
		gap: 10px;
		margin: 20px 0 16px;
	}

	.axis-row {
		display: flex;
		gap: 10px;
		align-items: stretch;
	}

	.y-spacer,
	.y-ticks {
		width: 44px;
		flex: none;
	}

	.y-ticks {
		display: flex;
		flex-direction: column;
		justify-content: space-between;
		align-items: flex-end;
		font-size: 12px;
		color: var(--muted);
	}

	.x-ticks {
		flex: 1;
		display: flex;
		justify-content: space-between;
		font-size: 12px;
		color: var(--muted);
	}

	.axis-center {
		flex: 1;
		text-align: center;
		font-size: 13px;
		line-height: 1.4;
		color: var(--muted);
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

	.dot-anchor {
		position: absolute;
		width: 0;
		height: 0;
	}

	.dot-btn {
		position: absolute;
		left: -14px;
		top: -14px;
		width: 28px;
		height: 28px;
		border: none;
		background: transparent;
		padding: 0;
		display: flex;
		align-items: center;
		justify-content: center;
		cursor: pointer;
	}

	.dot-mark {
		width: 7px;
		height: 7px;
		border-radius: 50%;
		background: var(--control);
		opacity: 0.55;
		transition: all 0.1s ease;
	}

	.dot-mark.active {
		width: 14px;
		height: 14px;
		background: var(--orange-2, #c75b2a);
		border: 2px solid var(--card);
		opacity: 1;
	}

	.tip {
		position: absolute;
		display: flex;
		flex-direction: column;
		gap: 2px;
		padding: 8px 10px;
		border: 1.5px solid var(--ink);
		background: var(--card);
		border-radius: 8px;
		font-size: 13px;
		white-space: nowrap;
		pointer-events: auto;
		z-index: 5;
	}

	.tip-name {
		font-weight: 700;
		color: var(--ink);
	}

	.tip-line {
		color: var(--muted);
	}

	.footnote {
		font-size: 13px;
		line-height: 1.5;
		color: var(--muted);
		border-top: 1px solid var(--line);
		padding-top: 12px;
	}

	@media (max-width: 640px) {
		.page-h1 {
			font-size: 26px;
		}
		.tip {
			white-space: normal;
			max-width: 180px;
		}
	}
</style>
