<script lang="ts">
	import { browser, goto, page, resolve } from '$lib/router';
	import api from '$lib/api';
	import * as AlertDialog from '$lib/components/ui/alert-dialog/index.js';
	import { Badge } from '$lib/components/ui/badge/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import { setBreadcrumb } from '$lib/stores/breadcrumb';
	import { appStateStore, setVideoIds } from '$lib/stores/filter';
	import type { ApiError, VideoResponse } from '$lib/types';
	import CheckIcon from '@lucide/svelte/icons/check';
	import ChevronLeftIcon from '@lucide/svelte/icons/chevron-left';
	import ChevronRightIcon from '@lucide/svelte/icons/chevron-right';
	import CopyIcon from '@lucide/svelte/icons/copy';
	import ExternalLinkIcon from '@lucide/svelte/icons/external-link';
	import FileVideoCameraIcon from '@lucide/svelte/icons/file-video-camera';
	import FolderIcon from '@lucide/svelte/icons/folder';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import RotateCcwIcon from '@lucide/svelte/icons/rotate-ccw';
	import TrashIcon from '@lucide/svelte/icons/trash-2';
	import TriangleAlertIcon from '@lucide/svelte/icons/triangle-alert';
	import { onDestroy } from 'svelte';
	import { SvelteSet } from 'svelte/reactivity';
	import { toast } from 'svelte-sonner';
	import { get } from 'svelte/store';
	import Loading from '$lib/components/ui/Loading.svelte';

	const VIDEO_TASK_LABELS = ['封面', 'NFO', 'UP 头像', 'UP 信息', '分 P 汇总'];
	const PAGE_TASK_LABELS = ['视频', '封面', 'NFO', '弹幕', '字幕'];

	let videoData = $state<VideoResponse | null>(null);
	let loading = $state(false);
	let error = $state<string | null>(null);
	let resetDialogOpen = $state(false);
	let resetting = $state(false);
	let deleteDialogOpen = $state(false);
	let deleting = $state(false);
	let coverFailed = $state(false);
	let copiedKey = $state<string | null>(null);
	let copiedTimer: ReturnType<typeof setTimeout> | undefined;
	let refreshingVideoDanmaku = $state(false);
	const refreshingPageIds = new SvelteSet<number>();
	let videoDetailLoadToken = 0;

	const routeResourceId = $derived($page.params.id ?? '');
	const currentVideoId = $derived(videoData?.video.id ?? Number(routeResourceId));

	const navState = $derived.by(() => {
		const videoIds = $appStateStore.videoIds;
		if (!videoIds.length || !currentVideoId)
			return { prevId: null as number | null, nextId: null as number | null };
		const idx = videoIds.indexOf(currentVideoId);
		if (idx === -1) return { prevId: null, nextId: null };
		return {
			prevId: idx > 0 ? videoIds[idx - 1] : null,
			nextId: idx < videoIds.length - 1 ? videoIds[idx + 1] : null
		};
	});

	function getBilibiliUrl(video: VideoResponse['video']): string {
		if (video.bvid) {
			return `https://www.bilibili.com/video/${encodeURIComponent(video.bvid)}`;
		}
		return 'https://www.bilibili.com';
	}

	function getStatusBadge(status: number[]): {
		label: string;
		className: string;
	} {
		if (status.every((v) => v === 7)) {
			return { label: '已完成', className: 'bg-emerald-600 text-white border-transparent' };
		}
		if (status.some((v) => v >= 1 && v <= 6)) {
			return { label: '有失败', className: 'bg-destructive text-white border-transparent' };
		}
		return { label: '待处理', className: 'bg-secondary text-secondary-foreground' };
	}

	function getTaskDotClass(code: number): string {
		if (code === 7) return 'bg-emerald-500';
		if (code === 0) return 'bg-amber-400';
		return 'bg-destructive';
	}

	function getTaskStatusLabel(code: number): string {
		if (code === 7) return '已完成';
		if (code === 0) return '未开始';
		return `失败 ${code} 次`;
	}

	async function copyText(key: string, text: string, label = '已复制') {
		if (!browser || !text) return;
		try {
			await navigator.clipboard.writeText(text);
			copiedKey = key;
			if (copiedTimer) clearTimeout(copiedTimer);
			copiedTimer = setTimeout(() => {
				copiedKey = null;
			}, 1800);
			toast.success(label);
		} catch {
			toast.error('复制失败');
		}
	}

	async function loadVideoDetail(id: string) {
		if (!id) return;
		const token = ++videoDetailLoadToken;
		loading = true;
		error = null;
		coverFailed = false;
		try {
			const result = await api.getVideo(id);
			if (token !== videoDetailLoadToken) return;
			videoData = result.data;
			setBreadcrumb([
				{ label: '视频管理', href: resolve('/videos') },
				{ label: result.data.video.name || `视频 #${id}` }
			]);
		} catch (err) {
			if (token !== videoDetailLoadToken) return;
			error = (err as ApiError).message || '加载视频详情失败';
			videoData = null;
		} finally {
			if (token === videoDetailLoadToken) {
				loading = false;
			}
		}
	}

	async function handleResetVideo(force: boolean) {
		if (!videoData) return;
		resetting = true;
		try {
			const result = await api.resetVideo(videoData.video.id, force);
			if (result.data.resetted) {
				toast.success('已重置下载状态');
				resetDialogOpen = false;
				await loadVideoDetail(routeResourceId);
			} else {
				toast.info('无需重置', { description: '当前没有需要重置的任务' });
			}
		} catch (err) {
			toast.error('重置失败', { description: (err as ApiError).message });
		} finally {
			resetting = false;
		}
	}

	async function handleDeleteVideo() {
		if (!videoData) return;
		deleting = true;
		try {
			const result = await api.deleteVideo(videoData.video.id);
			if (result.data.success) {
				toast.success('视频已删除', { description: result.data.message });
				deleteDialogOpen = false;
				const state = get(appStateStore);
				if (state.videoIds.length > 0) {
					const remaining = state.videoIds.filter((id) => id !== videoData?.video.id);
					setVideoIds(remaining);
				}
				goto(resolve('/videos'));
			} else {
				toast.error('删除失败', { description: result.data.message });
			}
		} catch (err) {
			toast.error('删除失败', { description: (err as ApiError).message });
		} finally {
			deleting = false;
		}
	}

	async function handleRefreshVideoDanmaku() {
		if (!videoData) return;
		refreshingVideoDanmaku = true;
		try {
			const result = await api.refreshVideoDanmaku(videoData.video.id);
			toast.success(result.data.message || '已加入弹幕刷新队列');
			await loadVideoDetail(routeResourceId);
		} catch (err) {
			toast.error('刷新弹幕失败', { description: (err as ApiError).message });
		} finally {
			refreshingVideoDanmaku = false;
		}
	}

	async function handleRefreshPageDanmaku(pageId: number) {
		refreshingPageIds.add(pageId);
		try {
			const result = await api.refreshPageDanmaku(pageId);
			toast.success(result.data.message || '已加入弹幕刷新队列');
			await loadVideoDetail(routeResourceId);
		} catch (err) {
			toast.error('刷新弹幕失败', { description: (err as ApiError).message });
		} finally {
			refreshingPageIds.delete(pageId);
		}
	}

	function navigateAdjacent(targetId: number | null) {
		if (!targetId) return;
		goto(resolve(`/video/${targetId}`));
	}

	$effect(() => {
		if (routeResourceId) {
			void loadVideoDetail(routeResourceId);
		}
	});

	onDestroy(() => {
		if (copiedTimer) clearTimeout(copiedTimer);
	});
