<script lang="ts">
	import Header from '$lib/components/Header.svelte';
	import { formatFullDate, humanizeSource, sourceCoverageText } from '$lib/format';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();
</script>

<svelte:head>
	<title>Sources — Corpoethics</title>
	<meta
		name="description"
		content="Every public data source used by Corpoethics, its license, record count, and freshness status."
	/>
</svelte:head>

<Header active="sources" />

<main id="main-content" class="container sources-main">
	<section class="intro">
		<h1>Sources</h1>
		<p>
			Every record on Corpoethics comes from one of these. Each refreshes on its own schedule; a
			source marked stale hasn’t updated on time, and its data may be out of date.
		</p>
	</section>

	{#if data.error}
		<div class="err-box" role="alert">{data.error}</div>
	{:else}
		<div class="card table-wrap">
			<table>
				<thead>
					<tr>
						<th>Source</th>
						<th>What it covers</th>
						<th>License</th>
						<th>Last updated</th>
						<th>Status</th>
					</tr>
				</thead>
				<tbody>
					{#each data.sources as src (src.name)}
						<tr>
							<td class="src-name">
								{#if src.homepage_url}
									<a href={src.homepage_url} target="_blank" rel="noopener noreferrer">
										{humanizeSource(src.name)}
									</a>
								{:else}
									{humanizeSource(src.name)}
								{/if}
							</td>
							<td class="covers">{sourceCoverageText(src.name)}</td>
							<td class="muted nowrap">{src.license}</td>
							<td class="muted nowrap">
								{src.last_success_at ? formatFullDate(src.last_success_at) : 'Not yet ingested'}
							</td>
							<td>
								{#if !src.enabled}
									<span class="chip chip-neutral">Planned</span>
								{:else if src.stale}
									<span class="chip chip-limited">Stale</span>
								{:else}
									<span class="chip chip-strong">Fresh</span>
								{/if}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{/if}

	<p class="footnote">
		Open Food Facts data is available under the Open Database License (ODbL). Wikidata is CC0. US
		federal government records are public domain.
	</p>
</main>

<style>
	.sources-main {
		padding-top: 48px;
		padding-bottom: 64px;
		display: flex;
		flex-direction: column;
		gap: 24px;
	}

	.intro {
		max-width: var(--max-w-narrow);
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	h1 {
		font-size: clamp(32px, 5vw, 44px);
		letter-spacing: -1px;
	}

	.intro p {
		font-size: 17px;
		line-height: 1.5;
		color: var(--ink-secondary);
	}

	.table-wrap {
		overflow-x: auto;
	}

	table {
		width: 100%;
		border-collapse: collapse;
		font-size: 14px;
		min-width: 720px;
	}

	th {
		text-align: left;
		color: var(--ink-muted);
		font-size: 12px;
		font-weight: 600;
		padding: 14px 16px;
	}

	th:first-child,
	td:first-child {
		padding-left: 20px;
	}

	th:last-child,
	td:last-child {
		padding-right: 20px;
	}

	td {
		padding: 14px 16px;
		border-top: 1px solid var(--divider);
	}

	.src-name {
		font-weight: 600;
	}

	.src-name a {
		color: var(--ink);
	}

	.src-name a:hover {
		color: var(--accent);
	}

	.covers {
		color: var(--ink-secondary);
	}

	.muted {
		color: var(--ink-muted);
	}

	.nowrap {
		white-space: nowrap;
	}

	.footnote {
		font-size: 13px;
		color: var(--ink-muted);
	}

	.err-box {
		padding: 14px 16px;
		border-radius: 12px;
		background: var(--danger-soft);
		color: var(--danger-ink);
		font-size: 14px;
	}
</style>
