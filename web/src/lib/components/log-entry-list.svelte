<script lang="ts">
	type LogLevel = 'info' | 'warn' | 'error' | 'debug';

	interface LogEntry {
		timestamp: string;
		level: LogLevel;
		message: string;
		target?: string;
	}

	export let logs: LogEntry[] = [];
	export let isLoading = false;
	export let isMobile = false;
	export let container: HTMLDivElement | null = null;
	export let formatTimestamp: (timestamp: string) => string = () => '';
	export let onMouseEnter: () => void = () => {};
	export let onMouseLeave: () => void = () => {};

	const levelBadgeClasses: Record<LogLevel, string> = {
		info: 'bg-blue-500/15 text-blue-700 dark:text-blue-300',
		warn: 'bg-amber-500/15 text-amber-700 dark:text-amber-300',
		error: 'bg-red-500/15 text-red-700 dark:text-red-300',
		debug: 'bg-muted text-muted-foreground'
	};

	function shortTarget(target?: string): string {
		if (!target) return '';
		const trimmed = target.replace(/^biligo\/internal\//, '').replace(/^biligo\//, '');
		const parts = trimmed.split('/');
		return parts[parts.length - 1] || trimmed;
	}
</script>

<div
	bind:this={container}
	class="h-[calc(100vh-14rem)] min-h-[420px] overflow-auto font-mono text-xs"
	role="log"
	aria-label="系统日志列表"
	aria-live="off"
	onmouseenter={onMouseEnter}
	onmouseleave={onMouseLeave}
>
	{#if logs.length === 0}
		<div class="text-muted-foreground flex h-40 items-center justify-center font-sans text-sm">
			{isLoading ? '加载中...' : '暂无日志'}
		</div>
	{:else}
		<div class="divide-border/50 divide-y">
			{#each logs as log, index (index)}
				<div
					class="hover:bg-muted/40 px-3 py-1.5 transition-colors {isMobile
						? 'space-y-1'
						: 'flex items-baseline gap-2.5'}"
				>
					<div class="flex shrink-0 items-center gap-2">
						<span class="text-muted-foreground text-[11px] tabular-nums">
							{formatTimestamp(log.timestamp)}
						</span>
						<span
							class="inline-flex w-12 shrink-0 justify-center rounded px-1.5 py-0.5 text-[10px] font-semibold tracking-wide {levelBadgeClasses[
								log.level
							]}"
						>
							{log.level.toUpperCase()}
						</span>
					</div>
					<div class="text-foreground min-w-0 flex-1 leading-relaxed break-all">
						{log.message}
					</div>
					{#if log.target}
						<span
							class="text-muted-foreground/70 hidden max-w-[200px] shrink-0 truncate text-[11px] lg:inline"
							title={log.target}
						>
							{shortTarget(log.target)}
						</span>
					{/if}
				</div>
			{/each}
		</div>
	{/if}
</div>
