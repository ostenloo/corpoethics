<script lang="ts">
	import { tick, untrack } from 'svelte';
	import type { MapCompany } from './model';
	import { displayName, distance, money, signed } from './model';

	export type SortId = 'near' | 'dollars' | 'economy' | 'choices' | 'name';

	let {
		companies,
		you = null,
		mine = new Map(),
		highlightId = null,
		marked = new Set(),
		focusId = null,
		onHover,
		onLocate,
		onToggleMark
	}: {
		companies: MapCompany[];
		you?: { economy: number; choices: number } | null;
		mine?: Map<string, string[]>;
		highlightId?: string | null;
		marked?: Set<string>;
		focusId?: string | null;
		onHover: (id: string | null) => void;
		onLocate: (c: MapCompany) => void;
		onToggleMark: (c: MapCompany) => void;
	} = $props();

	let query = $state('');
	// The default follows the data (nearest-first once there is a "you"), but an
	// explicit choice must survive that default changing.
	let chosenSort = $state<SortId | null>(null);
	const sort = $derived<SortId>(chosenSort ?? (you ? 'near' : 'dollars'));

	const sorts = $derived(
		[
			...(you ? [{ id: 'near' as SortId, label: 'Closest to you' }] : []),
			{ id: 'dollars' as SortId, label: 'Biggest givers' },
			{ id: 'economy' as SortId, label: 'Economy score' },
			{ id: 'choices' as SortId, label: 'Personal-choices score' },
			{ id: 'name' as SortId, label: 'A–Z' }
		]
	);

	const sorted = $derived.by(() => {
		const list = [...companies];
		if (sort === 'near' && you) {
			// Measured on the true −100…100 scale, never in plot pixels, so zooming
			// never changes who is closest.
			list.sort((a, b) => distance(a, you) - distance(b, you));
		} else if (sort === 'economy') list.sort((a, b) => b.economy - a.economy);
		else if (sort === 'choices') list.sort((a, b) => b.choices - a.choices);
		else if (sort === 'name') list.sort((a, b) => displayName(a.name).localeCompare(displayName(b.name)));
		else list.sort((a, b) => (b.dollars_mapped ?? 0) - (a.dollars_mapped ?? 0));
		return list;
	});

	const visible = $derived.by(() => {
		const q = query.trim().toLowerCase();
		// Search the raw name too, so "BOEING CO" still matches what FEC calls it.
		if (q.length >= 2) {
			return sorted
				.filter(
					(c) =>
						c.name.toLowerCase().includes(q) || displayName(c.name).toLowerCase().includes(q)
				)
				.slice(0, 60);
		}
		// No query: every company, scrollable in the list.
		return sorted;
	});

	// Rank is a company's place in the chosen sort, not its place in the rendered list.
	// The reader's own companies are pinned above the list, and a pinned row must not
	// claim to be the biggest giver just because it was moved to the top.
	const ranks = $derived.by(() => {
		const m = new Map<string, number>();
		sorted.forEach((c, i) => m.set(c.entity_id, i + 1));
		return m;
	});

	const isPinned = (c: MapCompany) =>
		mine.has(c.entity_id) || c.entity_id === highlightId || marked.has(c.entity_id);

	// A "your companies first" sort option would have to fight the ranking it reorders.
	// A pinned group leaves the ranking alone, and its sticky heads keep both sections
	// legible while the long list scrolls under them.
	const groups = $derived.by(() => {
		const pinned = visible.filter(isPinned);
		// One group is the whole list, and collapsing it would leave nothing. Only the
		// split list gets heads, and only a head can be collapsed.
		if (pinned.length === 0) return [{ key: 'all', head: null, items: visible }];
		return [
			{ key: 'yours', head: 'Yours', items: pinned },
			{ key: 'all', head: 'All companies', items: visible.filter((c) => !isPinned(c)) }
		];
	});

	// Per view, not persisted: a collapsed list is a passing convenience while reading
	// the map, not a setting worth remembering for the reader's next visit.
	let collapsed = $state<Set<string>>(new Set());

	function toggleGroup(key: string) {
		const next = new Set(collapsed);
		if (next.has(key)) next.delete(key);
		else next.add(key);
		collapsed = next;
	}

	let listEl = $state<HTMLElement | null>(null);

	// Picking a dot has to land somewhere the reader can act on: the row carries the
	// link to the company page, the full numbers and the keyboard route. `nearest`
	// leaves the list alone when the row is already on screen.
	$effect(() => {
		const id = focusId;
		if (!id) return;
		// A collapsed "All companies" must not swallow the row the reader just picked on
		// the plot. Yours is the exception: the reader shut it on purpose, and picking
		// dots while it's shut should leave it shut. Read untracked, or writing
		// `collapsed` here re-runs this.
		untrack(() => {
			const g = groups.find((x) => x.items.some((c) => c.entity_id === id));
			if (g && g.key !== 'yours' && collapsed.has(g.key)) toggleGroup(g.key);
		});
		// After the expansion lands, not before: the row may not exist yet.
		tick().then(() => {
			listEl?.querySelector(`[data-row-id="${id}"]`)?.scrollIntoView({ block: 'nearest' });
		});
	});
