<script lang="ts">
	import { onMount, onDestroy } from 'svelte';
	import { Card, CardContent } from '$lib/components/ui/card';
	import { Button } from '$lib/components/ui/button';
	import { Input } from '$lib/components/ui/input';
	import { Progress } from '$lib/components/ui/progress';
	import {
		RefreshCw,
		ListTodo,
		Download,
		Trash2,
		MessageSquareText,
		Bell,
		FileText,
		Radar,
		AlertCircle,
		Search,
		X
	} from '@lucide/svelte';
	import { setBreadcrumb } from '$lib/stores/breadcrumb';
	import { formatTimestampOrFallback } from '$lib/utils/timezone';
	import { QueueStore } from '$lib/stores/queue/queue.svelte';
	import type { QueueTaskEntry, QueueTaskStatus } from '$lib/types';

	type StatusFilter = 'all' | 'active' | 'processing' | 'pending' | 'failed' | 'completed';

	const queue = new QueueStore();
	let statusFilter: StatusFilter = 'all';
	let searchQuery = '';

	setBreadcrumb([
		{ label: '首页', href: '/' },
		{ label: '任务队列', isActive: true }
	]);

	function formatTime(timeString: string): string {
		return formatTimestampOrFallback(timeString, 'Asia/Shanghai', 'datetime', timeString || '-');
	}

	function getTaskTypeIcon(taskType: string) {
		if (taskType.startsWith('sync_')) return Radar;
		if (taskType === 'download_favorite_page' || taskType === 'merge_downloaded_media') {
			return Download;
		}
		if (taskType.includes('delete')) return Trash2;
		if (taskType === 'refresh_danmaku') return MessageSquareText;
		if (taskType === 'send_scan_notification') return Bell;
		if (taskType === 'refresh_nfo_dates' || taskType === 'backfill_video_sizes') return FileText;
		return ListTodo;
	}

	const STATUS_META: Record<QueueTaskStatus, { label: string; badgeClass: string }> = {
		processing: {
			label: '运行中',
			badgeClass: 'bg-blue-500/15 text-blue-700 dark:text-blue-300'
		},
		pending: {
			label: '等待中',
			badgeClass: 'bg-amber-500/15 text-amber-700 dark:text-amber-300'
		},
		completed: {
			label: '已完成',
			badgeClass: 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300'
		},
		failed: {
			label: '失败',
			badgeClass: 'bg-red-500/15 text-red-700 dark:text-red-300'
		},
		cancelled: {
			label: '已取消',
			badgeClass: 'bg-muted text-muted-foreground'
		}
	};

	function getStatusMeta(status: QueueTaskStatus) {
		return STATUS_META[status] ?? { label: status, badgeClass: 'bg-muted text-muted-foreground' };
	}

	function canCancel(task: QueueTaskEntry): boolean {
		return (task.status === 'pending' || task.status === 'processing') && !task.cancel_requested;
	}

	function progressPercent(task: QueueTaskEntry): number {
		if (task.progress_total <= 0) return 0;
		return Math.min(100, Math.round((task.progress_done / task.progress_total) * 100));
	}

	$: activeCount = queue.counts.processing + queue.counts.pending;
	$: filterOptions = [
		{ value: 'all' as StatusFilter, label: '全部', count: queue.tasks.length },
		{ value: 'active' as StatusFilter, label: '活跃', count: activeCount },
		{ value: 'processing' as StatusFilter, label: '运行中', count: queue.counts.processing },
		{ value: 'pending' as StatusFilter, label: '等待中', count: queue.counts.pending },
		{ value: 'failed' as StatusFilter, label: '失败', count: queue.counts.failed },
		{ value: 'completed' as StatusFilter, label: '已完成', count: queue.counts.completed }
	];

	$: normalizedQuery = searchQuery.trim().toLowerCase();
	$: visibleTasks = queue.tasks.filter((task) => {
		if (statusFilter === 'active' && task.status !== 'processing' && task.status !== 'pending') {
			return false;
		}
		if (statusFilter !== 'all' && statusFilter !== 'active' && task.status !== statusFilter) {
			return false;
		}
		if (!normalizedQuery) return true;
		return (
			task.description.toLowerCase().includes(normalizedQuery) ||
			task.task_type.toLowerCase().includes(normalizedQuery) ||
			task.task_id.toLowerCase().includes(normalizedQuery) ||
			(task.last_error ?? '').toLowerCase().includes(normalizedQuery)
		);
	});

	onMount(() => {
		queue.fetch().finally(() => {
			queue.loading = false;
		});
		queue.startStream();
	});

	onDestroy(() => {
		queue.stopStream();
	});
