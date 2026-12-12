<script lang="ts">
	import { createBrowserApi } from '$lib/api/client';

	interface Props {
		targetKind: 'entity' | 'incident' | 'report';
		targetId: string;
		targetLabel?: string;
		open: boolean;
		onClose: () => void;
	}

	let { targetKind, targetId, targetLabel = '', open, onClose }: Props = $props();

	let reason = $state('wrong_ownership');
	let message = $state('');
	let email = $state('');
	let submitting = $state(false);
	let errorText = $state('');
	let successText = $state('');

	const reasons = [
		{ value: 'wrong_ownership', label: 'Wrong parent company or ownership' },
		{ value: 'wrong_incident', label: 'Incident belongs to a different company' },
		{ value: 'outdated_status', label: 'Legal status changed or dismissed' },
		{ value: 'wrong_details', label: 'Wrong date, amount, or description' },
		{ value: 'other', label: 'Other mistake' }
	];

	async function handleSubmit(e: SubmitEvent) {
		e.preventDefault();
		errorText = '';
		successText = '';
		if (!message.trim()) {
			errorText = 'Please describe what looks wrong and include a link if you have one.';
			return;
		}
		submitting = true;
		try {
			const api = createBrowserApi();
			const { error, response } = await api.POST('/v1/feedback', {
				body: {
					target_kind: targetKind,
					target_id: targetId,
					reason,
					message: message.trim(),
					email: email.trim() ? email.trim() : null
				}
			});
			if (error) {
				if (response?.status === 429) {
					errorText = 'You have reached the daily limit of 5 error reports. Please try again tomorrow.';
				} else {
					errorText = error.detail || 'Could not submit your error report.';
				}
				return;
			}
			successText = 'Thanks — your report is in the review queue.';
			message = '';
			email = '';
		} catch {
			errorText = 'Network error while sending report.';
		} finally {
			submitting = false;
		}
	}
</script>

{#if open}
	<div class="backdrop" role="presentation" onclick={onClose}>
		<div
			class="modal card-ink-shadow"
			role="dialog"
			aria-modal="true"
			aria-labelledby="report-error-title"
			tabindex="-1"
			onclick={(e) => e.stopPropagation()}
			onkeydown={(e) => {
				if (e.key === 'Escape') onClose();
			}}
		>
			<div class="modal-head">
				<h2 id="report-error-title" class="display">Report an error</h2>
				<button type="button" class="close-btn" aria-label="Close" onclick={onClose}>×</button>
			</div>
			{#if targetLabel}
				<p class="target-note">About: <strong>{targetLabel}</strong></p>
			{/if}

			{#if successText}
				<div class="alert-ok" role="status">{successText}</div>
				<div class="actions">
					<button type="button" class="btn btn-primary" onclick={onClose}>Done</button>
				</div>
			{:else}
				<form onsubmit={handleSubmit} class="form">
					<label class="field">
						<span>What’s wrong?</span>
						<span class="select-field">
							<select bind:value={reason}>
								{#each reasons as r (r.value)}
									<option value={r.value}>{r.label}</option>
								{/each}
							</select>
							<!-- appearance: none drops the native arrow, so the field draws its own. -->
							<svg
								class="select-chev"
								aria-hidden="true"
								width="12"
								height="12"
								viewBox="0 0 12 12"
								fill="none"
								stroke="currentColor"
								stroke-width="1.8"
								stroke-linecap="round"
								stroke-linejoin="round"><path d="M3 4.5l3 3 3-3" /></svg
							>
						</span>
					</label>

					<label class="field">
						<span>Details (links to official sources help)</span>
						<textarea
							bind:value={message}
							rows="4"
							required
							maxlength="2000"
							placeholder="Tell us what should be corrected..."
						></textarea>
					</label>

					<label class="field">
						<span>Email (optional, only if you want a follow-up)</span>
						<input type="email" bind:value={email} placeholder="you@example.com" />
					</label>

					{#if errorText}
						<div class="alert-err" role="alert">{errorText}</div>
					{/if}

					<div class="actions">
						<button type="button" class="btn btn-secondary" onclick={onClose}>Cancel</button>
						<button type="submit" class="btn btn-primary" disabled={submitting}>
							{submitting ? 'Sending…' : 'Send report'}
						</button>
					</div>
				</form>
			{/if}
		</div>
	</div>
{/if}

<style>
	.backdrop {
		position: fixed;
		inset: 0;
		background: rgba(59, 42, 30, 0.55);
		display: flex;
		align-items: center;
		justify-content: center;
		padding: 16px;
		z-index: 200;
	}

	.modal {
		width: 100%;
		max-width: 480px;
		padding: 24px;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.modal-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
	}

	.modal-head h2 {
		font-size: 24px;
	}

	.close-btn {
		width: 44px;
		height: 44px;
		border: 1.5px solid var(--control);
		border-radius: 999px;
		background: var(--card);
		color: var(--ink);
		font-size: 22px;
		line-height: 1;
		cursor: pointer;
		transition: background-color 120ms ease, border-color 120ms ease;
	}

	.close-btn:hover {
		background: var(--selected-soft);
		border-color: var(--ink);
	}

	.close-btn:active {
		background: var(--fill);
	}

	.target-note {
		font-size: 14px;
		color: var(--muted);
	}

	.form {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.field {
		display: flex;
		flex-direction: column;
		gap: 5px;
		font-size: 13px;
		font-weight: 600;
		color: var(--muted);
	}

	select,
	textarea,
	input {
		width: 100%;
		padding: 10px 12px;
		border-radius: 12px;
		border: 1.5px solid var(--control);
		background: var(--paper);
		font-size: 15px;
		font-weight: 400;
		color: var(--ink);
	}

	/* The native select chrome (grey well, system arrow, platform font) was the one
	   thing in this modal that did not look like the rest of the site. */
	.select-field {
		position: relative;
		display: flex;
	}

	.select-field select {
		appearance: none;
		-webkit-appearance: none;
		padding-right: 38px;
		font-weight: 600;
		cursor: pointer;
	}

	.select-field select:hover {
		border-color: var(--ink);
	}

	.select-chev {
		position: absolute;
		right: 14px;
		top: 50%;
		transform: translateY(-50%);
		pointer-events: none;
		color: var(--ink-2);
	}

	select:focus-visible,
	textarea:focus-visible,
	input:focus-visible {
		outline: none;
		border-color: var(--ink);
		box-shadow: 0 0 0 3px var(--mustard-soft);
	}

	.alert-ok {
		padding: 12px 14px;
		border-radius: 12px;
		background: var(--olive-soft);
		color: var(--olive-ink);
		font-size: 14px;
		font-weight: 600;
	}

	.alert-err {
		padding: 10px 12px;
		border-radius: 12px;
		background: var(--rust-soft);
		color: var(--rust);
		font-size: 13px;
		font-weight: 600;
	}

	.actions {
		display: flex;
		justify-content: flex-end;
		gap: 10px;
		margin-top: 4px;
	}
</style>
