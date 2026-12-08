<script lang="ts">
	import { scoreTone } from '$lib/format';

	export interface BarRow {
		code: string;
		label: string;
		score: number | null;
	}

	interface Props {
		rows: BarRow[];
		title?: string;
	}

	let { rows, title = 'Your values versus your products by issue' }: Props = $props();

	function barFill(score: number | null): string {
		if (score === null) return 'var(--bg-subtle)';
		if (score < 50) return 'var(--warn-bar)';
		return 'var(--accent)';
	}

	function labelColor(score: number | null): string {
		const tone = scoreTone(score);
		if (tone === 'low') return 'var(--warn)';
		if (tone === 'high') return 'var(--accent)';
		if (tone === 'mid') return 'var(--ink)';
		return 'var(--ink-muted)';
	}
</script>

<div class="chart-card card" role="figure" aria-label={title}>
	<div class="bar-list">
		{#each rows as row (row.code)}
			{@const pct = row.score === null ? 0 : Math.max(0, Math.min(100, row.score))}
			<div class="bar-row">
				<div class="bar-name">{row.label}</div>
				<svg
					class="bar-svg"
					viewBox="0 0 100 14"
					preserveAspectRatio="none"
					role="img"
					aria-label={row.score === null
						? `${row.label}: not enough data`
						: `${row.label}: ${Math.round(row.score)} out of 100`}
				>
					<rect x="0" y="0" width="100" height="14" rx="7" fill="var(--bg-subtle)" />
					{#if row.score !== null && pct > 0}
						<rect x="0" y="0" width={pct} height="14" rx="7" fill={barFill(row.score)} />
					{/if}
				</svg>
				<div class="bar-val" style="color: {labelColor(row.score)}">
					{#if row.score === null}
						Not enough data
					{:else}
						{Math.round(row.score)}
					{/if}
				</div>
			</div>
		{/each}
	</div>
	<!-- Accessible text equivalent for screen readers / non-visual agents (spec v2 §C.5) -->
	<table class="sr-only">
		<caption>{title}</caption>
		<thead>
			<tr>
				<th>Issue</th>
				<th>Score (0 to 100)</th>
			</tr>
		</thead>
		<tbody>
			{#each rows as row (row.code)}
				<tr>
					<td>{row.label}</td>
					<td>{row.score === null ? 'Not enough data' : Math.round(row.score)}</td>
				</tr>
			{/each}
		</tbody>
	</table>
</div>

<style>
	.chart-card {
		padding: 20px 24px;
	}

	.bar-list {
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.bar-row {
		display: grid;
		grid-template-columns: minmax(110px, 200px) minmax(0, 1fr) 120px;
		align-items: center;
		gap: 14px;
	}

	@media (max-width: 560px) {
		.bar-row {
			grid-template-columns: 1fr auto;
			gap: 6px 12px;
		}
		.bar-svg {
			grid-column: 1 / -1;
			order: 3;
		}
	}

	.bar-name {
		font-size: 15px;
		font-weight: 500;
	}

	.bar-svg {
		width: 100%;
		height: 14px;
		display: block;
		border-radius: 7px;
	}

	.bar-val {
		font-size: 14px;
		font-weight: 600;
		text-align: right;
		white-space: nowrap;
	}
</style>
