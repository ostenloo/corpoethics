<script lang="ts">
	import type { ReportLayer } from '$lib/server/alignmentMap';

	let {
		report,
		status
	}: {
		report: ReportLayer | null;
		status: 'none' | 'ok' | 'missing' | 'failed';
	} = $props();
</script>

{#if status === 'missing'}
	<div class="banner warn" data-testid="map-report-missing">
		That report link didn't match a report, so this is the public map without your dot.
	</div>
{:else if status === 'failed'}
	<div class="banner warn" data-testid="map-report-failed">
		Your report couldn't be loaded right now, so this is the public map without your dot.
	</div>
{/if}

<!-- Revised per Austin: with a healthy report there is no banner at all. The one
     remaining link ("← Back to your report") sits on the page's eyebrow row, so
     nothing boxes it, and "View without your report" is gone. Only the two
     warning states still need a banner of their own. -->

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
</style>
