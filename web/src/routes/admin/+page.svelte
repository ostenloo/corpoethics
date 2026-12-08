<script lang="ts">
	import { enhance } from '$app/forms';
	import { createBrowserApi } from '$lib/api/client';
	import type { ActionData, PageData } from './$types';

	let { data, form }: { data: PageData; form: ActionData } = $props();

	interface PartyCandidate {
		entity_id: string;
		name: string;
		kind?: string;
		country?: string | null;
		industry_code?: string | null;
		match_confidence?: number;
		score?: number;
		chain?: string;
	}

	let cursorIndex = $state(0);
	let candIndex = $state(0);
	let showCorrectionForm = $state(false);

	// Unresolved input search
	let attachQuery = $state('');
	let attachResults = $state<{ entity_id: string; name: string; kind: string }[]>([]);
	let attachTimer: ReturnType<typeof setTimeout> | undefined;

	let queues = $derived([
		{ id: 'party_match', name: 'Party matches', count: data.openByKind['party_match'] ?? 0 },
		{
			id: 'ownership_conflict',
			name: 'Ownership conflicts',
			count: data.openByKind['ownership_conflict'] ?? 0
		},
		{ id: 'extraction', name: 'Extracted incidents', count: data.openByKind['extraction'] ?? 0 },
		{ id: 'feedback', name: 'Error reports', count: data.openByKind['feedback'] ?? 0 },
		{ id: 'unresolved', name: 'Unresolved inputs', count: data.unresolvedItems.length },
		{ id: 'dedupe', name: 'Dedupe candidates', count: data.openByKind['dedupe'] ?? 0 }
	]);

	let activeList = $derived(data.activeTab === 'unresolved' ? [] : data.reviewItems);
	let currentItem = $derived(activeList[cursorIndex] ?? null);
	let currentUnresolved = $derived(
		data.activeTab === 'unresolved' ? (data.unresolvedItems[cursorIndex] ?? null) : null
	);

	// Reset index when switching queues or reloading after a decision
	$effect(() => {
		if (cursorIndex >= activeList.length && data.activeTab !== 'unresolved') {
			cursorIndex = 0;
		}
		if (cursorIndex >= data.unresolvedItems.length && data.activeTab === 'unresolved') {
			cursorIndex = 0;
		}
		candIndex = 0;
	});

	let subject = $derived((currentItem?.subject ?? {}) as Record<string, unknown>);
	let candidates = $derived.by((): PartyCandidate[] => {
		const raw = currentItem?.candidates;
		if (Array.isArray(raw)) return raw as PartyCandidate[];
		return [];
	});

	let hasDbaFlag = $derived(
		typeof subject.raw_name === 'string' && /\bdba\b/i.test(subject.raw_name)
	);

	function submitActionForm(formId: string) {
		const el = document.getElementById(formId) as HTMLFormElement | null;
		el?.requestSubmit();
	}

	function onKeydown(e: KeyboardEvent) {
		const target = e.target as HTMLElement | null;
		if (
			target &&
			(target.tagName === 'INPUT' ||
				target.tagName === 'TEXTAREA' ||
				target.tagName === 'SELECT' ||
				target.isContentEditable)
		) {
			return;
		}
		if (e.metaKey || e.ctrlKey || e.altKey) return;

		if (e.key === 'j') {
			e.preventDefault();
			if (data.activeTab === 'party_match' && candidates.length > 0 && candIndex < candidates.length - 1) {
				candIndex++;
			} else if (cursorIndex < Math.max(activeList.length, data.unresolvedItems.length) - 1) {
				cursorIndex++;
				candIndex = 0;
			}
		} else if (e.key === 'k') {
			e.preventDefault();
			if (data.activeTab === 'party_match' && candIndex > 0) {
				candIndex--;
			} else if (cursorIndex > 0) {
				cursorIndex--;
				candIndex = 0;
			}
		} else if (e.key === 'a') {
			e.preventDefault();
			if (data.activeTab === 'party_match') submitActionForm(`match-form-${candIndex}`);
			else if (currentItem) submitActionForm('accept-form');
		} else if (e.key === 'f' && data.activeTab === 'party_match') {
			e.preventDefault();
			submitActionForm(`franchise-form-${candIndex}`);
		} else if (e.key === 'r') {
			e.preventDefault();
			submitActionForm('reject-form');
		} else if (e.key === 's') {
			e.preventDefault();
			submitActionForm('skip-form');
		} else if (e.key === 'e' && data.activeTab === 'feedback') {
			e.preventDefault();
			showCorrectionForm = !showCorrectionForm;
		}
	}

	function onAttachSearch() {
		const q = attachQuery.trim();
		if (attachTimer) clearTimeout(attachTimer);
		if (q.length < 2) {
			attachResults = [];
			return;
		}
		attachTimer = setTimeout(async () => {
			try {
				const api = createBrowserApi();
				const { data: res } = await api.GET('/v1/search', {
					params: { query: { q, limit: 6 } }
				});
				attachResults = (res?.results ?? []).map((r) => ({
					entity_id: r.entity_id,
					name: r.name,
					kind: r.kind
				}));
			} catch {
				attachResults = [];
			}
		}, 150);
	}
