<script lang="ts">
	import { Badge } from '$lib/components/ui/badge/index.js';
	import { Card } from '$lib/components/ui/card/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import * as AlertDialog from '$lib/components/ui/alert-dialog/index.js';
	import type { ApiError, VideoInfo } from '$lib/types';
	import RotateCcwIcon from '@lucide/svelte/icons/rotate-ccw';
	import UserIcon from '@lucide/svelte/icons/user';
	import { resolve, type Pathname } from '$lib/router';
	import api from '$lib/api';
	import * as Tooltip from '$lib/components/ui/tooltip/index.js';
	import { toast } from 'svelte-sonner';

	type VideoMetaBadge = {
		label: string;
		value: string;
		title?: string;
	};

	export let video: VideoInfo;
	export let showActions: boolean = true; // 控制是否显示操作按钮
	export let mode: 'default' | 'detail' | 'page' = 'default'; // 卡片模式
	export let customTitle: string = ''; // 自定义标题
	export let customSubtitle: string | null = null; // 自定义副标题，传空字符串可显式隐藏
	export let customMetaBadges: VideoMetaBadge[] = []; // 卡片内附加标签
	export let taskNames: string[] = []; // 自定义任务名称
	export let showProgress: boolean = true; // 是否显示进度信息
	export let progressHeight: string = 'h-2'; // 进度条高度
	export let gap: string = 'gap-1'; // 进度条间距
	export let onReset: ((force: boolean) => Promise<void>) | null = null; // 自定义重置函数
	export let resetDialogOpen = false; // 导出对话框状态，让父组件可以控制
	export let resetting = false;
	export let selectionMode: boolean = false; // 是否为选择模式
	export let selected: boolean = false; // 是否被选中
	export let onSelectionChange: ((videoId: number, selected: boolean) => void) | null = null; // 选择状态变化回调
	export let resourceId: string | number | null = null; // 视频资源 ID

	export let detailHref: string = ''; // 详情页地址；不传时沿用 B 站地址
	let coverFailed = false;
	let lastVideoId: number | null = null;

	$: if (lastVideoId !== video.id) {
		lastVideoId = video.id;
		coverFailed = false;
	}

	function shouldIgnoreSelectionToggle(target: EventTarget | null): boolean {
		if (!target || !(target instanceof HTMLElement)) return false;
		return Boolean(target.closest('button, a, input, textarea, select, label'));
	}

	function handleCardClick(event: MouseEvent) {
		if (!selectionMode || !onSelectionChange) return;
		if (shouldIgnoreSelectionToggle(event.target)) return;
		onSelectionChange(video.id, !selected);
	}

	function handleCardKeydown(event: KeyboardEvent) {
		if (!selectionMode || !onSelectionChange) return;
		if (shouldIgnoreSelectionToggle(event.target)) return;
		if (event.key !== 'Enter' && event.key !== ' ' && event.key !== 'Spacebar') return;
		event.preventDefault();
		onSelectionChange(video.id, !selected);
	}

	function getStatusText(status: number): string {
		if (status === 7) {
			return '已完成';
		} else if (status === 0) {
			return '未开始';
		} else {
			return `失败${status}次`;
		}
	}

	function getSegmentColor(status: number): string {
		if (status === 7) {
			return 'bg-green-500'; // 绿色 - 成功
		} else if (status === 0) {
			return 'bg-yellow-500'; // 黄色 - 未开始
		} else {
			return 'bg-red-500'; // 红色 - 失败
		}
	}

	function getOverallStatus(downloadStatus: number[]): {
		text: string;
		badgeClass: string;
		description: string;
	} {
		if (video.valid === false) {
			return {
				text: '无效',
				badgeClass: 'bg-zinc-600/85 text-white border-transparent',
				description: 'B站已返回视频失效状态，已下载的本地文件和封面会继续保留显示。'
			};
		}

		const completed = downloadStatus.filter((status) => status === 7).length;
		const total = downloadStatus.length;
		const failed = downloadStatus.filter((status) => status !== 7 && status !== 0).length;

		if (completed === total) {
			return {
				text: '已完成',
				badgeClass: 'bg-emerald-600/90 text-white border-transparent',
				description: '所有下载任务已完成。'
			};
		} else if (failed > 0) {
			return {
				text: '有失败',
				badgeClass: 'bg-destructive/90 text-white border-transparent',
				description: '有下载任务失败，可进入详情页查看或重置。'
			};
		} else {
			return {
				text: '进行中',
				badgeClass: 'bg-primary/90 text-primary-foreground border-transparent',
				description: '仍有下载任务未完成。'
			};
		}
	}

	function getTaskName(index: number): string {
		if (taskNames.length > 0) {
			return taskNames[index] || `任务${index + 1}`;
		}
		// 根据视频类型返回不同的任务名称
		const isBangumi = video.bangumi_title !== undefined;

		if (isBangumi) {
			const bangumiTaskNames = [
				'视频封面',
				'tvshow.nfo / season.nfo',
				'UP主头像',
				'UP主信息',
				'分P下载'
			];
			return bangumiTaskNames[index] || `任务${index + 1}`;
		} else {
			// 普通视频任务名称：VideoStatus[2] 对应 UP主头像下载
			const defaultTaskNames = ['视频封面', '视频信息', 'UP主头像', 'UP主信息', '分P下载'];
			return defaultTaskNames[index] || `任务${index + 1}`;
		}
	}

	$: overallStatus = getOverallStatus(video.download_status);
	$: completed = video.download_status.filter((status) => status === 7).length;
	$: total = video.download_status.length;

	async function handleReset(force: boolean = false) {
		resetting = true;
		try {
			if (onReset) {
				await onReset(force);
			} else {
				const response = await api.resetVideo(resourceId ?? video.id, force);
				// 根据返回结果显示不同的提示
				if (response.data.resetted) {
					toast.success('重置成功', {
						description: `已重置 ${response.data.pages.length} 个分P${force ? ' (强制重置)' : ''}`
					});
				} else {
					if (force) {
						toast.info('无任务可重置', {
							description: '该视频暂无任何任务'
						});
					} else {
						toast.info('重置无效', {
							description: '所有任务均成功，无需重置。如需重新下载，请使用强制重置。'
						});
					}
				}
				// 稍后刷新页面
				setTimeout(() => {
					window.location.reload();
				}, 1000);
			}
		} catch (error) {
			console.error('重置失败:', error);
			toast.error('重置失败', {
				description: (error as ApiError).message
			});
		} finally {
			resetting = false;
			resetDialogOpen = false;
		}
	}

	$: resolvedDetailHref = detailHref
		? resolve(detailHref as Pathname)
		: resolve(`/video/${video.id}`);
	$: shouldShowProgress = showProgress && completed < total;

	function handleSelectionChange(event: Event) {
		if (onSelectionChange) {
			const checkbox = event.target as HTMLInputElement;
			onSelectionChange(video.id, checkbox.checked);
		}
	}

	// 根据模式确定显示的标题和副标题
	$: displayTitle = customTitle || getEnhancedVideoTitle(video);
	$: displaySubtitle = customSubtitle ?? video.upper_name;
	$: showUserIcon = mode === 'default';
	$: cardClasses =
		mode === 'default'
			? `group flex h-full min-w-0 flex-col gap-0 py-0 transition-all hover:shadow-md hover:border-primary/30 ${selectionMode ? 'cursor-pointer' : ''} ${selected ? 'ring-2 ring-primary' : ''}`
			: `gap-0 py-0 transition-all hover:shadow-md ${selectionMode ? 'cursor-pointer' : ''} ${selected ? 'ring-2 ring-primary' : ''}`;

	// 从路径中提取番剧名称的通用函数
	function extractBangumiName(path: string): string {
		if (!path) return '';
		const pathParts = path.split(/[/\\]/);
		// 查找最后一个非空的路径部分作为番剧名称
		for (let i = pathParts.length - 1; i >= 0; i--) {
			const part = pathParts[i].trim();
			if (part && part !== '.' && part !== '..') {
				return part;
			}
		}
		return '';
	}

	// 简化的番剧检测逻辑 - 直接使用category字段
	function isBangumiVideo(video: VideoInfo): boolean {
		return video.category === 1;
	}

	// 获取番剧名称用于显示
	function getBangumiName(video: VideoInfo): string {
		if (isBangumiVideo(video)) {
			// 优先使用API获取的真实番剧标题
			if (video.bangumi_title) {
				return video.bangumi_title;
			}
			// 回退到从路径提取
			return extractBangumiName(video.path);
		}
		return '';
	}

	// 获取集数信息用于显示 - 统一处理
	function getEpisodeInfo(video: VideoInfo): string {
		const originalName = video.name.trim();

		// 如果是番剧，尝试美化集数显示
		if (isBangumiVideo(video)) {
			// 如果是纯数字，加上"第X集"
			if (/^\d+$/.test(originalName)) {
				return `第${originalName}集`;
			}
			// 如果已经有"第X话"格式，保持原样
			if (/^第\d+[话集]/.test(originalName)) {
				return originalName;
			}
			// 其他情况直接返回原名
			return originalName;
		}

		return originalName;
	}

	// 统一的视频标题显示逻辑
	function getEnhancedVideoTitle(video: VideoInfo): string {
		// 如果检测到番剧，统一使用两行显示的第二行内容
		if (isBangumiVideo(video)) {
			return getEpisodeInfo(video);
		}

		// 非番剧直接返回原标题
		return video.name.trim();
	}

	// 获取代理后的图片URL
	function getProxiedImageUrl(originalUrl: string): string {
		if (!originalUrl) return '';
		// 使用后端代理端点
		return `/api/proxy/image?url=${encodeURIComponent(originalUrl)}`;
	}

	function getLocalCoverUrl(videoId: number): string {
		return `/api/videos/${resourceId ?? videoId}/cover`;
	}

	function getInitialCoverUrl(video: VideoInfo): string {
		if (video.valid === false) {
			return getLocalCoverUrl(video.id);
		}
		return video.cover ? getProxiedImageUrl(video.cover) : getLocalCoverUrl(video.id);
	}

	function handleCoverImageError(event: Event) {
		const target = event.currentTarget as HTMLImageElement;
		if (video.valid !== false && video.cover && target.dataset.coverFallback !== 'local') {
			target.dataset.coverFallback = 'local';
			target.src = getLocalCoverUrl(video.id);
			return;
		}

		coverFailed = true;
	}
