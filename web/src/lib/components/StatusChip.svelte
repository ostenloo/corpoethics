<script lang="ts">
	import { statusMeta } from '$lib/format';

	interface Props {
		status: string;
	}

	let { status }: Props = $props();
	let meta = $derived(statusMeta(status));
</script>

<span
	class="chip"
	class:chip-limited={meta.tone === 'warn'}
	class:chip-danger={meta.tone === 'danger'}
	class:chip-neutral={meta.tone === 'neutral'}
>
	{meta.label}
</span>
