<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { Bounds, View } from './model';
	import { noteFor, ticks, MIN_ZOOM } from './model';

	let {
		bounds,
		view,
		maxZoom,
		hasYou = false,
		hasMine = false,
		highlightName = null,
		onZoomIn,
		onZoomOut,
		onFit,
		plot
	}: {
		bounds: Bounds;
		view: View;
		maxZoom: number;
		hasYou?: boolean;
		hasMine?: boolean;
		highlightName?: string | null;
		onZoomIn: () => void;
		onZoomOut: () => void;
		onFit: () => void;
		plot: Snippet;
	} = $props();

	const note = $derived(noteFor(bounds, view));
	const xTicks = $derived(ticks(bounds.x0, bounds.x1));
	const yTicks = $derived(ticks(bounds.y0, bounds.y1));
	const atFit = $derived(Math.abs(view.zoom - 1) < 0.001);
	const canZoomIn = $derived(view.zoom > MIN_ZOOM + 0.001);
	const canZoomOut = $derived(view.zoom < maxZoom - 0.001);
	const pctLabel = $derived(`${Math.round(100 / view.zoom)}%`);
</script>

<h2 class="chart-h2">Positions on the economy and on personal choices</h2>

<div class="legend-row">
	{#if hasYou}
		<span>
			<svg width="18" height="18" viewBox="0 0 24 24" aria-hidden="true">
				<circle cx="12" cy="12" r="10" fill="none" stroke="var(--olive)" stroke-width="2.5" />
				<circle cx="12" cy="12" r="5.5" fill="var(--olive)" />
			</svg><strong>You</strong>
		</span>
	{/if}
	{#if hasMine}
		<span>
			<svg width="18" height="18" viewBox="0 0 24 24" aria-hidden="true">
				<circle cx="12" cy="12" r="10" fill="none" stroke="var(--orange)" stroke-width="2.5" />
				<circle cx="12" cy="12" r="5.5" fill="var(--orange)" />
			</svg>Your companies
		</span>
	{/if}
	{#if highlightName}
		<span><span class="lg-pin" aria-hidden="true"></span>{highlightName}</span>
	{/if}
	<span>
		<svg width="24" height="14" viewBox="0 0 24 14" aria-hidden="true">
			<circle cx="7" cy="7" r="6" fill="var(--ink-2)" fill-opacity="0.45" />
			<circle cx="19" cy="9" r="2.5" fill="var(--ink-2)" fill-opacity="0.45" />
		</svg>Companies, sized by PAC dollars
	</span>

	<span class="spacer"></span>

	<div class="zoom-row">
		<span class="zoom-label" id="zoom-label">Zoom</span>
		<div role="group" aria-labelledby="zoom-label" class="zoom-group">
			<button
				type="button"
				class="zoom-btn"
				aria-label="Zoom out"
				title="Zoom out"
				disabled={!canZoomOut}
				onclick={onZoomOut}
			>
				<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><path d="M3.5 8h9" /></svg>
			</button>
			<button
				type="button"
				class="zoom-btn"
				aria-label="Zoom in"
				title="Zoom in"
				disabled={!canZoomIn}
				onclick={onZoomIn}
			>
				<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><path d="M8 3.5v9M3.5 8h9" /></svg>
			</button>
			<button
				type="button"
				class="zoom-btn"
				class:on={atFit}
				aria-label="Fit to data"
				aria-pressed={atFit}
				title="Fit to data"
				onclick={onFit}
			>
				<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2 5.5V2.5h3M11 2.5h3v3M14 10.5v3h-3M5 13.5H2v-3" /></svg>
			</button>
		</div>
		<span class="zoom-pct">{pctLabel}</span>
	</div>
</div>

<!-- The scale note is load-bearing: at fit the axes are magnified, and the page must
     never present that as the true scale. -->
<p class="view-note" class:warn={note.warn}>
	<strong>{note.title}</strong>
	{note.text}
</p>

<div class="plot-grid">
	<div></div>
	<div class="axis-cap">
		<span>↑ More government in personal choices</span>
		<span class="axis-eg">e.g. abortion limits, drug bans, gun background checks</span>
	</div>

	<div class="y-ticks" aria-hidden="true">
		{#each yTicks as t (t.v)}
			<span style="top: {100 - t.pos}%" class:zero={t.zero}>{t.label}</span>
		{/each}
	</div>

	{@render plot()}

	<div></div>
	<div class="x-ticks" aria-hidden="true">
		{#each xTicks as t (t.v)}
			<span style="left: {t.pos}%" class:zero={t.zero}>{t.label}</span>
		{/each}
	</div>

	<div></div>
	<div class="x-caps">
		<span>
			<strong>← Less government in the economy</strong><br />
			e.g. lower corporate taxes, less regulation, wages set by the market
		</span>
		<span class="right">
			<strong>More government in the economy →</strong><br />
			e.g. higher corporate taxes, more regulation, a higher minimum wage
		</span>
	</div>

	<div></div>
	<div class="axis-cap">
		<span>↓ Less government in personal choices</span>
		<span class="axis-eg">e.g. legal abortion and marijuana, fewer gun restrictions</span>
	</div>
</div>

<style>
	.chart-h2 {
		font-size: 15px;
		font-weight: 700;
		margin: 0 0 10px;
		color: var(--ink-2);
	}

	.legend-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px 16px;
		margin-bottom: 8px;
		font-size: 12px;
		color: var(--ink-2);
	}

	.legend-row > span {
		display: inline-flex;
		align-items: center;
		gap: 7px;
	}

	.spacer {
		flex: 1 1 auto;
		min-width: 0;
	}

	.lg-pin {
		width: 13px;
		height: 13px;
		flex: none;
		border-radius: 50%;
		border: 3px solid var(--orange);
		box-sizing: border-box;
	}

	.zoom-row {
		display: inline-flex;
		align-items: center;
		gap: 8px;
	}

	.zoom-label,
	.zoom-pct {
		font-size: 12px;
		font-weight: 600;
		color: var(--muted);
		font-variant-numeric: tabular-nums;
	}

	.zoom-group {
		display: inline-flex;
		gap: 4px;
	}

	/* Quiet controls, per mockups4: these sit inside the legend row, so the thick
	   ink border of a primary button made them shout over the plot. */
	.zoom-btn {
		width: 30px;
		height: 30px;
		padding: 0;
		border-radius: 8px;
		border: 1.5px solid var(--line);
		background: transparent;
		color: var(--muted);
		display: inline-flex;
		align-items: center;
		justify-content: center;
		cursor: pointer;
	}

	.zoom-btn:hover:not(:disabled) {
		border-color: var(--control);
		color: var(--ink);
	}

	.zoom-btn:disabled {
		opacity: 0.4;
		cursor: default;
	}

	.zoom-btn.on {
		border-color: var(--control);
		background: var(--fill);
		color: var(--ink);
	}

	.view-note {
		margin: 0 0 12px;
		font-size: 13px;
		line-height: 1.5;
		color: var(--muted);
	}

	.view-note.warn strong {
		color: var(--ink);
	}

	.plot-grid {
		display: grid;
		grid-template-columns: 40px minmax(0, 1fr);
		column-gap: 10px;
		row-gap: 12px;
	}

	.axis-cap {
		display: flex;
		flex-direction: column;
		text-align: center;
		font-size: 13px;
		font-weight: 700;
		color: var(--ink-2);
	}

	.axis-eg {
		font-weight: 400;
		font-size: 11px;
		color: var(--muted);
		margin-top: 2px;
	}

	.y-ticks {
		position: relative;
		font-size: 11px;
		color: var(--muted);
		padding-right: 6px;
	}

	.y-ticks span {
		position: absolute;
		right: 6px;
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

	.x-caps {
		display: flex;
		justify-content: space-between;
		gap: 12px;
		font-size: 12px;
		color: var(--muted);
	}

	.x-caps .right {
		text-align: right;
	}

	@media (max-width: 640px) {
		.plot-grid {
			grid-template-columns: 28px minmax(0, 1fr);
		}
	}
</style>