</script>

<svelte:window onkeydown={onKeydown} />

<svelte:head>
	<title>Corpoethics admin — review queue</title>
</svelte:head>

<div class="admin-shell">
	<header class="admin-header">
		<div class="admin-header-inner">
			<div class="admin-brand-group">
				<span class="admin-brand">corpoethics admin</span>
				<span class="ts-badge">Tailscale only</span>
			</div>
			<div class="admin-stats">
				<span>{data.decidedLastHour} reviewed this hour</span>
				{#if data.llm}
					<span class="sep">·</span>
					<span>
						LLM: ${data.llm.hosted_spend_usd_month.toFixed(2)}/${data.llm.hosted_max_usd_per_month.toFixed(0)}
						{data.llm.paused ? ' (paused)' : ''}
					</span>
				{/if}
				<form method="POST" action="?/logout">
					<button type="submit" class="logout-btn">Sign out</button>
				</form>
			</div>
		</div>
	</header>

	<div class="admin-body">
		<nav aria-label="Queues" class="queue-nav">
			{#each queues as q (q.id)}
				<a
					href="/admin?kind={q.id}"
					class="queue-link"
					class:active={data.activeTab === q.id}
				>
					<span>{q.name}</span>
					<span class="q-count">{q.count.toLocaleString('en-US')}</span>
				</a>
			{/each}
		</nav>

		<main id="main-content" class="admin-main">
			{#if form?.error}
				<div class="err-box" role="alert">{form.error}</div>
			{/if}

			{#if data.activeTab === 'unresolved'}
				<!-- Unresolved inputs queue -->
				<div class="main-head">
					<h1>
						Unresolved inputs
						{#if data.unresolvedItems.length > 0}
							· {cursorIndex + 1} of {data.unresolvedItems.length}
						{/if}
					</h1>
					<div class="sub-hint">Attach to an entity to create a manual alias</div>
				</div>

				{#if !currentUnresolved}
					<div class="card empty-box">No unresolved user inputs waiting.</div>
				{:else}
					<section class="card subject-card">
						<div class="field-full">
							<div class="field-label">Unmatched user input</div>
							<div class="mono-big">{currentUnresolved.raw_example}</div>
						</div>
						<div>
							<div class="field-label">Normalized</div>
							<div class="field-val">{currentUnresolved.norm}</div>
						</div>
						<div>
							<div class="field-label">Times seen</div>
							<div class="field-val">{currentUnresolved.seen_count}</div>
						</div>
					</section>

					<section class="card attach-card">
						<label for="attach-search" class="field-label">Search entity to attach</label>
						<input
							id="attach-search"
							type="search"
							bind:value={attachQuery}
							oninput={onAttachSearch}
							placeholder="Search company or brand…"
						/>
						{#if attachResults.length > 0}
							<div class="cand-list">
								{#each attachResults as r (r.entity_id)}
									<div class="cand-row">
										<div class="cand-info">
											<div class="cand-name">{r.name}</div>
											<div class="cand-chain">{r.kind}</div>
										</div>
										<form method="POST" action="?/unresolved" use:enhance>
											<input type="hidden" name="norm" value={currentUnresolved.norm} />
											<input type="hidden" name="raw_example" value={currentUnresolved.raw_example} />
											<input type="hidden" name="action" value="attach" />
											<input type="hidden" name="entity_id" value={r.entity_id} />
											<button type="submit" class="btn btn-primary">Attach alias</button>
										</form>
									</div>
								{/each}
							</div>
						{/if}
					</section>

					<div class="bottom-actions">
						<form id="reject-form" method="POST" action="?/unresolved" use:enhance>
							<input type="hidden" name="norm" value={currentUnresolved.norm} />
							<input type="hidden" name="action" value="drop" />
							<button type="submit" class="btn btn-warn-outline">Drop input</button>
						</form>
					</div>
				{/if}
			{:else}
				<!-- Standard review_queue kinds -->
				{@const total = data.openByKind[data.activeTab] ?? activeList.length}
				<div class="main-head">
					<h1>
						{queues.find((q) => q.id === data.activeTab)?.name ?? data.activeTab}
						{#if currentItem}
							· {cursorIndex + 1} of {total.toLocaleString('en-US')}
						{/if}
					</h1>
					<div class="sub-hint">
						{#if data.activeTab === 'party_match'}
							Fuzzy score 0.60–0.85 · needs a person
						{:else if data.activeTab === 'feedback'}
							Public error reports · accepted fixes layer over source data
						{:else if data.activeTab === 'ownership_conflict'}
							Sources disagree on controlling parent
						{:else}
							Human review queue
						{/if}
					</div>
				</div>

				{#if !currentItem}
					<div class="card empty-box">Queue is clear for this category.</div>
				{:else if data.activeTab === 'party_match'}
					<section class="card subject-card">
						<div class="field-full">
							<div class="field-label">Raw name in the record</div>
							<div class="mono-big">{String(subject.raw_name ?? '')}</div>
						</div>
						{#if subject.source}
							<div>
								<div class="field-label">Source</div>
								<div class="field-val">{String(subject.source)}</div>
							</div>
						{/if}
						{#if subject.country}
							<div>
								<div class="field-label">Country</div>
								<div class="field-val">{String(subject.country)}</div>
							</div>
						{/if}
						{#if subject.naics}
							<div>
								<div class="field-label">Industry (NAICS)</div>
								<div class="field-val">{String(subject.naics)}</div>
							</div>
						{/if}
						{#if hasDbaFlag}
							<div>
								<div class="field-label">Flag</div>
								<div class="field-val flag-warn">“dba” found: may be a franchisee</div>
							</div>
						{/if}
					</section>

					<section class="cand-section">
						<div class="field-label">Candidates</div>
						{#if candidates.length === 0}
							<div class="card empty-box">No stored candidates for this item.</div>
						{:else}
							{#each candidates as c, i (c.entity_id)}
								{@const sc = c.match_confidence ?? c.score ?? 0}
								<div class="card cand-row" class:selected={i === candIndex}>
									<span class="cand-score">{sc.toFixed(2)}</span>
									<div class="cand-info">
										<div class="cand-name">{c.name}</div>
										<div class="cand-chain">
											{[c.kind, c.country, c.industry_code ? `NAICS ${c.industry_code}` : null, c.chain]
												.filter(Boolean)
												.join(' · ')}
										</div>
									</div>
									<form id="match-form-{i}" method="POST" action="?/decide" use:enhance>
										<input type="hidden" name="id" value={currentItem.id} />
										<input type="hidden" name="action" value="confirm" />
										<input type="hidden" name="entity_id" value={c.entity_id} />
										<button type="submit" class="btn btn-primary">Match</button>
									</form>
									<form id="franchise-form-{i}" method="POST" action="?/decide" use:enhance>
										<input type="hidden" name="id" value={currentItem.id} />
										<input type="hidden" name="action" value="confirm" />
										<input type="hidden" name="entity_id" value={c.entity_id} />
										<input type="hidden" name="role" value="franchisee" />
										<button type="submit" class="btn btn-outline">As franchisee</button>
									</form>
								</div>
							{/each}
						{/if}
					</section>

					<div class="bottom-actions">
						<form id="reject-form" method="POST" action="?/decide" use:enhance>
							<input type="hidden" name="id" value={currentItem.id} />
							<input type="hidden" name="action" value="reject" />
							<button type="submit" class="btn btn-warn-outline">None of these</button>
						</form>
						<form id="skip-form" method="POST" action="?/decide" use:enhance>
							<input type="hidden" name="id" value={currentItem.id} />
							<input type="hidden" name="action" value="skip" />
							<button type="submit" class="btn btn-outline">Skip</button>
						</form>
					</div>
				{:else if data.activeTab === 'feedback'}
					<section class="card subject-card">
						<div class="field-full">
							<div class="field-label">Reported reason</div>
							<div class="mono-big">{String(subject.reason ?? 'Error report')}</div>
						</div>
						<div class="field-full">
							<div class="field-label">Message</div>
							<div class="field-val">{String(subject.message ?? '')}</div>
						</div>
						<div>
							<div class="field-label">Target</div>
							<div class="field-val">
								{String(subject.target_kind ?? '')}:
								{#if subject.target_kind === 'entity'}
									<a href="/e/{subject.target_id}" target="_blank">{String(subject.target_id)}</a>
								{:else if subject.target_kind === 'report'}
									<a href="/r/{subject.target_id}" target="_blank">{String(subject.target_id)}</a>
								{:else}
									<code>{String(subject.target_id)}</code>
								{/if}
							</div>
						</div>
						{#if subject.email}
							<div>
								<div class="field-label">Reporter email</div>
								<div class="field-val">{String(subject.email)}</div>
							</div>
						{/if}
					</section>

					<form id="accept-form" method="POST" action="?/decide" use:enhance class="card corr-card">
						<input type="hidden" name="id" value={currentItem.id} />
						<input type="hidden" name="action" value="confirm" />
						<input type="hidden" name="corr_target_kind" value={String(subject.target_kind ?? '')} />
						<input type="hidden" name="corr_target_id" value={String(subject.target_id ?? '')} />

						<div class="corr-head">
							<strong>Accept report</strong>
							{#if subject.target_kind === 'entity' || subject.target_kind === 'incident'}
								<button
									type="button"
									class="btn btn-outline"
									onclick={() => (showCorrectionForm = !showCorrectionForm)}
								>
									{showCorrectionForm ? 'Hide correction fields' : 'Attach correction (e)'}
								</button>
							{/if}
						</div>

						{#if showCorrectionForm && (subject.target_kind === 'entity' || subject.target_kind === 'incident')}
							<div class="corr-grid">
								<label>
									<span>Field to override</span>
									<select name="corr_field">
										{#if subject.target_kind === 'entity'}
											<option value="name">name</option>
											<option value="description">description</option>
											<option value="website">website</option>
											<option value="country">country</option>
											<option value="industry_code">industry_code</option>
										{:else}
											<option value="status">status</option>
											<option value="title">title</option>
											<option value="summary">summary</option>
											<option value="severity">severity</option>
											<option value="penalty_usd">penalty_usd</option>
											<option value="agency">agency</option>
										{/if}
									</select>
								</label>
								<label>
									<span>New value</span>
									<input name="corr_value" placeholder="Corrected value" />
								</label>
								<label class="field-full">
									<span>Correction reason</span>
									<input name="corr_reason" placeholder="Source / justification" />
								</label>
							</div>
						{/if}

						<div class="bottom-actions">
							<button type="submit" class="btn btn-primary">Accept</button>
						</div>
					</form>

					<div class="bottom-actions">
						<form id="reject-form" method="POST" action="?/decide" use:enhance>
							<input type="hidden" name="id" value={currentItem.id} />
							<input type="hidden" name="action" value="reject" />
							<button type="submit" class="btn btn-warn-outline">Reject report</button>
						</form>
						<form id="skip-form" method="POST" action="?/decide" use:enhance>
							<input type="hidden" name="id" value={currentItem.id} />
							<input type="hidden" name="action" value="skip" />
							<button type="submit" class="btn btn-outline">Skip</button>
						</form>
					</div>
				{:else}
					<!-- Ownership conflicts, extracted incidents, dedupe -->
					<section class="card subject-card">
						<div class="field-full">
							<div class="field-label">Item #{currentItem.id} ({currentItem.kind})</div>
							<pre class="json-block">{JSON.stringify(currentItem.subject, null, 2)}</pre>
						</div>
						{#if currentItem.candidates}
							<div class="field-full">
								<div class="field-label">Candidates / competing claims</div>
								<pre class="json-block">{JSON.stringify(currentItem.candidates, null, 2)}</pre>
							</div>
						{/if}
					</section>

					<div class="bottom-actions">
						<form id="accept-form" method="POST" action="?/decide" use:enhance>
							<input type="hidden" name="id" value={currentItem.id} />
							<input type="hidden" name="action" value="confirm" />
							<button type="submit" class="btn btn-primary">Accept</button>
						</form>
						<form id="reject-form" method="POST" action="?/decide" use:enhance>
							<input type="hidden" name="id" value={currentItem.id} />
							<input type="hidden" name="action" value="reject" />
							<button type="submit" class="btn btn-warn-outline">Reject</button>
						</form>
						<form id="skip-form" method="POST" action="?/decide" use:enhance>
							<input type="hidden" name="id" value={currentItem.id} />
							<input type="hidden" name="action" value="skip" />
							<button type="submit" class="btn btn-outline">Skip</button>
						</form>
					</div>
				{/if}
			{/if}

			<div class="shortcut-bar" aria-label="Keyboard shortcuts">
				<span><kbd>j</kbd> / <kbd>k</kbd> move</span>
				<span><kbd>a</kbd> accept / match top</span>
				{#if data.activeTab === 'party_match'}
					<span><kbd>f</kbd> franchisee</span>
				{/if}
				{#if data.activeTab === 'feedback'}
					<span><kbd>e</kbd> edit correction</span>
				{/if}
				<span><kbd>r</kbd> reject</span>
				<span><kbd>s</kbd> skip</span>
			</div>
		</main>
	</div>
</div>

<style>
	.admin-shell {
		min-height: 100vh;
		background: var(--bg-subtle);
	}

	.admin-header {
		background: var(--invert-bg);
		color: var(--invert-fg);
	}

	.admin-header-inner {
		padding: 0 24px;
		min-height: 56px;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
	}

	.admin-brand-group {
		display: flex;
		align-items: center;
		gap: 10px;
	}

	.admin-brand {
		font-family: var(--font-display);
		font-weight: 700;
		font-size: 18px;
	}

	.ts-badge {
		font-size: 12px;
		font-weight: 600;
		padding: 3px 8px;
		border-radius: 6px;
		background: var(--invert-badge-bg);
		color: var(--invert-muted);
	}

	.admin-stats {
		display: flex;
		align-items: center;
		gap: 10px;
		font-size: 13px;
		color: var(--invert-muted);
	}

	.logout-btn {
		border: 1px solid var(--invert-badge-bg);
		background: transparent;
		color: var(--invert-fg);
		border-radius: 8px;
		padding: 6px 10px;
		font-size: 12px;
	}

	.admin-body {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-start;
	}

	.queue-nav {
		flex: 1 1 220px;
		max-width: 260px;
		padding: 20px 12px;
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.queue-link {
		min-height: 44px;
		padding: 0 12px;
		border-radius: 10px;
		display: flex;
		align-items: center;
		justify-content: space-between;
		text-decoration: none;
		color: var(--ink);
		font-size: 14px;
		font-weight: 500;
	}

	.queue-link:hover {
		background: var(--border);
	}

	.queue-link.active {
		background: var(--invert-bg);
		color: var(--invert-fg);
	}

	.q-count {
		font-size: 12px;
		font-weight: 600;
	}

	.admin-main {
		flex: 999 1 640px;
		min-width: 0;
		padding: 20px 24px 40px;
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	.main-head {
		display: flex;
		flex-wrap: wrap;
		justify-content: space-between;
		align-items: baseline;
		gap: 8px;
	}

	.main-head h1 {
		font-size: 26px;
	}

	.sub-hint {
		font-size: 13px;
		color: var(--ink-muted);
	}

	.subject-card {
		padding: 18px 20px;
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(180px, 100%), 1fr));
		gap: 14px 24px;
	}

	.field-full {
		grid-column: 1 / -1;
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.field-label {
		font-size: 12px;
		font-weight: 600;
		color: var(--ink-muted);
	}

	.mono-big {
		font-family: var(--font-mono);
		font-size: 17px;
		font-weight: 600;
		word-break: break-word;
	}

	.field-val {
		font-size: 14px;
	}

	.flag-warn {
		color: var(--warn-ink);
		font-weight: 500;
	}

	.cand-section {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.cand-list {
		display: flex;
		flex-direction: column;
		gap: 8px;
		margin-top: 10px;
	}

	.cand-row {
		padding: 10px 12px 10px 16px;
		border-radius: 12px;
		border: 1.5px solid var(--border);
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 10px;
		background: var(--surface);
	}

	.cand-row.selected {
		border-color: var(--accent);
	}

	.cand-score {
		font-family: var(--font-mono);
		font-size: 13px;
		font-weight: 600;
		width: 40px;
		color: var(--ink-muted);
	}

	.cand-info {
		flex: 1 1 260px;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.cand-name {
		font-size: 15px;
		font-weight: 600;
	}

	.cand-chain {
		font-size: 13px;
		color: var(--ink-muted);
	}

	.attach-card,
	.corr-card {
		padding: 18px 20px;
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.attach-card input,
	.corr-grid input,
	.corr-grid select {
		height: 44px;
		padding: 0 12px;
		border-radius: 10px;
		border: 1px solid var(--border-strong);
		background: var(--surface);
		font-size: 14px;
	}

	.corr-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
	}

	.corr-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
		gap: 10px;
	}

	.corr-grid label {
		display: flex;
		flex-direction: column;
		gap: 4px;
		font-size: 12px;
		font-weight: 600;
		color: var(--ink-muted);
	}

	.bottom-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
	}

	.empty-box {
		padding: 24px;
		color: var(--ink-muted);
		font-size: 14px;
	}

	.json-block {
		margin: 0;
		padding: 12px;
		border-radius: 10px;
		background: var(--bg-subtle);
		font-family: var(--font-mono);
		font-size: 12px;
		overflow-x: auto;
	}

	.shortcut-bar {
		font-size: 13px;
		color: var(--ink-muted);
		display: flex;
		flex-wrap: wrap;
		gap: 14px;
		padding-top: 6px;
	}

	kbd {
		font-family: var(--font-mono);
		font-weight: 700;
		color: var(--ink);
	}

	.err-box {
		padding: 12px 14px;
		border-radius: 10px;
		background: var(--danger-soft);
		color: var(--danger-ink);
		font-size: 14px;
	}
</style>
