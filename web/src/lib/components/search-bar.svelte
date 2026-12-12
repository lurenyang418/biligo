<script lang="ts">
	import SearchIcon from '@lucide/svelte/icons/search';
	import XIcon from '@lucide/svelte/icons/x';
	import * as Input from '$lib/components/ui/input/index.js';

	export let placeholder: string = '搜索视频...';
	export let value: string = '';
	export let onSearch: ((query: string) => void) | undefined = undefined;

	function handleSearch() {
		if (onSearch) {
			onSearch(value);
		}
	}

	function handleClear() {
		value = '';
		handleSearch();
	}

	function handleKeydown(event: KeyboardEvent) {
		if (event.key === 'Enter') {
			handleSearch();
		}
	}
</script>

<div class="relative w-full">
	<SearchIcon
		class="text-muted-foreground pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2"
	/>
	<Input.Root
		type="text"
		{placeholder}
		bind:value
		onkeydown={handleKeydown}
		class="text-foreground dark:text-foreground h-9 pr-8 pl-9 text-sm"
	/>
	{#if value}
		<button
			type="button"
			class="text-muted-foreground hover:text-foreground absolute top-1/2 right-2.5 -translate-y-1/2 cursor-pointer p-0.5 transition-colors"
			title="清空搜索"
			aria-label="清空搜索"
			onclick={handleClear}
		>
			<XIcon class="h-3.5 w-3.5" />
		</button>
	{/if}
</div>
