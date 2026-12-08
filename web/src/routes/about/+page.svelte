<script lang="ts">
	import Header from '$lib/components/Header.svelte';
</script>

<svelte:head>
	<title>How scores work — Corpoethics</title>
	<meta
		name="description"
		content="How Corpoethics traces brand ownership, collects public enforcement records, and computes transparent corporate scores."
	/>
</svelte:head>

<Header active="about" />

<main id="main-content" class="container about-main">
	<section class="intro">
		<h1>How scores work</h1>
		<p class="lead">
			Corpoethics traces each brand to the company that owns it, collects that company’s public
			enforcement records, and turns them into a score you can check line by line.
		</p>
	</section>

	<section class="callout" aria-label="No data rule">
		<div class="callout-title">No data is not the same as clean.</div>
		<p class="callout-body">
			When no source covers an issue for a company, we show “not enough data”, never a perfect
			score.
		</p>
	</section>

	<section class="block">
		<h2>1. Who owns what</h2>
		<p>
			Ownership comes from SEC filings (subsidiary lists), the global LEI register, Wikidata and
			Open Food Facts, in that order of trust. When they disagree, the more official source wins and
			a person reviews the conflict. Minority stakes and index funds don’t count toward a company’s
			score.
		</p>
	</section>

	<section class="block">
		<h2>2. What counts as an incident</h2>
		<p>
			An incident is a public record: a fine, settlement, conviction, recall or formal charge from a
			government agency or court. Each one links to its source. We give each a severity from 1 to 5:
		</p>
		<div class="card table-wrap">
			<table>
				<thead>
					<tr>
						<th>Severity</th>
						<th>Examples</th>
					</tr>
				</thead>
				<tbody>
					<tr>
						<td class="sev">5</td>
						<td>Deaths, criminal conviction, penalty of $100M or more, forced or child labor</td>
					</tr>
					<tr>
						<td class="sev">4</td>
						<td>Penalty of $10M–$100M, willful or repeat safety violations, serious injuries</td>
					</tr>
					<tr>
						<td class="sev">3</td>
						<td>Penalty of $1M–$10M</td>
					</tr>
					<tr>
						<td class="sev">2</td>
						<td>Penalty of $100K–$1M</td>
					</tr>
					<tr>
						<td class="sev">1</td>
						<td>Anything smaller</td>
					</tr>
				</tbody>
			</table>
		</div>
	</section>

	<section class="block">
		<h2>3. Outcome and age matter</h2>
		<p>
			A conviction counts fully, a settlement a little less, a charge less again, and an allegation
			least. Dismissed cases are shown but never counted. Older incidents fade, losing half their
			weight every five years.
		</p>
	</section>

	<section class="block">
		<h2>4. Fair comparisons</h2>
		<p>
			Big companies have more records just by being big, so we adjust for size and compare each
			company only with others in its industry. Incidents from before a company bought a brand count
			for less.
		</p>
	</section>

	<section class="block">
		<h2>5. Your score</h2>
		<p>
			Your report weights each issue by how much you said it matters, and each product by how often
			you use it. Dealbreakers flag any company with a serious, resolved case on that issue.
			Political spending is shown as amounts only, and only if you ask.
		</p>
	</section>

	<section class="limits">
		<h2>Limits and corrections</h2>
		<p>
			Coverage is strongest for US companies and federal records. Some issues, like animal welfare
			and tax, have little structured data yet. Spot a mistake? Use “Report an error” on any page,
			and a person will review it. Every source and its freshness is listed on the
			<a href="/sources">Sources</a> page.
		</p>
	</section>
</main>

<style>
	.about-main {
		max-width: var(--max-w-narrow);
		padding-top: 48px;
		padding-bottom: 72px;
		display: flex;
		flex-direction: column;
		gap: 34px;
		font-size: 16px;
		line-height: 1.6;
	}

	.intro {
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	h1 {
		font-size: clamp(32px, 5vw, 44px);
		line-height: 1.05;
		letter-spacing: -1px;
	}

	.lead {
		font-size: 18px;
		color: var(--ink-secondary);
	}

	.callout {
		background: var(--invert-bg);
		color: var(--invert-fg);
		border-radius: var(--radius-lg);
		padding: 24px;
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.callout-title {
		font-family: var(--font-display);
		font-size: 22px;
		font-weight: 700;
	}

	.callout-body {
		font-size: 15px;
		color: var(--invert-muted);
	}

	.block {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	h2 {
		font-size: 26px;
		letter-spacing: -0.3px;
	}

	.table-wrap {
		overflow-x: auto;
	}

	table {
		width: 100%;
		border-collapse: collapse;
		font-size: 14px;
		line-height: 1.45;
	}

	th {
		text-align: left;
		color: var(--ink-muted);
		font-size: 12px;
		font-weight: 600;
		padding: 10px 14px;
	}

	td {
		padding: 10px 14px;
		border-top: 1px solid var(--divider);
	}

	td.sev {
		font-weight: 600;
		width: 80px;
	}

	.limits {
		border-top: 1px solid var(--border);
		padding-top: 24px;
		display: flex;
		flex-direction: column;
		gap: 8px;
		color: var(--ink-secondary);
		font-size: 15px;
	}

	.limits h2 {
		font-size: 20px;
	}
</style>