</script>

<div class="mx-auto max-w-5xl space-y-4">
	{#if loading && !videoData}
		<div class="flex justify-center py-16">
			<Loading />
		</div>
	{:else if error}
		<div class="bg-card rounded-xl border p-8 text-center">
			<p class="text-destructive text-sm">{error}</p>
			<Button variant="outline" size="sm" class="mt-4" onclick={() => goto(resolve('/videos'))}>
				返回视频列表
			</Button>
		</div>
	{:else if videoData}
		{@const video = videoData.video}
		{@const videoBadge = getStatusBadge(video.download_status)}

		<!-- 顶部操作栏 -->
		<div class="flex items-center justify-between gap-2">
			<div class="flex items-center gap-1.5">
				<Button
					variant="outline"
					size="icon"
					class="h-8 w-8 cursor-pointer"
					title="上一个视频"
					aria-label="上一个视频"
					disabled={!navState.prevId}
					onclick={() => navigateAdjacent(navState.prevId)}
				>
					<ChevronLeftIcon class="h-4 w-4" />
				</Button>
				<Button
					variant="outline"
					size="icon"
					class="h-8 w-8 cursor-pointer"
					title="下一个视频"
					aria-label="下一个视频"
					disabled={!navState.nextId}
					onclick={() => navigateAdjacent(navState.nextId)}
				>
					<ChevronRightIcon class="h-4 w-4" />
				</Button>
			</div>

			<div class="flex items-center gap-1.5">
				<Button
					variant="outline"
					size="icon"
					class="h-8 w-8 cursor-pointer"
					title="在 B 站打开"
					aria-label="在 B 站打开"
					href={getBilibiliUrl(video)}
					target="_blank"
					rel="noopener noreferrer"
				>
					<ExternalLinkIcon class="h-4 w-4" />
				</Button>
				<Button
					variant="outline"
					size="icon"
					class="h-8 w-8 cursor-pointer"
					title="刷新弹幕"
					aria-label="刷新弹幕"
					disabled={refreshingVideoDanmaku}
					onclick={handleRefreshVideoDanmaku}
				>
					<RefreshCwIcon class="h-4 w-4 {refreshingVideoDanmaku ? 'animate-spin' : ''}" />
				</Button>
				<Button
					variant="outline"
					size="icon"
					class="h-8 w-8 cursor-pointer"
					title="重新下载 / 重置状态"
					aria-label="重新下载"
					onclick={() => (resetDialogOpen = true)}
				>
					<RotateCcwIcon class="h-4 w-4" />
				</Button>
				<Button
					variant="outline"
					size="icon"
					class="text-destructive hover:border-destructive/50 hover:bg-destructive/10 hover:text-destructive h-8 w-8 cursor-pointer"
					title="删除视频"
					aria-label="删除视频"
					onclick={() => (deleteDialogOpen = true)}
				>
					<TrashIcon class="h-4 w-4" />
				</Button>
			</div>
		</div>

		<!-- 主体双栏布局：左侧封面与元信息 + 右侧分 P 列表 -->
		<div class="grid grid-cols-1 items-start gap-4 lg:grid-cols-12">
			<!-- 左栏：封面 + 视频信息 + 任务状态 -->
			<section class="bg-card overflow-hidden rounded-xl border shadow-sm lg:col-span-5">
				<!-- 16:9 封面 -->
				<div class="bg-muted relative aspect-video w-full overflow-hidden">
					{#if !coverFailed}
						<img
							src={`/api/videos/${video.id}/cover`}
							alt={video.name}
							class="h-full w-full object-cover"
							onerror={() => (coverFailed = true)}
						/>
					{:else}
						<div class="text-muted-foreground flex h-full w-full items-center justify-center">
							<FileVideoCameraIcon class="h-10 w-10 opacity-40" />
						</div>
					{/if}
					<Badge
						class="absolute top-2.5 right-2.5 h-5 px-2 text-[11px] shadow-sm {videoBadge.className}"
					>
						{videoBadge.label}
					</Badge>
				</div>

				<div class="space-y-4 p-4">
					<!-- 标题与警告 -->
					<div class="space-y-1.5">
						<h1 class="text-base leading-snug font-semibold">{video.name}</h1>
						{#if video.bangumi_title}
							<p class="text-muted-foreground text-xs">{video.bangumi_title}</p>
						{/if}
					</div>

					{#if video.skip_reason}
						<div
							class="flex items-start gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300"
						>
							<TriangleAlertIcon class="mt-0.5 h-3.5 w-3.5 shrink-0" />
							<span>未下载原因：{video.skip_reason}</span>
						</div>
					{/if}

					<!-- 结构化元信息网格 -->
					<div class="bg-muted/20 grid grid-cols-2 gap-x-3 gap-y-2.5 rounded-lg border p-3 text-xs">
						<div class="min-w-0">
							<div class="text-muted-foreground text-[11px]">UP 主</div>
							<div class="mt-0.5 truncate font-medium" title={video.upper_name}>
								{video.upper_name || '-'}
							</div>
						</div>
						<div class="min-w-0">
							<div class="text-muted-foreground text-[11px]">BV 号</div>
							<div class="mt-0.5 flex items-center gap-1">
								<span class="truncate font-mono font-medium">{video.bvid || '-'}</span>
								{#if video.bvid}
									<button
										type="button"
										class="text-muted-foreground hover:text-foreground shrink-0 cursor-pointer p-0.5"
										title="复制 BV 号"
										onclick={() => copyText('bvid', video.bvid, '已复制 BV 号')}
									>
										{#if copiedKey === 'bvid'}
											<CheckIcon class="h-3 w-3 text-emerald-500" />
										{:else}
											<CopyIcon class="h-3 w-3" />
										{/if}
									</button>
								{/if}
							</div>
						</div>
						<div class="min-w-0">
							<div class="text-muted-foreground text-[11px]">所属来源</div>
							<div class="mt-0.5 truncate font-medium">
								{videoData.source ? videoData.source.source_name : '-'}
							</div>
						</div>
						<div class="min-w-0">
							<div class="text-muted-foreground text-[11px]">分 P 数量</div>
							<div class="mt-0.5 font-medium tabular-nums">{videoData.pages.length} 个</div>
						</div>
					</div>

					<!-- 本地目录 -->
					{#if video.path}
						<div class="space-y-1">
							<div class="text-muted-foreground text-[11px]">本地目录</div>
							<div
								class="bg-muted/30 flex items-center justify-between gap-2 rounded-lg border px-2.5 py-1.5"
							>
								<div class="flex min-w-0 items-center gap-1.5 text-xs">
									<FolderIcon class="text-muted-foreground h-3.5 w-3.5 shrink-0" />
									<code class="truncate font-mono" title={video.path}>{video.path}</code>
								</div>
								<Button
									variant="ghost"
									size="icon"
									class="h-6 w-6 shrink-0 cursor-pointer"
									title="复制目录路径"
									aria-label="复制目录路径"
									onclick={() => copyText('video-dir', video.path, '已复制目录路径')}
								>
									{#if copiedKey === 'video-dir'}
										<CheckIcon class="h-3.5 w-3.5 text-emerald-500" />
									{:else}
										<CopyIcon class="h-3.5 w-3.5" />
									{/if}
								</Button>
							</div>
						</div>
					{/if}

					<!-- 视频级任务状态 -->
					<div class="space-y-1.5 border-t pt-3">
						<div class="text-muted-foreground text-[11px]">视频任务状态</div>
						<div class="flex flex-wrap gap-1.5">
							{#each video.download_status as code, idx (idx)}
								<span
									class="bg-muted/30 inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-[11px]"
									title="{VIDEO_TASK_LABELS[idx] ?? `任务 ${idx + 1}`}：{getTaskStatusLabel(code)}"
								>
									<span class="h-1.5 w-1.5 rounded-full {getTaskDotClass(code)}"></span>
									<span>{VIDEO_TASK_LABELS[idx] ?? `任务 ${idx + 1}`}</span>
								</span>
							{/each}
						</div>
					</div>
				</div>
			</section>

			<!-- 右栏：分 P 列表 -->
			<section class="bg-card rounded-xl border shadow-sm lg:col-span-7">
				<div class="flex items-center justify-between border-b px-4 py-3">
					<h2 class="text-sm font-semibold">分 P 列表（{videoData.pages.length}）</h2>
					{#if videoData.source}
						<div class="flex flex-wrap items-center gap-1.5">
							{#if videoData.source.audio_only}
								<Badge variant="secondary" class="h-5 px-1.5 text-[11px]">仅音频</Badge>
							{/if}
							{#if videoData.source.flat_folder}
								<Badge variant="outline" class="h-5 px-1.5 text-[11px]">平铺目录</Badge>
							{/if}
						</div>
					{/if}
				</div>

				<div class="divide-y">
					{#each videoData.pages as item (item.id)}
						{@const pageBadge = getStatusBadge(item.download_status)}
						{@const isRefreshing = refreshingPageIds.has(item.id)}
						<div class="space-y-2.5 px-4 py-3.5">
							<div class="flex items-start justify-between gap-2">
								<div class="min-w-0 flex-1 space-y-1">
									<div class="flex flex-wrap items-center gap-2">
										<span
											class="bg-muted text-muted-foreground rounded px-1.5 py-0.5 font-mono text-[11px] font-medium"
										>
											P{item.pid}
										</span>
										<span class="truncate text-sm font-medium" title={item.name}>
											{item.name}
										</span>
										<Badge class="h-5 px-1.5 text-[11px] {pageBadge.className}">
											{pageBadge.label}
										</Badge>
										{#if item.danmaku_last_write_count > 0}
											<Badge
												variant="outline"
												class="h-5 px-1.5 text-[11px] font-normal tabular-nums"
												title={item.danmaku_last_synced_at
													? `最近同步：${item.danmaku_last_synced_at}`
													: undefined}
											>
												弹幕 {item.danmaku_last_write_count} 条
											</Badge>
										{/if}
									</div>

									{#if item.path}
										<div class="text-muted-foreground flex items-center gap-1.5 text-xs">
											<code class="truncate font-mono" title={item.path}>{item.path}</code>
											<button
												type="button"
												class="hover:text-foreground shrink-0 cursor-pointer p-0.5"
												title="复制文件路径"
												onclick={() => copyText(`page-${item.id}`, item.path ?? '', '已复制路径')}
											>
												{#if copiedKey === `page-${item.id}`}
													<CheckIcon class="h-3 w-3 text-emerald-500" />
												{:else}
													<CopyIcon class="h-3 w-3" />
												{/if}
											</button>
										</div>
									{/if}
								</div>

								<Button
									variant="ghost"
									size="icon"
									class="h-7 w-7 shrink-0 cursor-pointer"
									title="刷新该分 P 弹幕"
									aria-label="刷新该分 P 弹幕"
									disabled={isRefreshing || !item.path}
									onclick={() => handleRefreshPageDanmaku(item.id)}
								>
									<RefreshCwIcon class="h-3.5 w-3.5 {isRefreshing ? 'animate-spin' : ''}" />
								</Button>
							</div>

							<!-- 分 P 级 5 项任务状态 -->
							<div class="flex flex-wrap gap-1.5">
								{#each item.download_status as code, idx (idx)}
									<span
										class="bg-muted/25 text-muted-foreground inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-[11px]"
										title="{PAGE_TASK_LABELS[idx] ?? `任务 ${idx + 1}`}：{getTaskStatusLabel(code)}"
									>
										<span class="h-1.5 w-1.5 rounded-full {getTaskDotClass(code)}"></span>
										<span>{PAGE_TASK_LABELS[idx] ?? `任务 ${idx + 1}`}</span>
									</span>
								{/each}
							</div>
						</div>
					{/each}
				</div>
			</section>
		</div>

		<!-- 重置确认对话框 -->
		<AlertDialog.Root bind:open={resetDialogOpen}>
			<AlertDialog.Content>
				<AlertDialog.Header>
					<AlertDialog.Title>重新下载 / 重置状态</AlertDialog.Title>
					<AlertDialog.Description>
						选择重置「{video.name}」的方式：仅重试失败项，或强制重置全部任务重新下载。
					</AlertDialog.Description>
				</AlertDialog.Header>
				<AlertDialog.Footer class="flex flex-wrap justify-end gap-2">
					<AlertDialog.Cancel disabled={resetting}>取消</AlertDialog.Cancel>
					<Button variant="outline" disabled={resetting} onclick={() => handleResetVideo(false)}>
						仅重置失败项
					</Button>
					<Button variant="destructive" disabled={resetting} onclick={() => handleResetVideo(true)}>
						强制全部重下
					</Button>
				</AlertDialog.Footer>
			</AlertDialog.Content>
		</AlertDialog.Root>

		<!-- 删除确认对话框 -->
		<AlertDialog.Root bind:open={deleteDialogOpen}>
			<AlertDialog.Content>
				<AlertDialog.Header>
					<AlertDialog.Title>删除视频</AlertDialog.Title>
					<AlertDialog.Description>
						确定要删除「{video.name}」吗？这将软删除记录并清理对应的本地下载文件。
					</AlertDialog.Description>
				</AlertDialog.Header>
				<AlertDialog.Footer>
					<AlertDialog.Cancel disabled={deleting}>取消</AlertDialog.Cancel>
					<AlertDialog.Action
						class="bg-destructive text-destructive-foreground hover:bg-destructive/90"
						disabled={deleting}
						onclick={handleDeleteVideo}
					>
						{deleting ? '删除中...' : '确认删除'}
					</AlertDialog.Action>
				</AlertDialog.Footer>
			</AlertDialog.Content>
		</AlertDialog.Root>
	{/if}
</div>
