<script lang="ts">
	import { formatUSD } from '$lib/format';

	interface Props {
		byParty: Record<string, number>;
		cycle?: number;
		lobbyingTotal?: number;
	}

	let { byParty, cycle, lobbyingTotal = 0 }: Props = $props();

	const partyNames: Record<string, string> = {
		REP: 'Republican Party',
		DEM: 'Democratic Party',
		IND: 'Independent / Other'
	};

	let entries = $derived(
		Object.entries(byParty || {})
			.filter(([, amt]) => amt > 0)
			.sort((a, b) => b[1] - a[1])
	);

	let total = $derived(entries.reduce((acc, [, amt]) => acc + amt, 0));
</script>

<div class="pol-bars" role="figure" aria-label="Corporate PAC contributions by party">
	{#if entries.length === 0}
		<p class="empty-note">No corporate PAC filings on record for this cycle.</p>
	{:else}
		{#each entries as [party, amount] (party)}
			{@const share = total > 0 ? Math.round((amount / total) * 100) : 0}
			{@const label = partyNames[party.toUpperCase()] ?? party}
			<div class="pol-row">
				<div class="pol-head">
					<span>{label}</span>
					<span class="pol-amt">{formatUSD(amount)} ({share}%)</span>
				</div>
				<svg
					class="pol-svg"
					viewBox="0 0 100 10"
					preserveAspectRatio="none"
					role="img"
					aria-label={`${label}: ${formatUSD(amount)} (${share}%)`}
				>
					<rect x="0" y="0" width="100" height="10" rx="5" fill="var(--bg-subtle)" />
					<rect x="0" y="0" width={share} height="10" rx="5" fill="var(--ink-muted)" />
				</svg>
			</div>
		{/each}
	{/if}
	{#if lobbyingTotal > 0}
		<div class="lobby-note">
			Lobbying: {formatUSD(lobbyingTotal)}{cycle ? ` in ${cycle}` : ''} (Senate LDA)
		</div>
	{/if}
</div>

<style>
	.pol-bars {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.pol-row {
		display: flex;
		flex-direction: column;
		gap: 5px;
	}

	.pol-head {
		display: flex;
		justify-content: space-between;
		gap: 8px;
		font-size: 14px;
	}

	.pol-amt {
		font-weight: 600;
	}

	.pol-svg {
		width: 100%;
		height: 10px;
		display: block;
		border-radius: 5px;
	}

	.empty-note,
	.lobby-note {
		font-size: 13px;
		color: var(--ink-muted);
	}
</style>
