<script lang="ts">
	import { Toaster as Sonner, type ToasterProps as SonnerProps } from 'svelte-sonner';
	import { mode } from 'mode-watcher';

	let { ...restProps }: SonnerProps = $props();
</script>

<Sonner
	theme={mode.current}
	closeButton
	closeButtonAriaLabel="关闭提示"
	class="toaster group"
	style="--normal-bg: var(--popover); --normal-text: var(--popover-foreground); --normal-border: var(--border);"
	{...restProps}
/>

<style>
	:global(.toaster [data-sonner-toast][data-styled='true']) {
		width: fit-content;
		min-width: 180px;
		max-width: 340px;
		right: 0;
		left: auto;
		padding: 10px 36px 10px 14px;
	}

	:global(.toaster [data-sonner-toast][data-styled='true'] [data-close-button]) {
		left: auto;
		right: 8px;
		top: 50%;
		transform: translateY(-50%);
		width: 22px;
		height: 22px;
		border: none;
		background: transparent;
		color: var(--muted-foreground);
		border-radius: 6px;
	}

	:global(.toaster [data-sonner-toast][data-styled='true']:hover [data-close-button]:hover) {
		background: var(--accent);
		color: var(--accent-foreground);
		border: none;
	}
</style>