</script>

<Card
	class="{cardClasses} relative overflow-hidden"
	role={selectionMode ? 'button' : undefined}
	tabindex={selectionMode ? 0 : undefined}
	aria-pressed={selectionMode ? selected : undefined}
	onclick={handleCardClick}
	onkeydown={handleCardKeydown}
>
	<!-- 16:9 清晰封面图（点击直达详情） -->
	{#if mode === 'default' && !coverFailed}
		<div class="bg-muted relative overflow-hidden">
			{#if selectionMode}
				<img
					src={getInitialCoverUrl(video)}
					alt={displayTitle}
					class="aspect-video w-full object-cover transition-transform duration-200 group-hover:scale-[1.03]"
					loading="lazy"
					on:error={handleCoverImageError}
				/>
			{:else}
				<a href={resolvedDetailHref} class="block overflow-hidden">
					<img
						src={getInitialCoverUrl(video)}
						alt={displayTitle}
						class="aspect-video w-full object-cover transition-transform duration-200 group-hover:scale-[1.03]"
						loading="lazy"
						on:error={handleCoverImageError}
					/>
				</a>
			{/if}

			<!-- 左上角：多选框 / 充电 / 跳过标记 -->
			{#if selectionMode || video.is_charge_video || video.skip_reason}
				<div
					class="absolute top-2 left-2 z-20 flex max-w-[calc(100%-80px)] flex-wrap items-center gap-1.5"
				>
					{#if selectionMode}
						<input
							type="checkbox"
							checked={selected}
							on:change={handleSelectionChange}
							on:click|stopPropagation
							class="h-4.5 w-4.5 rounded border-2 border-white bg-white/85 shadow focus:ring-2 focus:ring-offset-0"
						/>
					{/if}
					{#if video.is_charge_video}
						<Badge
							class="h-5 bg-amber-500/95 px-1.5 text-[11px] text-white shadow-sm hover:bg-amber-500"
							title="充电专属视频，播放前需先为 UP 主充电"
						>
							充电
						</Badge>
					{/if}
					{#if video.skip_reason}
						<Badge
							class="h-5 border border-amber-400/60 bg-amber-100/95 px-1.5 text-[11px] text-amber-950 shadow-sm"
							title={video.skip_reason}
						>
							已跳过
						</Badge>
					{/if}
				</div>
			{/if}

			<!-- 右上角：语义化状态徽章 -->
			<div class="absolute top-2 right-2 z-20">
				<Tooltip.Root>
					<Tooltip.Trigger>
						<Badge
							class="h-5 cursor-help px-1.5 text-[11px] shadow-sm backdrop-blur-xs {overallStatus.badgeClass}"
							title={overallStatus.description}
						>
							{overallStatus.text}
						</Badge>
					</Tooltip.Trigger>
					<Tooltip.Content>
						<p>{overallStatus.description}</p>
					</Tooltip.Content>
				</Tooltip.Root>
			</div>
		</div>
	{/if}

	<!-- 卡片正文区 -->
	<div class="flex min-w-0 flex-1 flex-col justify-between gap-2.5 p-3">
		<div class="space-y-1.5">
			<div class="flex min-w-0 items-start justify-between gap-2">
				{#if selectionMode && (coverFailed || mode !== 'default')}
					<input
						type="checkbox"
						checked={selected}
						on:change={handleSelectionChange}
						on:click|stopPropagation
						class="mt-0.5 h-4 w-4 shrink-0 rounded"
					/>
				{/if}

				<div class="min-w-0 flex-1" title={displayTitle}>
					{#if mode === 'default' && !selectionMode}
						<a href={resolvedDetailHref} class="block">
							{#if getBangumiName(video)}
								<div
									class="text-foreground group-hover:text-primary line-clamp-1 text-sm leading-snug font-medium transition-colors"
								>
									{getBangumiName(video)}
								</div>
								<div class="text-muted-foreground mt-0.5 line-clamp-1 text-xs">
									{getEpisodeInfo(video)}
								</div>
							{:else}
								<div
									class="text-foreground group-hover:text-primary line-clamp-2 text-sm leading-snug font-medium transition-colors"
								>
									{displayTitle}
								</div>
							{/if}
						</a>
					{:else if getBangumiName(video)}
						<div class="text-foreground line-clamp-1 text-sm leading-snug font-medium">
							{getBangumiName(video)}
						</div>
						<div class="text-muted-foreground mt-0.5 line-clamp-1 text-xs">
							{getEpisodeInfo(video)}
						</div>
					{:else}
						<div class="text-foreground line-clamp-2 text-sm leading-snug font-medium">
							{displayTitle}
						</div>
					{/if}
				</div>

				{#if coverFailed || mode !== 'default'}
					<Badge class="h-5 shrink-0 px-1.5 text-[11px] {overallStatus.badgeClass}">
						{overallStatus.text}
					</Badge>
				{/if}
			</div>

			{#if customMetaBadges.length > 0}
				<div class="flex flex-wrap gap-1.5">
					{#each customMetaBadges as badge (`${badge.label}-${badge.value}`)}
						<div
							class="bg-muted/70 flex max-w-full min-w-0 items-center gap-1 rounded-md border px-2 py-0.5 text-[11px]"
							title={badge.title ?? `${badge.label}：${badge.value}`}
						>
							<span class="text-muted-foreground shrink-0">{badge.label}</span>
							<span class="text-foreground min-w-0 truncate font-medium">{badge.value}</span>
						</div>
					{/each}
				</div>
			{/if}
		</div>

		<div class="space-y-2">
			<!-- 仅在未完成 / 有失败时展示分项进度条 -->
			{#if shouldShowProgress}
				<div class="space-y-1">
					<div class="text-muted-foreground flex justify-between text-[11px] tabular-nums">
						<span>下载进度</span>
						<span>{completed}/{total}</span>
					</div>
					<div class="flex w-full {gap}">
						{#each video.download_status as status, index (index)}
							<Tooltip.Root>
								<Tooltip.Trigger class="flex-1">
									<div
										class="{progressHeight} w-full cursor-help rounded-full transition-all {getSegmentColor(
											status
										)}"
									></div>
								</Tooltip.Trigger>
								<Tooltip.Content>
									<p>{getTaskName(index)}: {getStatusText(status)}</p>
								</Tooltip.Content>
							</Tooltip.Root>
						{/each}
					</div>
				</div>
			{/if}

			<!-- 底栏：UP 主 + 重置图标按钮 -->
			<div class="flex items-center justify-between gap-2">
				{#if displaySubtitle}
					<div class="text-muted-foreground flex min-w-0 items-center gap-1 text-xs">
						{#if showUserIcon}
							<UserIcon class="h-3 w-3 shrink-0 opacity-75" />
						{/if}
						<span class="min-w-0 truncate" title={displaySubtitle}>
							{displaySubtitle}
						</span>
					</div>
				{:else}
					<span></span>
				{/if}

				{#if showActions && (mode === 'default' || mode === 'detail')}
					<Button
						size="icon"
						variant="ghost"
						class="text-muted-foreground hover:text-foreground h-7 w-7 shrink-0 cursor-pointer"
						onclick={() => (resetDialogOpen = true)}
						title="重置下载状态"
						aria-label="重置下载状态"
					>
						<RotateCcwIcon class="h-3.5 w-3.5" />
					</Button>
				{/if}
			</div>
		</div>
	</div>
</Card>

<!-- 重置确认对话框 -->
<AlertDialog.Root bind:open={resetDialogOpen}>
	<AlertDialog.Content>
		<AlertDialog.Header>
			<AlertDialog.Title>确认重置</AlertDialog.Title>
			<AlertDialog.Description>
				<p class="mb-2">
					确定要重置视频 "{displayTitle}" 的下载状态吗？
				</p>
				<p class="text-muted-foreground text-sm">
					• <strong>重置失败</strong>：仅重置失败的任务<br />
					• <strong>强制重置</strong>：重置所有任务，重新下载
				</p>
			</AlertDialog.Description>
		</AlertDialog.Header>
		<AlertDialog.Footer>
			<AlertDialog.Cancel>取消</AlertDialog.Cancel>
			<Button
				variant="secondary"
				onclick={() => handleReset(false)}
				disabled={resetting}
				title="仅重置失败的任务，已成功的任务保持不变"
			>
				{resetting ? '重置中...' : '重置失败'}
			</Button>
			<Button
				variant="destructive"
				onclick={() => handleReset(true)}
				disabled={resetting}
				title="重置所有任务状态并重新下载，可能覆盖现有文件"
			>
				{resetting ? '重置中...' : '强制重置'}
			</Button>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>
