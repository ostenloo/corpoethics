<script lang="ts">
	export interface ChainNode {
		id?: string;
		name: string;
	}

	interface Props {
		nodes: ChainNode[];
	}

	let { nodes }: Props = $props();
</script>

<div class="chain" aria-label="Ownership chain">
	{#each nodes as node, i (node.id ?? node.name + i)}
		<div class="chain-step">
			{#if node.id}
				<a href="/e/{node.id}" class="chain-pill">{node.name}</a>
			{:else}
				<span class="chain-pill">{node.name}</span>
			{/if}
			{#if i < nodes.length - 1}
				<svg
					width="14"
					height="14"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					stroke-width="2"
					stroke-linecap="round"
					aria-hidden="true"
					class="chevron"
				>
					<path d="M9 6l6 6-6 6" />
				</svg>
			{/if}
		</div>
	{/each}
</div>

<style>
	.chain {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px;
	}

	.chain-step {
		display: inline-flex;
		align-items: center;
		gap: 6px;
	}

	.chain-pill {
		font-size: 13px;
		font-weight: 500;
		padding: 4px 10px;
		border-radius: var(--radius-pill);
		background: var(--bg-pill);
		color: var(--ink);
		text-decoration: none;
	}

	a.chain-pill:hover {
		background: var(--accent-soft);
		color: var(--accent-ink);
	}

	.chevron {
		color: var(--ink-muted);
	}
</style>
