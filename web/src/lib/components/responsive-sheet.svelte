<script lang="ts">
	export let open: boolean = false;
	export let onOpenChange: (open: boolean) => void = () => {};
	export let title: string;
	export let description: string = '';
	export let titleTooltip: string = '';
	export let isMobile: boolean = false;
	export let backgroundImage: string = '';

	let className: string = '';
	export { className as class };

	$: void onOpenChange;
</script>

{#if open}
	<section
		class="bg-card relative flex w-full flex-col overflow-hidden rounded-xl border shadow-sm {className}"
	>
		{#if backgroundImage}
			<div class="pointer-events-none absolute inset-0 z-0 overflow-hidden">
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

		<header class="relative z-10 border-b {isMobile ? 'px-4 py-3.5' : 'px-6 py-4'}">
			<div class="flex flex-col gap-1">
				<slot name="header">
					<h2 class="text-foreground text-base font-semibold" title={titleTooltip || undefined}>
						{title}
					</h2>
					{#if description}
						<p class="text-muted-foreground text-sm" data-glossary-ignore="true">{description}</p>
					{/if}
				</slot>
			</div>
		</header>

		<div class="relative z-10 flex flex-col">
			<slot />
		</div>
	</section>
{/if}
