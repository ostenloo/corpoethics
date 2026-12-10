<script lang="ts">
	interface Props {
		open: boolean;
		title: string;
		message: string;
		confirmLabel?: string;
		cancelLabel?: string;
		busy?: boolean;
		busyLabel?: string;
		errorText?: string;
		onConfirm: () => void;
		onCancel: () => void;
	}

	let {
		open,
		title,
		message,
		confirmLabel = 'Delete',
		cancelLabel = 'Cancel',
		busy = false,
		busyLabel = 'Deleting…',
		errorText = '',
		onConfirm,
		onCancel
	}: Props = $props();
</script>

{#if open}
	<div
		class="backdrop"
		role="presentation"
		onclick={() => {
			if (!busy) onCancel();
		}}
	>
		<div
			class="modal card-ink-shadow"
			role="alertdialog"
			aria-modal="true"
			aria-labelledby="confirm-modal-title"
			aria-describedby="confirm-modal-desc"
			tabindex="-1"
			onclick={(e) => e.stopPropagation()}
			onkeydown={(e) => {
				if (e.key === 'Escape' && !busy) onCancel();
			}}
		>
			<div class="modal-head">
				<h2 id="confirm-modal-title" class="display">{title}</h2>
				<button
					type="button"
					class="close-btn"
					aria-label="Close"
					disabled={busy}
					onclick={onCancel}
				>
					×
				</button>
			</div>

			<p id="confirm-modal-desc" class="modal-body">{message}</p>

			{#if errorText}
				<div class="alert-err" role="alert">{errorText}</div>
			{/if}

			<div class="actions">
				<button type="button" class="btn btn-secondary" disabled={busy} onclick={onCancel}>
					{cancelLabel}
				</button>
				<button type="button" class="btn btn-danger" disabled={busy} onclick={onConfirm}>
					{busy ? busyLabel : confirmLabel}
				</button>
			</div>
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
		z-index: 220;
	}

	.modal {
		width: 100%;
		max-width: 440px;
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
		line-height: 1.15;
	}

	.close-btn {
		width: 40px;
		height: 40px;
		border: 1.5px solid var(--control);
		border-radius: 999px;
		background: var(--card);
		color: var(--ink);
		font-size: 20px;
		line-height: 1;
		flex: none;
	}

	.close-btn:hover:not(:disabled) {
		background: var(--selected-soft);
	}

	.modal-body {
		font-size: 15px;
		line-height: 1.5;
		color: var(--ink-2);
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
		margin-top: 6px;
	}
</style>
