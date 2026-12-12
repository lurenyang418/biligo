<script lang="ts">
	export let open: boolean = false;
	export let onOpenChange: (open: boolean) => void = () => {};
	export let title: string;
	export let titleTooltip: string = '';
	export let isMobile: boolean = false;
	export let backgroundImage: string = '';

	let className: string = '';
	export { className as class };

	$: void onOpenChange;
</script>

{#if open}
	<section class="bg-card relative flex w-full flex-col rounded-xl border shadow-sm {className}">
		{#if backgroundImage}
			<div class="pointer-events-none absolute inset-0 z-0 overflow-hidden rounded-xl">
				<img
					src={backgroundImage}
					alt="背景"
					class="h-full w-full object-cover"
					style="opacity: 0.6; filter: contrast(1.1) brightness(0.9);"
					loading="lazy"
				/>
				<div class="from-background/85 to-background/50 absolute inset-0 bg-gradient-to-br"></div>
			</div>
		{/if}

		<header class="relative z-20 border-b {isMobile ? 'px-4 py-2.5' : 'px-6 py-3'}">
			<slot name="header">
				<div class="flex items-center justify-between gap-3">
					<h2 class="text-foreground text-base font-semibold" title={titleTooltip || undefined}>
						{title}
					</h2>
					<div class="flex shrink-0 items-center gap-1.5">
						<slot name="header-actions" />
					</div>
				</div>
			</slot>
		</header>

		<div class="relative z-10 flex flex-col">
			<slot />
		</div>
	</section>
{/if}
