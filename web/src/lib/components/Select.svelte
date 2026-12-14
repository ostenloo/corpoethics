<script lang="ts" generics="T extends string">
	// A themed stand-in for <select>. The closed control could always be styled, but the
	// open menu is drawn by the OS (the grey macOS sheet), which no CSS reaches. This
	// draws its own menu in the site's popover style and keeps the listbox keyboard
	// model: arrows, Home/End, type-to-jump, Enter/Space to pick, Escape to back out.
	import { tick } from 'svelte';

	interface Option {
		value: T;
		label: string;
	}

	interface Props {
		value: T;
		options: Option[];
		onchange?: (value: T) => void;
		/** id of the element that names this control (the visible label). */
		labelledby?: string;
		/** 'pill' is the compact filled control; 'field' is the bordered form input. */
		variant?: 'pill' | 'field';
	}

	let { value = $bindable(), options, onchange, labelledby, variant = 'field' }: Props = $props();

	const uid = $props.id();
	const listId = `${uid}-list`;
	const optId = (i: number) => `${uid}-opt-${i}`;

	let open = $state(false);
	let active = $state(0);
	let root = $state<HTMLElement | null>(null);
	let trigger = $state<HTMLButtonElement | null>(null);
	let list = $state<HTMLElement | null>(null);

	const selectedIndex = $derived(Math.max(0, options.findIndex((o) => o.value === value)));
	const current = $derived(options[selectedIndex]);

	async function show() {
		active = selectedIndex;
		open = true;
		await tick();
		list?.focus();
		scrollActive();
	}

	function hide(refocus = true) {
		open = false;
		if (refocus) trigger?.focus();
	}

	function pick(i: number) {
		const o = options[i];
		if (!o) return;
		if (o.value !== value) {
			value = o.value;
			onchange?.(o.value);
		}
		hide();
	}

	function move(i: number) {
		active = Math.min(options.length - 1, Math.max(0, i));
		scrollActive();
	}

	function scrollActive() {
		list?.querySelector(`#${CSS.escape(optId(active))}`)?.scrollIntoView({ block: 'nearest' });
	}

	// Type-to-jump, as a native select does: letters typed in quick succession build a
	// prefix, and a pause starts a new one.
	let typed = '';
	let typedAt = 0;
	function typeahead(ch: string) {
		const now = Date.now();
		typed = now - typedAt > 600 ? ch : typed + ch;
		typedAt = now;
		const q = typed.toLowerCase();
		const from = typed.length === 1 ? active + 1 : active;
		for (let k = 0; k < options.length; k++) {
			const i = (from + k) % options.length;
			if (options[i].label.toLowerCase().startsWith(q)) return move(i);
		}
	}

	function onTriggerKey(e: KeyboardEvent) {
		if (['ArrowDown', 'ArrowUp', 'Enter', ' '].includes(e.key)) {
			e.preventDefault();
			show();
		}
	}

	function onListKey(e: KeyboardEvent) {
		switch (e.key) {
			case 'ArrowDown':
				e.preventDefault();
				return move(active + 1);
			case 'ArrowUp':
				e.preventDefault();
				return move(active - 1);
			case 'Home':
				e.preventDefault();
				return move(0);
			case 'End':
				e.preventDefault();
				return move(options.length - 1);
			case 'Enter':
			case ' ':
				e.preventDefault();
				return pick(active);
			case 'Escape':
				e.preventDefault();
				e.stopPropagation(); // close the menu, not the modal around it
				return hide();
			case 'Tab':
				return hide(false);
		}
		if (e.key.length === 1 && !e.metaKey && !e.ctrlKey && !e.altKey) typeahead(e.key);
	}

	function onWindowPointer(e: PointerEvent) {
		if (open && root && !root.contains(e.target as Node)) hide(false);
	}
</script>

<svelte:window onpointerdown={onWindowPointer} />

