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
{:else if status === 'ok' && report}
	<!-- Revised per Austin: the banner carries only its two links. The "You are at
	     economy …" line and the "N of M companies have no federal corporate PAC on
	     record" line (map-report-count) are gone. -->
	<div class="banner" data-testid="map-report">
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

	.links {
		margin: 0;
		display: flex;
		flex-wrap: wrap;
		gap: 16px;
		font-size: 13px;
		font-weight: 600;
	}
</style>