</script>

<svelte:head>
	<title>任务队列</title>
</svelte:head>

<div class="space-y-4">
	{#if queue.error}
		<div
			class="flex items-center gap-2 rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-2 text-xs text-red-600 dark:text-red-400"
		>
			<AlertCircle class="h-4 w-4 shrink-0" />
			<span class="flex-1">{queue.error}</span>
			<Button variant="outline" size="sm" class="h-7 px-2 text-xs" onclick={() => queue.refresh()}>
				重试
			</Button>
		</div>
	{/if}

	<Card class="gap-0 overflow-hidden py-0">
		<!-- 顶部筛选与操作工具栏 -->
		<div class="bg-muted/30 flex flex-wrap items-center justify-between gap-2 border-b px-3 py-2">
			<div class="flex flex-wrap items-center gap-2">
				<div
					class="bg-muted inline-flex flex-wrap items-center rounded-md p-0.5"
					role="radiogroup"
					aria-label="任务状态筛选"
				>
					{#each filterOptions as opt (opt.value)}
						<button
							type="button"
							role="radio"
							aria-checked={statusFilter === opt.value}
							onclick={() => (statusFilter = opt.value)}
							class="inline-flex cursor-pointer items-center gap-1 rounded px-2.5 py-1 text-xs font-medium transition-colors {statusFilter ===
							opt.value
								? 'bg-background text-foreground shadow-xs'
								: 'text-muted-foreground hover:text-foreground'}"
						>
							<span>{opt.label}</span>
							{#if opt.count > 0}
								<span
									class="rounded-full px-1.5 py-0.5 text-[10px] leading-none tabular-nums {opt.value ===
									'failed'
										? 'bg-red-500/15 text-red-600 dark:text-red-400'
										: statusFilter === opt.value
											? 'bg-primary/15 text-primary'
											: 'bg-background/60 text-muted-foreground'}"
								>
									{opt.count}
								</span>
							{/if}
						</button>
					{/each}
				</div>

				<div class="relative w-44 sm:w-56">
					<Search
						class="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2"
					/>
					<Input
						type="text"
						bind:value={searchQuery}
						placeholder="筛选任务或报错..."
						class="h-7 pr-7 pl-8 text-xs"
					/>
					{#if searchQuery}
						<button
							type="button"
							onclick={() => (searchQuery = '')}
							class="text-muted-foreground hover:text-foreground absolute top-1/2 right-2 -translate-y-1/2 cursor-pointer"
							aria-label="清空筛选"
						>
							<X class="h-3.5 w-3.5" />
						</button>
					{/if}
				</div>
			</div>

			<div class="flex items-center gap-2">
				<span class="text-muted-foreground hidden items-center gap-1.5 text-xs sm:inline-flex">
					<span
						class="h-2 w-2 rounded-full {queue.counts.processing > 0
							? 'animate-pulse bg-blue-500'
							: 'bg-emerald-500'}"
					></span>
					{queue.counts.processing > 0 ? `${queue.counts.processing} 个运行中` : '空闲'}
				</span>
				<Button
					variant="outline"
					size="sm"
					class="h-7 gap-1.5 px-2.5 text-xs"
					onclick={() => queue.refresh()}
					disabled={queue.loading}
				>
					<RefreshCw class="h-3.5 w-3.5 {queue.loading ? 'animate-spin' : ''}" />
					刷新
				</Button>
			</div>
		</div>

		<CardContent class="p-0">
			{#if queue.loading && !queue.status}
				<div class="text-muted-foreground flex h-40 items-center justify-center gap-2 text-sm">
					<RefreshCw class="h-4 w-4 animate-spin" />
					<span>加载任务队列中...</span>
				</div>
			{:else if visibleTasks.length === 0}
				<div
					class="text-muted-foreground flex h-40 flex-col items-center justify-center gap-1 text-sm"
				>
					<span>暂无匹配任务</span>
					<span class="text-xs">展示所有运行中/等待中任务及最近 50 条历史记录</span>
				</div>
			{:else}
				<div class="divide-border/50 divide-y">
					{#each visibleTasks as task (task.task_id)}
						{@const meta = getStatusMeta(task.status)}
						<div
							class="hover:bg-muted/30 flex items-start justify-between gap-3 px-4 py-2.5 transition-colors"
						>
							<div class="flex min-w-0 flex-1 items-start gap-2.5">
								<svelte:component
									this={getTaskTypeIcon(task.task_type)}
									class="text-muted-foreground mt-0.5 h-4 w-4 shrink-0"
								/>
								<div class="min-w-0 flex-1 space-y-1">
									<div class="flex flex-wrap items-center gap-2">
										<span
											class="inline-flex shrink-0 items-center rounded px-1.5 py-0.5 text-[11px] font-medium {meta.badgeClass}"
										>
											{meta.label}
										</span>
										<span class="truncate text-sm font-medium">{task.description}</span>
										{#if task.attempts > 1}
											<span class="text-muted-foreground text-xs tabular-nums">
												第 {task.attempts}{task.max_attempts > 0 ? `/${task.max_attempts}` : ''} 次尝试
											</span>
										{/if}
										{#if task.cancel_requested && task.status === 'processing'}
											<span class="text-xs text-amber-600 dark:text-amber-400">正在取消…</span>
										{/if}
									</div>

									{#if task.status === 'processing' && task.progress_total > 0}
										<div class="flex max-w-md items-center gap-2">
											<Progress value={progressPercent(task)} class="h-1.5 flex-1" />
											<span class="text-muted-foreground text-[11px] tabular-nums">
												{task.progress_done} / {task.progress_total} ({progressPercent(task)}%)
											</span>
										</div>
									{/if}

									{#if task.last_error}
										<p
											class="rounded bg-red-500/10 px-2 py-1 font-mono text-xs break-all text-red-600 dark:text-red-400"
										>
											{task.last_error}
										</p>
									{/if}

									<div
										class="text-muted-foreground flex flex-wrap items-center gap-x-2 text-[11px]"
									>
										<span class="font-mono">{task.task_type}</span>
										<span>·</span>
										<span class="font-mono" title={task.task_id}>{task.task_id}</span>
									</div>
								</div>
							</div>

							<div class="flex shrink-0 items-center gap-2">
								<span
									class="text-muted-foreground hidden text-xs tabular-nums sm:inline"
									title="创建时间: {formatTime(task.created_at)}"
								>
									{formatTime(task.updated_at || task.created_at)}
								</span>
								{#if canCancel(task)}
									<Button
										variant="outline"
										size="sm"
										class="h-7 px-2 text-xs"
										disabled={queue.isCancelling(task.task_id)}
										onclick={() => queue.cancelTask(task.task_id)}
									>
										<X class="mr-1 h-3.5 w-3.5" />
										{queue.isCancelling(task.task_id) ? '取消中' : '取消'}
									</Button>
								{/if}
							</div>
						</div>
					{/each}
				</div>
			{/if}
		</CardContent>
	</Card>
</div>