<div class="sel sel-{variant}" class:is-open={open} bind:this={root}>
	<button
		bind:this={trigger}
		type="button"
		class="sel-trigger"
		aria-haspopup="listbox"
		aria-expanded={open}
		aria-controls={listId}
		aria-labelledby={labelledby ? `${labelledby} ${uid}-value` : undefined}
		onmousedown={(e) => {
			// Safari can blur the list before the click, making the toggle reopen it.
			if (open) e.preventDefault();
		}}
		onclick={() => (open ? hide() : show())}
		onkeydown={onTriggerKey}
	>
		<span class="sel-value" id="{uid}-value">{current?.label ?? ''}</span>
		<svg
			class="sel-chev"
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
	</button>

	{#if open}
		<ul
			bind:this={list}
			id={listId}
			class="sel-menu"
			role="listbox"
			tabindex="-1"
			aria-labelledby={labelledby}
			aria-activedescendant={optId(active)}
			onkeydown={onListKey}
			onblur={(e) => {
				if (!root?.contains(e.relatedTarget as Node)) hide(false);
			}}
		>
			{#each options as o, i (o.value)}
				<!-- Keys are handled once on the listbox (aria-activedescendant), not per option. -->
				<!-- svelte-ignore a11y_click_events_have_key_events -->
				<li
					id={optId(i)}
					class="sel-opt"
					class:is-active={i === active}
					role="option"
					aria-selected={i === selectedIndex}
					onpointermove={() => (active = i)}
					onclick={() => pick(i)}
				>
					<span class="sel-opt-label">{o.label}</span>
					{#if i === selectedIndex}
						<svg
							class="sel-check"
							aria-hidden="true"
							width="14"
							height="14"
							viewBox="0 0 14 14"
							fill="none"
							stroke="currentColor"
							stroke-width="2"
							stroke-linecap="round"
							stroke-linejoin="round"><path d="M3 7.5l2.5 2.5L11 4.5" /></svg
						>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
</div>

<style>
	.sel {
		position: relative;
		display: flex;
		flex: 1;
		min-width: 0;
	}

	.sel-trigger {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: 8px;
		font: inherit;
		color: var(--ink);
		cursor: pointer;
		text-align: left;
	}

	.sel-value {
		flex: 1;
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.sel-chev {
		flex: none;
		color: var(--ink-2);
		transition: transform 0.15s ease;
	}

	.is-open .sel-chev {
		transform: rotate(180deg);
	}

	/* The compact filled pill, as on the map's sort control. */
	.sel-pill .sel-trigger {
		border: none;
		border-radius: 999px;
		background: var(--fill);
		padding: 10px 13px 10px 14px;
		font-size: 13px;
		font-weight: 700;
	}

	.sel-pill .sel-trigger:hover,
	.sel-pill.is-open .sel-trigger {
		background: var(--mustard-soft);
	}

	/* The bordered form field, matching the inputs around it. */
	.sel-field .sel-trigger {
		padding: 10px 14px 10px 12px;
		border-radius: 12px;
		border: 1.5px solid var(--control);
		background: var(--paper);
		font-size: 15px;
		font-weight: 600;
	}

	.sel-field .sel-trigger:hover,
	.sel-field.is-open .sel-trigger {
		border-color: var(--ink);
	}

	.sel-trigger:focus-visible {
		outline: none;
		box-shadow: 0 0 0 3px var(--mustard-soft);
	}

	.sel-field .sel-trigger:focus-visible {
		border-color: var(--ink);
	}

	.sel-pill .sel-trigger:focus-visible {
		box-shadow: 0 0 0 2px var(--ink);
	}

	/* The menu borrows the site's popover: card paper, ink rule, hard offset shadow. */
	.sel-menu {
		position: absolute;
		top: calc(100% + 8px);
		left: 0;
		right: 0;
		min-width: max-content;
		max-height: 280px;
		overflow-y: auto;
		overscroll-behavior: contain;
		margin: 0;
		padding: 6px;
		list-style: none;
		background: var(--card);
		border: 2px solid var(--ink);
		border-radius: 14px;
		box-shadow: 4px 4px 0 var(--ink);
		z-index: 90;
		outline: none;
		animation: sel-in 0.12s ease-out;
	}

	@keyframes sel-in {
		from {
			opacity: 0;
			transform: translateY(-4px);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.sel-menu {
			animation: none;
		}
		.sel-chev {
			transition: none;
		}
	}

	.sel-opt {
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 8px 10px;
		border-radius: 9px;
		font-size: 14px;
		font-weight: 600;
		color: var(--ink);
		cursor: pointer;
		white-space: nowrap;
	}

	.sel-pill .sel-opt {
		font-size: 13px;
	}

	.sel-opt-label {
		flex: 1;
	}

	.sel-opt.is-active {
		background: var(--selected-soft);
	}

	.sel-opt[aria-selected='true'] {
		font-weight: 800;
	}

	.sel-check {
		flex: none;
		color: var(--orange);
	}

	@media (max-width: 899px) {
		.sel-pill .sel-trigger {
			min-height: 44px;
			font-size: 14px;
		}
	}
</style>
