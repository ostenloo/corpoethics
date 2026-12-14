<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { Bounds, View } from './model';
	import { ticks, MIN_ZOOM } from './model';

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

	const xTicks = $derived(ticks(bounds.x0, bounds.x1));
	const yTicks = $derived(ticks(bounds.y0, bounds.y1));
	const atFit = $derived(
		Math.abs(view.zoom - 1) < 0.001 && Math.abs(view.panX) < 0.001 && Math.abs(view.panY) < 0.001
	);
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
				<span class="zoom-btn-face">
					<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><path d="M3.5 8h9" /></svg>
				</span>
			</button>
			<button
				type="button"
				class="zoom-btn"
				aria-label="Zoom in"
				title="Zoom in"
				disabled={!canZoomIn}
				onclick={onZoomIn}
			>
				<span class="zoom-btn-face">
					<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><path d="M8 3.5v9M3.5 8h9" /></svg>
				</span>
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
				<span class="zoom-btn-face">
					<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2 5.5V2.5h3M11 2.5h3v3M14 10.5v3h-3M5 13.5H2v-3" /></svg>
				</span>
			</button>
		</div>
		<span class="zoom-pct" title="Pinch the map, or use + and −. Fit returns to all the data."
			>{pctLabel}</span
		>
	</div>
</div>

<div class="plot-grid">
	<div class="desktop-grid-spacer"></div>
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

	<div class="desktop-grid-spacer"></div>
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

	<div class="desktop-grid-spacer"></div>
	<div class="axis-cap">
		<span>↓ Less government in personal choices</span>
		<span class="axis-eg">e.g. legal abortion and marijuana, fewer gun restrictions</span>
	</div>
</div>

<div class="mobile-axis-key" aria-hidden="true">
	<span>
		<svg width="12" height="12" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
			<path d="M8 2v12M5 5l3-3 3 3m-6 6 3 3 3-3" />
		</svg>
		Personal choices
	</span>
	<span>
		<svg width="12" height="12" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
			<path d="M2 8h12M5 5 2 8l3 3m6-6 3 3-3 3" />
		</svg>
		Economy
	</span>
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

	.zoom-btn-face {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 100%;
		height: 100%;
		box-sizing: border-box;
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

	.mobile-axis-key {
		display: none;
	}

	@media (max-width: 899px) {
		.chart-h2,
		.spacer,
		.desktop-grid-spacer,
		.axis-cap,
		.x-caps {
			display: none;
		}

		.legend-row {
			gap: 6px 14px;
			margin-bottom: 10px;
			font-size: 12.5px;
		}

		.zoom-row {
			width: 100%;
			margin-top: 4px;
			gap: 8px;
		}

		.zoom-label,
		.zoom-pct {
			font-size: 13px;
			font-weight: 400;
			color: var(--ink-2);
		}

		.zoom-group {
			gap: 0;
		}

		.zoom-btn {
			width: 44px;
			height: 44px;
			margin: -7px -3px;
			border: none;
			border-radius: 12px;
			background: transparent;
		}

		.zoom-btn:hover:not(:disabled) {
			border-color: transparent;
		}

		.zoom-btn.on {
			border-color: transparent;
			background: transparent;
		}

		.zoom-btn-face {
			width: 30px;
			height: 30px;
			border-radius: 9px;
			border: 1.5px solid var(--line);
			background: transparent;
			color: var(--muted);
		}

		.zoom-btn:hover:not(:disabled) .zoom-btn-face {
			border-color: var(--control);
			color: var(--ink);
		}

		.zoom-btn.on .zoom-btn-face {
			border-color: var(--control);
			background: var(--fill);
			color: var(--ink);
		}

		.plot-grid {
			grid-template-columns: 28px minmax(0, 1fr);
			column-gap: 0;
			row-gap: 8px;
		}

		.y-ticks {
			font-size: 11.5px;
		}

		.x-ticks {
			height: 16px;
			font-size: 11.5px;
		}

		.mobile-axis-key {
			display: flex;
			justify-content: center;
			gap: 18px;
			margin-top: 8px;
			font-size: 12.5px;
			font-weight: 600;
			color: var(--ink-2);
		}

		.mobile-axis-key span {
			display: inline-flex;
			align-items: center;
			gap: 4px;
		}
	}
</style>
