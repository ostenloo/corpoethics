<svelte:head>
	<title>How scores work · corpoethics</title>
</svelte:head>

<main class="wrap about-main">
	<section class="intro">
		<h1 class="display about-h1">How scores work</h1>
		<p class="about-lead">
			Corpoethics traces each brand to the company that owns it, collects that company’s public
			enforcement records, and turns them into a score you can check line by line.
		</p>
	</section>

	<section class="callout">
		<div class="display callout-h">We only score what we can show.</div>
		<p class="callout-p">
			If no public records cover an issue yet, we don’t ask about it and don’t score it. It appears
			once a source arrives.
		</p>
	</section>

	<section class="sec">
		<h2 class="display sec-h">1. Who owns what</h2>
		<p>
			Ownership comes from SEC filings (subsidiary lists), GLEIF (LEI ownership data), Wikidata and
			Open Food Facts, in that order of trust. When they disagree, the more official source wins and a
			person reviews the conflict. Minority stakes and index funds don’t count toward a company’s score.
		</p>
	</section>

	<section class="sec">
		<h2 class="display sec-h">2. What counts as an incident</h2>
		<p>
			An incident is a public record: a fine, settlement, conviction, recall or formal charge from a
			government agency or court. Each one links to its source. We give each a severity from 1 to 5:
		</p>
		<div class="table-wrap">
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

	<section class="sec">
		<h2 class="display sec-h">3. Outcome and age matter</h2>
		<p>
			A conviction or admission counts fully, a settlement a little less, a charge less again, and an
			allegation least. Dismissed cases are shown but never counted. Older incidents fade, losing half
			their weight every five years.
		</p>
	</section>

	<section class="sec">
		<h2 class="display sec-h">4. Fair comparisons</h2>
		<p>
			Big companies have more records just by being big, so we adjust for size and compare each
			company only with others in its industry. Incidents from before a company bought a brand count
			for less.
		</p>
	</section>

	<section class="sec">
		<h2 class="display sec-h">5. Your values match</h2>
		<p>
			Each issue counts by how much you said it matters, from “Not at all” (doesn’t count) to “Top
			priority” (counts fully). Each product counts by how often you use it. Values match compares
			the record of the company behind each product with those priorities, 0–100.
		</p>
	</section>

	<section class="sec">
		<h2 class="display sec-h">6. Where you stand politically</h2>
		<p>
			Your answers place you on two scales: the government’s role in the economy, and how many rules
			government sets on personal choices. A company is placed on the same scales by how the
			lawmakers it funds voted on those same questions, weighted by how much money each one got.
			Political closeness is 100 minus the distance between you and the company. We never label
			anyone left or right, and neither end of a scale is better.
		</p>
	</section>

	<section class="sec">
		<h2 class="display sec-h">7. Fit and swaps</h2>
		<p>
			Fit blends values match and political closeness using the balance you choose on your report,
			from all values to all politics. Suggested swaps are the alternatives with the highest fit for
			you, so changing the balance can change the advice.
		</p>
	</section>

	<section class="limits">
		<h2 class="display limits-h">Limits and corrections</h2>
		<p>
			Coverage is strongest for US companies and federal records. Issues without live records aren’t
			asked about or scored yet. A company’s political position reflects where its money went, not
			what it says, and because lawmakers mostly vote along party lines, companies tend to cluster.
			Spot a mistake? Use “Report an error” on any company or report page, and a person will review
			it. Every source and its freshness is listed on the <a href="/sources">Sources</a> page.
		</p>
	</section>
</main>

<style>
	.about-main {
		padding-top: 56px;
		padding-bottom: 72px;
		display: flex;
		flex-direction: column;
		gap: 36px;
		font-size: 16px;
		line-height: 1.6;
	}

	.intro {
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.about-h1 {
		font-size: clamp(34px, 4.5vw, 44px);
		line-height: 1.05;
	}

	.about-lead {
		font-size: 18px;
		color: var(--ink-2);
	}

	.callout {
		background: var(--mustard-soft);
		border: 2px solid var(--ink);
		border-radius: 16px;
		padding: 24px;
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.callout-h {
		font-size: 22px;
	}

	.callout-p {
		font-size: 15px;
		color: var(--ink-2);
	}

	.sec {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.sec-h {
		font-size: 26px;
	}

	.table-wrap {
		background: var(--card);
		border: 1.5px solid var(--line);
		border-radius: 12px;
		overflow-x: auto;
	}

	table {
		width: 100%;
		border-collapse: collapse;
		font-size: 14px;
		line-height: 1.45;
	}

	thead tr {
		text-align: left;
		color: var(--muted);
		font-size: 12px;
	}

	th,
	td {
		padding: 10px 14px;
	}

	tbody tr {
		border-top: 1px solid var(--fill);
	}

	.sev {
		font-weight: 700;
		width: 72px;
	}

	.limits {
		border-top: 1px solid var(--line);
		padding-top: 24px;
		display: flex;
		flex-direction: column;
		gap: 8px;
		color: var(--ink-2);
		font-size: 15px;
	}

	.limits-h {
		font-size: 20px;
	}
</style>