</script>

<aside class="side" data-testid="map-company-list">
	<div class="side-head">
		<h2 class="display side-h2">Companies</h2>
		<label class="side-search">
			<svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8">
				<circle cx="7" cy="7" r="5" /><path d="M11 11l4 4" />
			</svg>
			<span class="sr-only">Find a company</span>
			<input type="search" bind:value={query} placeholder="Find a company, e.g. PepsiCo" autocomplete="off" />
		</label>
		<label class="side-sort">
			<span>Sort by</span>
			<span class="sort-field">
				<select value={sort} onchange={(e) => (chosenSort = e.currentTarget.value as SortId)}>
					{#each sorts as o (o.id)}
						<option value={o.id}>{o.label}</option>
					{/each}
				</select>
				<!-- The native arrow goes with appearance: none, so the pill draws its own. -->
				<svg
					class="sort-chev"
					aria-hidden="true"
					width="12"
					height="12"
					viewBox="0 0 12 12"
					fill="none"
					stroke="currentColor"
					stroke-width="1.8"
					stroke-linecap="round"
					stroke-linejoin="round"><path d="M3 4.5l3 3 3-3" /></svg
				>
			</span>
		</label>
	</div>

	<ol class="rows" bind:this={listEl}>
		{#each groups as g (g.key)}
			{@const shut = collapsed.has(g.key)}
			{#if g.head}
				<li class="group-head">
					<button
						type="button"
						class="group-toggle"
						aria-expanded={!shut}
						onclick={() => toggleGroup(g.key)}
					>
						<svg
							class="group-chev"
							class:shut
							aria-hidden="true"
							width="12"
							height="12"
							viewBox="0 0 12 12"
							fill="none"
							stroke="currentColor"
							stroke-width="1.8"
							stroke-linecap="round"
							stroke-linejoin="round"><path d="M3 4.5l3 3 3-3" /></svg
						>
						<span>{g.head}</span>
						<!-- The count is what makes a shut group legible: without it, collapsing
						     "All companies" leaves a head above nothing. -->
						<span class="group-count">{g.items.length}</span>
					</button>
				</li>
			{/if}
			{#each shut ? [] : g.items as c (c.entity_id)}
				{@const isMine = mine.has(c.entity_id)}
				{@const isPin = highlightId === c.entity_id}
				{@const isMarked = marked.has(c.entity_id)}
				<li
					class="row"
					class:is-mine={isMine}
					class:is-pin={isPin}
					class:is-focus={focusId === c.entity_id}
					data-row-id={c.entity_id}
					onmouseenter={() => onHover(c.entity_id)}
					onmouseleave={() => onHover(null)}
				>
					{#if isMine}
						<span class="row-mark mine" aria-hidden="true"></span>
					{:else if isPin}
						<span class="row-mark pin" aria-hidden="true"></span>
					{:else}
						<span class="display row-rank" aria-hidden="true">{ranks.get(c.entity_id)}</span>
					{/if}

					<div class="row-main">
						<a href="/e/{c.slug}" title={c.name}>{displayName(c.name)}</a>
						{#if isMine}
							<div class="row-meta mine-line">Makes your {mine.get(c.entity_id)?.join(', ')}</div>
						{/if}
						<div class="row-meta">
							Economy {signed(c.economy)} · choices {signed(c.choices)}
						</div>
						<div class="row-meta">
							{money(c.dollars_mapped ?? 0)} to {c.recipients ?? 0} lawmakers
						</div>
					</div>

					{#if you}
						<span class="dist-pill" title="Distance from you on the full −100…100 scale">
							{Math.round(distance(c, you))} pts
						</span>
					{/if}

					<button
						type="button"
						class="row-locate"
						class:on={isMarked}
						aria-label="Mark {displayName(c.name)} on the map"
						aria-pressed={isMarked}
						onclick={() => {
							onToggleMark(c);
							onLocate(c);
						}}
					>
						<svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8">
							<circle cx="8" cy="8" r="6" /><circle cx="8" cy="8" r="2.5" fill="currentColor" />
						</svg>
					</button>
				</li>
			{/each}
		{/each}

		{#if visible.length === 0}
			<li class="row-empty">No company matches “{query}”.</li>
		{/if}
	</ol>
</aside>

<style>
	.side {
		flex: 1 1 320px;
		min-width: 0;
		max-width: 380px;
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
		gap: 10px;
	}

	.side-sort > span:first-child {
		white-space: nowrap;
	}

	.sort-field {
		position: relative;
		flex: 1;
		min-width: 0;
		display: flex;
	}

	.side-sort select {
		appearance: none;
		-webkit-appearance: none;
		flex: 1;
		min-width: 0;
		border: none;
		border-radius: 999px;
		background: var(--fill);
		padding: 10px 34px 10px 14px;
		font: inherit;
		font-size: 13px;
		font-weight: 700;
		color: var(--ink);
		cursor: pointer;
	}

	.sort-chev {
		position: absolute;
		right: 13px;
		top: 50%;
		transform: translateY(-50%);
		pointer-events: none;
		color: var(--ink-2);
	}

	.rows {
		list-style: none;
		margin: 0;
		padding: 0;
		/* Bounded height is what makes overflow-y scroll: without it the flex child
		   would grow to its full content height, stretching the card and the plot
		   column with it. */
		max-height: 640px;
		overflow-y: auto;
	}

	.group-head {
		position: sticky;
		top: 0;
		z-index: 1;
		background: var(--fill);
		border-bottom: 1px solid var(--line);
	}

	.group-toggle {
		display: flex;
		align-items: center;
		gap: 7px;
		width: 100%;
		padding: 6px 14px;
		border: 0;
		background: none;
		font: inherit;
		font-size: 11px;
		font-weight: 800;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--muted);
		text-align: left;
		cursor: pointer;
	}

	.group-toggle:hover {
		color: var(--ink);
	}

	.group-toggle:focus-visible {
		outline: 2px solid var(--orange);
		outline-offset: -2px;
	}

	/* The whole indication: a chevron that turns, pointing down when the group is open
	   and right when it is shut. */
	.group-chev {
		flex: none;
		transition: transform 120ms ease;
	}

	.group-chev.shut {
		transform: rotate(-90deg);
	}

	.group-count {
		margin-left: auto;
		font-weight: 700;
		letter-spacing: 0;
		font-variant-numeric: tabular-nums;
	}

	@media (prefers-reduced-motion: reduce) {
		.group-chev {
			transition: none;
		}
	}

	.row {
		display: flex;
		align-items: flex-start;
		gap: 10px;
		padding: 10px 14px;
		border-bottom: 1px solid var(--line-soft);
		/* Clears the sticky group head, which would otherwise cover the top of whichever
		   row scrollIntoView brings up. */
		scroll-margin-top: 30px;
	}

	/* The picked row flashes rather than keeping a colour: is-mine and is-pin already
	   say what a row is, and a third standing tint would compete with both. */
	.row.is-focus {
		animation: row-flash 1.4s ease-out;
	}

	@keyframes row-flash {
		from {
			background: var(--selected-soft);
		}
		to {
			background: transparent;
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.row.is-focus {
			animation: none;
			box-shadow: inset 3px 0 0 var(--control);
		}
	}

	.row.is-mine {
		background: var(--orange-soft);
	}

	.row.is-pin {
		background: var(--selected-soft);
	}

	.row-rank {
		flex: none;
		width: 22px;
		text-align: right;
		font-size: 14px;
		color: var(--control);
		font-variant-numeric: tabular-nums;
	}

	.row-mark {
		flex: none;
		width: 22px;
		height: 14px;
		margin-top: 3px;
		border-radius: 50%;
		box-sizing: border-box;
	}

	.row-mark.mine {
		width: 13px;
		height: 13px;
		border: 3px solid var(--orange);
	}

	.row-mark.pin {
		width: 13px;
		height: 13px;
		border: 3px solid var(--orange-2);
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

	.mine-line {
		color: var(--orange);
		font-weight: 600;
	}

	.dist-pill {
		flex: none;
		align-self: center;
		padding: 2px 8px;
		border-radius: 999px;
		border: 1.5px solid var(--line);
		background: var(--card);
		font-size: 11px;
		font-weight: 700;
		font-variant-numeric: tabular-nums;
		white-space: nowrap;
	}

	.row-locate {
		flex: none;
		align-self: center;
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

	.row-locate.on {
		background: var(--orange);
		border-color: var(--ink);
		color: var(--orange-ink);
	}

	.row-empty {
		padding: 16px;
		font-size: 13px;
		color: var(--muted);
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

	@media (max-width: 880px) {
		.side {
			max-width: none;
			border-left: 0;
			border-top: 2px solid var(--ink);
		}
	}
</style>
