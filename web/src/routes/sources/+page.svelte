<script lang="ts">
	import { formatDate } from '$lib/format';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	const prettyMeta: Record<string, { label: string; covers: string }> = {
		echo: { label: 'EPA ECHO', covers: 'Environmental enforcement cases' },
		osha: { label: 'OSHA', covers: 'Workplace safety inspections and violations' },
		whd: { label: 'DOL Wage and Hour', covers: 'Wage theft and child labor cases' },
		openfda: { label: 'openFDA', covers: 'Food, drug and device recalls' },
		cpsc: { label: 'CPSC', covers: 'Consumer product recalls' },
		nhtsa: { label: 'NHTSA', covers: 'Vehicle safety recalls' },
		cpr: { label: 'Corporate Prosecution Registry', covers: 'Federal corporate criminal cases' },
		fec: { label: 'FEC', covers: 'Corporate PAC contributions' },
		lda: { label: 'Senate LDA', covers: 'Federal lobbying disclosures' },
		sec: { label: 'SEC EDGAR', covers: 'Subsidiary lists from annual reports' },
		wikidata: { label: 'Wikidata', covers: 'Companies, brands and ownership' },
		gleif: { label: 'GLEIF', covers: 'Legal Entity Identifiers and corporate parents' },
		off: { label: 'Open Food Facts', covers: 'Grocery brands and barcodes' },
		rollcall: { label: 'Congressional roll-call votes', covers: 'Lawmaker votes matched to quiz statements' },
		ghgrp: { label: 'EPA GHGRP', covers: 'Facility greenhouse-gas emissions' },
		hhsocr: { label: 'HHS OCR', covers: 'Health data breach disclosures' },
		nlrb: { label: 'NLRB', covers: 'Labor relations and union cases' },
		opensanctions: { label: 'OpenSanctions', covers: 'Sanctions and watchlists' },
		bcorp: { label: 'B Corp Directory', covers: 'Certified B Corporation directory' }
	};

	function sourceLabel(name: string): string {
		return prettyMeta[name]?.label || name.toUpperCase();
	}

	function sourceCovers(name: string, fallback: string): string {
		return prettyMeta[name]?.covers || fallback;
	}
</script>

<svelte:head>
	<title>Sources · corpoethics</title>
</svelte:head>

<main class="wrap sources-main">
	<section class="sources-head">
		<h1 class="display sources-h1">Sources</h1>
		<p class="sources-lead">
			Every record on Corpoethics comes from one of these. Each refreshes on its own schedule; a
			source marked stale hasn’t updated on time, and its data may be out of date.
		</p>
	</section>

	{#if data.error}
		<div class="card err-box">{data.error}</div>
	{:else}
		<div class="card-shadow table-card">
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
										{sourceLabel(src.name)}
									</a>
								{:else}
									{sourceLabel(src.name)}
								{/if}
							</td>
							<td class="src-covers">{sourceCovers(src.name, src.attribution)}</td>
							<td class="src-meta">{src.license}</td>
							<td class="src-meta">
								{src.last_success_at ? formatDate(src.last_success_at) : '—'}
							</td>
							<td>
								{#if !src.last_success_at}
									<span class="chip chip-fill">Pending</span>
								{:else if src.stale}
									<span class="chip chip-orange">Stale</span>
								{:else}
									<span class="chip chip-olive">Fresh</span>
								{/if}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{/if}

	<p class="sources-foot">
		Open Food Facts data is available under the Open Database License. Wikidata is CC0. Government
		records are public domain.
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

	.sources-head {
		display: flex;
		flex-direction: column;
		gap: 10px;
		max-width: 760px;
	}

	.sources-h1 {
		font-size: clamp(34px, 4.5vw, 44px);
	}

	.sources-lead {
		font-size: 17px;
		line-height: 1.5;
		color: var(--ink-2);
	}

	.err-box {
		padding: 20px;
		color: var(--rust);
	}

	.table-card {
		overflow-x: auto;
	}

	table {
		width: 100%;
		border-collapse: collapse;
		font-size: 14px;
		min-width: 760px;
	}

	thead tr {
		text-align: left;
		color: var(--muted);
		font-size: 12px;
	}

	th {
		padding: 14px 16px;
		font-weight: 600;
	}

	td {
		padding: 14px 16px;
	}

	tbody tr {
		border-top: 1px solid var(--fill);
	}

	.src-name {
		font-weight: 600;
		white-space: nowrap;
	}

	.src-covers {
		color: var(--ink-2);
	}

	.src-meta {
		color: var(--muted);
		white-space: nowrap;
	}

	.sources-foot {
		font-size: 13px;
		color: var(--muted);
	}
</style>
