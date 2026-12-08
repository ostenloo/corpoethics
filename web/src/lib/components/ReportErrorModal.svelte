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
			successText = 'Thanks — your report is in the human review queue.';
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
			class="modal card"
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
				<h2 id="report-error-title">Report an error</h2>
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
						<select bind:value={reason}>
							{#each reasons as r (r.value)}
								<option value={r.value}>{r.label}</option>
							{/each}
						</select>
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
						<button type="button" class="btn btn-outline" onclick={onClose}>Cancel</button>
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
		background: rgba(15, 17, 20, 0.55);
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
		font-size: 22px;
	}

	.close-btn {
		width: 36px;
		height: 36px;
		border: 1px solid var(--border);
		border-radius: 8px;
		background: transparent;
		font-size: 20px;
		line-height: 1;
	}

	.target-note {
		font-size: 14px;
		color: var(--ink-muted);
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
		color: var(--ink-muted);
	}

	select,
	textarea,
	input {
		width: 100%;
		padding: 10px 12px;
		border-radius: 10px;
		border: 1px solid var(--border-strong);
		background: var(--surface);
		font-size: 14px;
		font-weight: 400;
		color: var(--ink);
	}

	.alert-ok {
		padding: 12px 14px;
		border-radius: 10px;
		background: var(--accent-soft);
		color: var(--accent-ink);
		font-size: 14px;
		font-weight: 500;
	}

	.alert-err {
		padding: 10px 12px;
		border-radius: 10px;
		background: var(--danger-soft);
		color: var(--danger-ink);
		font-size: 13px;
		font-weight: 500;
	}

	.actions {
		display: flex;
		justify-content: flex-end;
		gap: 8px;
		margin-top: 4px;
	}
</style>
