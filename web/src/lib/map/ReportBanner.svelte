<script lang="ts">
	import type { ReportLayer } from '$lib/server/alignmentMap';
	import { signed } from './model';

	let {
		report,
		status
	}: {
		report: ReportLayer | null;
		status: 'none' | 'ok' | 'missing' | 'failed';
	} = $props();

	const totalOwners = $derived((report?.placed.length ?? 0) + (report?.unplaced.length ?? 0));
</script>

{#if status === 'missing'}
	<div class="banner warn" data-testid="map-report-missing">
		That report link didn't match a report, so this is the public map without your dot.
	</div>
{:else if status === 'failed'}
	<div class="banner warn" data-testid="map-report-failed">
		Your report couldn't be loaded right now, so this is the public map without your dot.
	</div>
{:else if status === 'ok' && report}
	<div class="banner" data-testid="map-report">
		{#if report.you}
			<p class="you-line">
				<strong>You</strong> are at economy <strong>{signed(report.you.economy)}</strong>, personal
				choices <strong>{signed(report.you.choices)}</strong>, from your answers to
				{report.youAnswered} political statements.
			</p>
		{:else}
			<p class="you-line">
				Your report doesn't have enough political answers to place you yet — it needs at least two
				on each axis.
				<a href="/r/{report.profileId}">Add political questions in your report</a>
			</p>
		{/if}

		<!-- Required by spec-v4 D3. Across live reports only about 3 in 47 of a reader's
		     companies can be placed, so a brand missing from the plot is the normal case
		     and without this line it reads as a bug. -->
		{#if totalOwners > 0}
			<p class="count-line" data-testid="map-report-count">
				{#if report.unplaced.length === 0}
					All {totalOwners} companies behind your products can be placed.
				{:else}
					{report.unplaced.length} of your {totalOwners}
					{totalOwners === 1 ? 'company' : 'companies'} have no federal corporate PAC on record, so
					there is nothing to place them by.
				{/if}
			</p>
		{/if}

		<p class="links">
			<a href="/r/{report.profileId}">← Back to your report</a>
			<a href="/map">View without your report</a>
		</p>
	</div>
{/if}

<style>
	.banner {
		border: 1.5px solid var(--line);
		background: var(--card);
		border-radius: 12px;
		padding: 12px 16px;
		margin-bottom: 16px;
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.banner.warn {
		background: var(--selected-soft);
		border-color: var(--mustard);
		font-size: 14px;
	}

	.you-line {
		margin: 0;
		font-size: 15px;
		line-height: 1.45;
	}

	.count-line {
		margin: 0;
		font-size: 13px;
		line-height: 1.5;
		color: var(--muted);
	}

	.links {
		margin: 2px 0 0;
		display: flex;
		flex-wrap: wrap;
		gap: 16px;
		font-size: 13px;
		font-weight: 600;
	}
</style>
