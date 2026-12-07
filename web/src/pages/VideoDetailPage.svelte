<script lang="ts">
	import { browser, goto, page, resolve } from '$lib/router';
	import { SvelteMap, SvelteSet } from 'svelte/reactivity';
	import api from '$lib/api';
	import StatusEditor from '$lib/components/status-editor.svelte';
	import * as AlertDialog from '$lib/components/ui/alert-dialog/index.js';
	import { Badge } from '$lib/components/ui/badge/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import * as Tooltip from '$lib/components/ui/tooltip/index.js';
	import { DANMAKU_SYNC_STAGE_LABELS } from '$lib/consts';
	import { setBreadcrumb } from '$lib/stores/breadcrumb';
	import {
		appStateStore,
		setCurrentPage,
		setVideoListInfo,
		setPlatform,
		ToQuery
	} from '$lib/stores/filter';
	import { buildVideosRequest } from '$lib/utils/videos.js';
	import type {
		ApiError,
		UpdateVideoStatusRequest,
		VideoResponse,
		VideoSourceTag
	} from '$lib/types';
	import { IsMobile } from '$lib/hooks/is-mobile.svelte.js';
	import CheckIcon from '@lucide/svelte/icons/check';
	import ChevronLeftIcon from '@lucide/svelte/icons/chevron-left';
	import ChevronRightIcon from '@lucide/svelte/icons/chevron-right';
	import CopyIcon from '@lucide/svelte/icons/copy';
	import EditIcon from '@lucide/svelte/icons/edit';
	import FileVideoCameraIcon from '@lucide/svelte/icons/file-video-camera';
	import FolderIcon from '@lucide/svelte/icons/folder';
	import PlayIcon from '@lucide/svelte/icons/play';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import RotateCcwIcon from '@lucide/svelte/icons/rotate-ccw';
	import TrashIcon from '@lucide/svelte/icons/trash-2';
	import TriangleAlertIcon from '@lucide/svelte/icons/triangle-alert';
	import XIcon from '@lucide/svelte/icons/x';
	import { onDestroy, onMount } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { get } from 'svelte/store';
	import Loading from '$lib/components/ui/Loading.svelte';

	let videoData: VideoResponse | null = null;
	let loading = false;
	let error: string | null = null;
	let resetDialogOpen = false;
	let resetting = false;
	let coverFailed = false;
	let lastCoverVideoId: number | null = null;
	let copiedPathKey: string | null = null;
	let copiedPathTimer: ReturnType<typeof setTimeout> | undefined;
	let statusEditorOpen = false;
	let statusEditorLoading = false;
	let showVideoPlayer = false;
	let currentPlayingPageIndex = 0;
	let onlinePlayMode = false; // false: 本地播放, true: 平台内嵌播放
	let deleteDialogOpen = false;
	let deleting = false;
	let refreshingVideoDanmaku = false;
	let refreshingPageIds = new Set<number>();
	let safePlayingPageIndex = 0;
	let videoDetailLoadToken = 0;
	let lastPlaybackNoticeKey: string | null = null;
	let chargeLockedDisplayMode: 'local' | null = null;
	let subtitleTracks: { tag: string; language: string; url: string }[] = [];
	let subtitleRequest: AbortController | undefined;

	const embeddedFrameStyle = 'aspect-ratio: 16/9; max-height: 70vh;';
	$: routeResourceId = $page.params.id ?? '';

	function videoDetailHref(videoId: number) {
		return resolve(`/video/${videoId}`);
	}

	function showChargeLockedToast(mode: 'local') {
		const noticeKey = `${currentVideoId}-${safePlayingPageIndex}-${mode}-charge-locked`;
		if (lastPlaybackNoticeKey === noticeKey) return;
		lastPlaybackNoticeKey = noticeKey;
		toast.error('充电视频未充电');
	}

	function showSkipReasonToast() {
		const noticeKey = `${currentVideoId}-${safePlayingPageIndex}-skip-reason`;
		if (lastPlaybackNoticeKey === noticeKey) return;
		lastPlaybackNoticeKey = noticeKey;
		toast.warning('未达到最低下载标准', {
			description: videoData?.video.skip_reason ?? '该视频未下载本地媒体，无法进行本地播放'
		});
	}

	function getCurrentPageInfo() {
		if (!videoData?.pages?.length) return null;
		return videoData.pages[safePlayingPageIndex] ?? null;
	}

	function getEmbeddedPlayerUrl() {
		const bvid = videoData?.video.bvid;
		if (!bvid) return null;
		const currentPage = getCurrentPageInfo();
		const pageNumber = currentPage?.pid && currentPage.pid > 0 ? currentPage.pid : 1;
		const params = new URLSearchParams({
			bvid,
			p: String(pageNumber),
			autoplay: '1'
		});
		return `https://player.bilibili.com/player.html?${params.toString()}`;
	}

	function getEmbeddedPlayerTitle() {
		const currentPage = getCurrentPageInfo();
		if (!currentPage) {
			return videoData?.video.name ? `B站内嵌播放器 - ${videoData.video.name}` : 'B站内嵌播放器';
		}
		return `B站内嵌播放器 - P${currentPage.pid} ${currentPage.name}`;
	}

	function resetPlaybackState(options?: { keepPlayerVisible?: boolean; keepPlayMode?: boolean }) {
		lastPlaybackNoticeKey = null;
		chargeLockedDisplayMode = null;
		if (!options?.keepPlayerVisible) {
			showVideoPlayer = false;
		}
		if (!options?.keepPlayMode) {
			onlinePlayMode = false;
		}
	}

	function parseBeijingTimestamp(value?: string | null): Date | null {
		if (!value) return null;
		const match = value.match(/^(\d{4})-(\d{2})-(\d{2})[ T](\d{2}):(\d{2}):(\d{2})(?:\.\d+)?$/);
		if (!match) return null;
		const [, year, month, day, hour, minute, second] = match;
		return new Date(
			Date.UTC(
				Number(year),
				Number(month) - 1,
				Number(day),
				Number(hour) - 8,
				Number(minute),
				Number(second)
			)
		);
	}

	function getDanmakuStageLabel(generation: number) {
		return DANMAKU_SYNC_STAGE_LABELS[generation] ?? '未知阶段';
	}

	function getDanmakuStageDescription(generation: number) {
		switch (generation) {
			case 1:
				return '新鲜期会更频繁地检查弹幕更新，并按日期增量追加到文件。';
			case 2:
				return '成熟期会降低后台检查频率，继续按日期增量追加新弹幕。';
			case 3:
				return '老化期仍会定期检查弹幕更新，但频率会进一步放缓。';
			case 4:
				return '已冻结阶段不会再自动后台轮询，但仍然可以手动刷新弹幕。';
			default:
				return '当前分页还没有建立弹幕同步记录。';
		}
	}

	function getDanmakuSyncTitle(generation: number, lastSyncedAt?: string | null) {
		const stageLabel = getDanmakuStageLabel(generation);
		const description = getDanmakuStageDescription(generation);
		return lastSyncedAt
			? `当前阶段：${stageLabel}。${description}`
			: `当前阶段：${stageLabel}。${description}`;
	}

	function getDanmakuLastSyncedTitle(value?: string | null) {
		return value ? '显示最近一次成功刷新弹幕的北京时间。' : '当前还没有记录过弹幕刷新时间。';
	}

	function getRefreshVideoDanmakuTitle() {
		return '手动刷新当前视频全部分页的弹幕。已存在的弹幕文件会按日期增量追加。';
	}

	function getRefreshPageDanmakuTitle(path?: string | null) {
		return path
			? '手动刷新当前分页的弹幕。已存在的弹幕文件会按日期增量追加。'
			: '当前分页还没有本地文件路径，暂时无法刷新弹幕。';
	}

	function getRelativeDanmakuTime(value?: string | null) {
		const date = parseBeijingTimestamp(value);
		if (!date) return '未同步';
		const diffSeconds = Math.max(0, Math.floor((Date.now() - date.getTime()) / 1000));
		if (diffSeconds < 60) return '刚刚';
		if (diffSeconds < 3600) return `${Math.floor(diffSeconds / 60)} 分钟前`;
		if (diffSeconds < 86400) return `${Math.floor(diffSeconds / 3600)} 小时前`;
		if (diffSeconds < 86400 * 7) return `${Math.floor(diffSeconds / 86400)} 天前`;
		return value ?? '未同步';
	}

	function formatDanmakuWriteCount(count?: number | null) {
		return `${Math.max(0, count ?? 0)} 条`;
	}

	function normalizeDisplayPath(path?: string | null) {
		return path ? path.replace(/\\/g, '/') : '';
	}

	function getVideoMetaBadges(author?: string | null, source?: VideoSourceTag | null) {
		const badges: Array<{ label: string; value: string; title?: string }> = [];
		if (author) {
			badges.push({
				label: 'UP',
				value: author,
				title: `当前 UP：${author}`
			});
		}
		if (source) {
			badges.push({
				label: '视频源',
				value: `${source.source_type_label} · ${source.source_name}`,
				title: `该视频来自 ${source.source_type_label}：${source.source_name}`
			});
			if (source.audio_only) {
				badges.push({
					label: '下载',
					value: '仅下载音频',
					title: '该视频源启用了仅下载音频'
				});
				if (source.audio_only_m4a_only) {
					badges.push({
						label: '下载',
						value: '仅保留M4A',
						title: '该视频源启用了仅保留M4A'
					});
				}
			}
			if (source.flat_folder) {
				badges.push({
					label: '下载',
					value: '平铺目录',
					title: '该视频源启用了平铺目录'
				});
			}
			if (source.split_chapters_after_download) {
				badges.push({
					label: '下载',
					value: '分章下载',
					title: '该视频源启用了分章下载'
				});
			}
		}
		return badges;
	}
	const submittingDownloads = new SvelteSet<number>();

	const queuedDownloads = new SvelteMap<number, string>();
	const cancellingDownloads = new SvelteSet<number>();
	const downloadTimers = new SvelteMap<number, ReturnType<typeof setTimeout>>();

	function clearPageSubtitles() {
		subtitleRequest?.abort();
		subtitleRequest = undefined;
		for (const track of subtitleTracks) URL.revokeObjectURL(track.url);
		subtitleTracks = [];
	}

	async function loadPageSubtitles(pageId?: number) {
		clearPageSubtitles();
		if (!pageId) return;
		const request = new AbortController();
		subtitleRequest = request;
		try {
			const { data } = await api.getPageSubtitles(pageId, request.signal);
			if (request.signal.aborted) return;
			subtitleTracks = data.map(({ tag, language, webvtt }) => ({
				tag,
				language,
				url: URL.createObjectURL(new Blob([webvtt], { type: 'text/vtt' }))
			}));
		} catch (error) {
			if (!request.signal.aborted) console.warn('无法加载本地字幕', error);
		}
	}

	$: if (browser) {
		loadPageSubtitles(
			showVideoPlayer && !onlinePlayMode && !loading
				? videoData?.pages[safePlayingPageIndex]?.id
				: undefined
		);
	}

	onDestroy(() => {
		clearPageSubtitles();
		if (copiedPathTimer) clearTimeout(copiedPathTimer);
		for (const timer of downloadTimers.values()) clearTimeout(timer);
		downloadTimers.clear();
		queuedDownloads.clear();
		cancellingDownloads.clear();
	});

	function watchPageDownload(pageId: number, taskId: string) {
		if (!queuedDownloads.has(pageId)) return;
		const timer = setTimeout(async () => {
			try {
				const { data } = await api.getPageDownloadState(taskId);
				if (!queuedDownloads.has(pageId)) return;
				switch (data.status) {
					case 'completed':
						toast.success('分 P 下载完成');
						if (videoData?.pages.some((part) => part.id === pageId)) await loadVideoDetail();
						break;
					case 'failed':
						toast.error('分 P 下载失败', { description: data.message || undefined });
						break;
					case 'cancelled':
						toast.info('下载已取消');
						break;
					default:
						watchPageDownload(pageId, taskId);
						return;
				}
			} catch (error) {
				if (queuedDownloads.has(pageId)) {
					toast.error('无法读取下载状态', { description: (error as ApiError).message });
				}
			}
			downloadTimers.delete(pageId);
			queuedDownloads.delete(pageId);
			cancellingDownloads.delete(pageId);
		}, 2000);
		downloadTimers.set(pageId, timer);
	}

	async function queuePageDownload(pageId: number) {
		if (submittingDownloads.has(pageId) || queuedDownloads.has(pageId)) return;
		submittingDownloads.add(pageId);
		try {
			const result = await api.queuePageDownload(pageId);
			toast.success(result.data.message);
			queuedDownloads.set(pageId, result.data.task_id);
			watchPageDownload(pageId, result.data.task_id);
		} catch (error) {
			toast.error('无法提交下载', { description: (error as ApiError).message });
		} finally {
			submittingDownloads.delete(pageId);
		}
	}

	async function cancelPageDownload(pageId: number) {
		const taskId = queuedDownloads.get(pageId);
		if (!taskId || cancellingDownloads.has(pageId)) return;
		cancellingDownloads.add(pageId);
		try {
			await api.cancelQueueTask(taskId);
		} catch (error) {
			cancellingDownloads.delete(pageId);
			toast.error('无法取消下载', { description: (error as ApiError).message });
		}
	}

	function isRefreshingPage(pageId: number) {
		return refreshingPageIds.has(pageId);
	}

	async function handleRefreshVideoDanmaku() {
		if (!videoData) return;

		refreshingVideoDanmaku = true;
		try {
			const result = await api.refreshVideoDanmaku(videoData.video.id);
			toast.success('弹幕刷新已入队', {
				description: result.data.message
			});
			await loadVideoDetail();
		} catch (error) {
			console.error('刷新整条视频弹幕失败:', error);
			toast.error('刷新弹幕失败', {
				description: (error as ApiError).message
			});
		} finally {
			refreshingVideoDanmaku = false;
		}
	}

	async function handleRefreshPageDanmaku(pageId: number) {
		refreshingPageIds = new SvelteSet(refreshingPageIds).add(pageId);
		try {
			const result = await api.refreshPageDanmaku(pageId);
			toast.success('分页弹幕刷新已入队', {
				description: result.data.message
			});
			await loadVideoDetail();
		} catch (error) {
			console.error('刷新分页弹幕失败:', error);
			toast.error('刷新分页弹幕失败', {
				description: (error as ApiError).message
			});
		} finally {
			const next = new SvelteSet(refreshingPageIds);
			next.delete(pageId);
			refreshingPageIds = next;
		}
	}

	// 响应式相关
	const isMobileQuery = new IsMobile();
	let isMobile: boolean = false;
	// eslint-disable-next-line svelte/no-immutable-reactive-statements -- isMobileQuery.current 是 MediaQuery 的响应式 getter（svelte/reactivity），规则看不到，属误报
	$: isMobile = isMobileQuery.current;

	// 视频导航相关
	$: currentVideoId = videoData?.video.id ?? 0;
	$: videoIds = $appStateStore.videoIds;
	$: totalCount = $appStateStore.totalCount;
	$: pageSize = $appStateStore.pageSize;
	$: currentPage = $appStateStore.currentPage;
	$: currentIndexInPage = videoIds.indexOf(currentVideoId);
	$: globalIndex = currentPage * pageSize + currentIndexInPage; // 全局索引
	$: totalPages = Math.ceil(totalCount / pageSize);
	$: hasPrevVideo = globalIndex > 0;
	$: hasNextVideo = globalIndex < totalCount - 1;
	let navigating = false;

	async function goToPrevVideo() {
		if (!hasPrevVideo || navigating) return;

		navigating = true;
		try {
			if (currentIndexInPage > 0) {
				// 当前页内有上一个视频
				const prevVideoId = videoIds[currentIndexInPage - 1];
				goto(videoDetailHref(prevVideoId));
			} else if (currentPage > 0) {
				// 需要加载上一页
				const prevPage = currentPage - 1;
				await loadPageVideos(prevPage);
				// 跳转到上一页的最后一个视频
				const state = get(appStateStore);
				if (state.videoIds.length > 0) {
					const lastVideoId = state.videoIds[state.videoIds.length - 1];
					goto(videoDetailHref(lastVideoId));
				}
			}
		} finally {
			navigating = false;
		}
	}

	async function goToNextVideo() {
		if (!hasNextVideo || navigating) return;

		navigating = true;
		try {
			if (currentIndexInPage < videoIds.length - 1) {
				// 当前页内有下一个视频
				const nextVideoId = videoIds[currentIndexInPage + 1];
				goto(videoDetailHref(nextVideoId));
			} else if (currentPage < totalPages - 1) {
				// 需要加载下一页
				const nextPage = currentPage + 1;
				await loadPageVideos(nextPage);
				// 跳转到下一页的第一个视频
				const state = get(appStateStore);
				if (state.videoIds.length > 0) {
					const firstVideoId = state.videoIds[0];
					goto(videoDetailHref(firstVideoId));
				}
			}
		} finally {
			navigating = false;
		}
	}

	async function loadPageVideos(pageNum: number) {
		const state = get(appStateStore);
		const params = buildVideosRequest({
			platform: 'bilibili',
			page: pageNum,
			pageSize: state.pageSize,
			query: state.query,
			videoSource: state.videoSource,
			showFailedOnly: state.showFailedOnly,
			sortBy: state.sortBy,
			sortOrder: state.sortOrder
		});

		const result = await api.getVideos(params);
		setCurrentPage(pageNum);
		setVideoListInfo(
			result.data.videos.map((v) => v.id),
			result.data.total_count,
			state.pageSize
		);
	}

	// 根据视频类型动态生成任务名称
	$: videoTaskNames = (() => {
		if (!videoData?.video) return ['视频封面', '视频信息', 'UP主头像', 'UP主信息', '分P下载'];

		const isBangumi = videoData.video.bangumi_title !== undefined;
		if (isBangumi) {
			// 番剧任务名称：VideoStatus[2] 对应 tvshow.nfo 生成
			return ['视频封面', '视频信息', 'tvshow.nfo', 'UP主信息', '分P下载'];
		} else {
			// 普通视频任务名称：VideoStatus[2] 对应 UP主头像下载
			return ['视频封面', '视频信息', 'UP主头像', 'UP主信息', '分P下载'];
		}
	})();

	$: if (videoData?.video.id !== lastCoverVideoId) {
		lastCoverVideoId = videoData?.video.id ?? null;
		coverFailed = false;
	}

	const pageTaskNames = ['视频封面', '视频内容', '视频信息', '视频弹幕', '视频字幕'];

	function getPageOverallStatus(downloadStatus: number[]) {
		const done = downloadStatus.filter((s) => s === 7).length;
		const failed = downloadStatus.filter((s) => s !== 7 && s !== 0).length;
		if (downloadStatus.length > 0 && done === downloadStatus.length) {
			return {
				text: '全部完成',
				color: 'default' as const,
				description: '该分页所有下载任务已完成。'
			};
		}
		if (failed > 0) {
			return {
				text: '部分失败',
				color: 'destructive' as const,
				description: '该分页存在失败任务，可点击下方按钮重试或在顶部重置。'
			};
		}
		return { text: '进行中', color: 'secondary' as const, description: '该分页仍有任务未完成。' };
	}

	function getTaskStatusText(status: number): string {
		if (status === 7) return '已完成';
		if (status === 0) return '未开始';
		return `失败${status}次`;
	}

	function getTaskSegmentColor(status: number): string {
		if (status === 7) return 'bg-green-500';
		if (status === 0) return 'bg-yellow-500';
		return 'bg-red-500';
	}

	$: videoOverallStatus = (() => {
		const v = videoData?.video;
		if (!v) {
			return { text: '', color: 'secondary' as const, description: '' };
		}
		if (v.valid === false) {
			return {
				text: '无效',
				color: 'outline' as const,
				description: 'B站已返回视频失效状态，已下载的本地文件和封面会继续保留显示。'
			};
		}
		const statuses = v.download_status ?? [];
		const done = statuses.filter((s) => s === 7).length;
		const failed = statuses.filter((s) => s !== 7 && s !== 0).length;
		if (statuses.length > 0 && done === statuses.length) {
			return { text: '全部完成', color: 'default' as const, description: '所有下载任务已完成。' };
		}
		if (failed > 0) {
			return {
				text: '部分失败',
				color: 'destructive' as const,
				description: '有下载任务失败，可点击「重置」重试。'
			};
		}
		return { text: '进行中', color: 'secondary' as const, description: '仍有下载任务未完成。' };
	})();

	$: videoCompletedCount = (videoData?.video.download_status ?? []).filter((s) => s === 7).length;
	$: videoTotalCount = (videoData?.video.download_status ?? []).length;
	$: videoMetaBadges = getVideoMetaBadges(videoData?.video.upper_name, videoData?.source);
	$: displayVideoDirPath = normalizeDisplayPath(videoData?.video.path);
	$: displayFirstPagePath = normalizeDisplayPath(videoData?.pages?.[0]?.path);

	function getDetailCoverUrl(): string {
		const v = videoData?.video;
		if (!v) return '';
		const localUrl = `/api/videos/${routeResourceId || v.id}/cover`;
		if (v.valid === false || !v.cover) return localUrl;
		return `/api/proxy/image?url=${encodeURIComponent(v.cover)}`;
	}

	function handleDetailCoverError(event: Event) {
		const target = event.currentTarget as HTMLImageElement;
		const v = videoData?.video;
		if (v && v.valid !== false && v.cover && target.dataset.coverFallback !== 'local') {
			target.dataset.coverFallback = 'local';
			target.src = `/api/videos/${routeResourceId || v.id}/cover`;
			return;
		}
		coverFailed = true;
	}

	async function handleResetVideo(force: boolean) {
		if (!videoData || resetting) return;
		resetting = true;
		try {
			const response = await api.resetVideo(routeResourceId, force);
			if (response.data.resetted) {
				toast.success('重置成功', {
					description: `已重置 ${response.data.pages.length} 个分P${force ? '（强制重置）' : ''}`
				});
			} else if (force) {
				toast.info('无任务可重置', { description: '该视频暂无任何任务' });
			} else {
				toast.info('重置无效', {
					description: '所有任务均成功，无需重置。如需重新下载，请使用强制重置。'
				});
			}
			resetDialogOpen = false;
			await loadVideoDetail();
		} catch (err) {
			console.error('重置失败:', err);
			toast.error('重置失败', {
				description: (err as ApiError).message
			});
		} finally {
			resetting = false;
		}
	}

	async function copyDisplayPath(key: string, value: string) {
		if (!value) return;
		try {
			await navigator.clipboard.writeText(value);
			copiedPathKey = key;
			if (copiedPathTimer) clearTimeout(copiedPathTimer);
			copiedPathTimer = setTimeout(() => {
				if (copiedPathKey === key) copiedPathKey = null;
			}, 1500);
			toast.success('已复制路径');
		} catch {
			toast.error('复制失败', { description: '当前浏览器环境不支持剪贴板写入' });
		}
	}

	// 检查视频是否可播放（分P下载任务已完成）
	// eslint-disable-next-line @typescript-eslint/no-unused-vars, @typescript-eslint/no-explicit-any
	function _isVideoPlayable(video: any): boolean {
		if (video && video.download_status && Array.isArray(video.download_status)) {
			// 检查第5个任务（分P下载，索引4）是否完成（状态为7）
			return video.download_status[4] === 7;
		}
		return false;
	}

	// 获取播放的视频ID（分页ID或视频ID）
	function getPlayVideoId(): number {
		if (videoData && videoData.pages && videoData.pages.length > 0) {
			// 如果有分页，使用安全索引，避免路由切换后越界
			return videoData.pages[safePlayingPageIndex].id;
		} else if (videoData) {
			// 如果没有分页（单P视频），使用视频ID
			return videoData.video.id;
		}
		return 0;
	}

	$: {
		const pageCount = videoData?.pages?.length ?? 0;
		if (pageCount <= 0) {
			safePlayingPageIndex = 0;
		} else {
			safePlayingPageIndex = Math.min(Math.max(currentPlayingPageIndex, 0), pageCount - 1);
			if (safePlayingPageIndex !== currentPlayingPageIndex) {
				currentPlayingPageIndex = safePlayingPageIndex;
			}
		}
	}

	async function loadVideoDetail() {
		const resourceId = $page.params.id ?? '';
		const videoId = Number.parseInt(resourceId, 10);
		if (isNaN(videoId)) {
			error = '无效的视频ID';
			toast.error('无效的视频ID');
			return;
		}

		const loadToken = ++videoDetailLoadToken;
		loading = true;
		error = null;
		resetPlaybackState({ keepPlayerVisible: showVideoPlayer, keepPlayMode: showVideoPlayer });

		try {
			setPlatform('bilibili');
			const result = await api.getVideo(resourceId);
			if (loadToken !== videoDetailLoadToken) return;
			videoData = result.data;

			// 如果 videoIds 为空（页面刷新后状态丢失），需要找到当前视频所在的页并加载
			const state = get(appStateStore);
			if (state.videoIds.length === 0) {
				await findAndLoadPageForVideo(videoId);
				if (loadToken !== videoDetailLoadToken) return;
			}
		} catch (error) {
			if (loadToken !== videoDetailLoadToken) return;
			console.error('加载视频详情失败:', error);
			toast.error('加载视频详情失败', {
				description: (error as ApiError).message
			});
		} finally {
			if (loadToken === videoDetailLoadToken) {
				loading = false;
			}
		}
	}

	// 查找视频所在的页并加载
	async function findAndLoadPageForVideo(videoId: number) {
		const state = get(appStateStore);
		const pageSize = state.pageSize || 20;

		// 从第0页开始查找
		let currentPage = 0;
		const maxPages = 100; // 防止无限循环

		while (currentPage < maxPages) {
			const params = buildVideosRequest({
				platform: 'bilibili',
				page: currentPage,
				pageSize,
				query: state.query,
				videoSource: state.videoSource,
				showFailedOnly: state.showFailedOnly,
				sortBy: state.sortBy,
				sortOrder: state.sortOrder
			});

			const result = await api.getVideos(params);
			const videoIds = result.data.videos.map((v) => v.id);

			if (videoIds.includes(videoId)) {
				// 找到了，更新状态
				setCurrentPage(currentPage);
				setVideoListInfo(videoIds, result.data.total_count, pageSize);
				return;
			}

			// 如果当前页没有数据或已经是最后一页，停止查找
			if (videoIds.length === 0 || videoIds.length < pageSize) {
				// 没找到视频，加载第0页作为默认
				await loadPageVideos(0);
				return;
			}

			currentPage++;
		}

		// 超过最大页数限制，加载第0页
		await loadPageVideos(0);
	}

	onMount(() => {
		setBreadcrumb([
			{
				label: '视频管理',
				onClick: () => {
					const query = ToQuery($appStateStore);
					goto(resolve(query ? `/videos?${query}` : '/videos'));
				}
			},
			{ label: '视频详情', isActive: true }
		]);
	});

	// 监听路由参数变化
	$: if ($page.params.id) {
		// 切换视频时默认回到P1，避免沿用上一个视频的分页索引
		currentPlayingPageIndex = 0;
		loadVideoDetail();
	}

	async function handleStatusEditorSubmit(request: UpdateVideoStatusRequest) {
		if (!videoData) return;

		statusEditorLoading = true;
		try {
			const result = await api.updateVideoStatus(routeResourceId, request);
			const data = result.data;

			if (data.success) {
				// 更新本地数据
				videoData = {
					video: data.video,
					pages: data.pages,
					source: videoData.source
				};
				statusEditorOpen = false;
				toast.success('状态更新成功');
			} else {
				toast.error('状态更新失败');
			}
		} catch (error) {
			console.error('状态更新失败:', error);
			toast.error('状态更新失败', {
				description: (error as ApiError).message
			});
		} finally {
			statusEditorLoading = false;
		}
	}

	// 打开平台原始页面
	async function openExternalPage() {
		try {
			const videoId = getPlayVideoId();
			const result = await api.getVideoBvid(videoId);
			const bilibiliUrl = result.data.bilibili_url;

			if (bilibiliUrl) {
				console.log('获取到B站链接:', bilibiliUrl);
				window.open(bilibiliUrl, '_blank');
			} else if (result.data.bvid) {
				const currentPage = getCurrentPageInfo();
				const pageQuery = currentPage?.pid && currentPage.pid > 1 ? `?p=${currentPage.pid}` : '';
				const manualUrl = `https://www.bilibili.com/video/${result.data.bvid}${pageQuery}`;
				console.log('手动构建B站链接:', manualUrl);
				window.open(manualUrl, '_blank');
			} else {
				throw new Error('无法获取视频的B站标识信息');
			}
		} catch (error) {
			console.error('获取平台链接失败:', error);
			toast.error('无法获取 B 站链接', {
				description: '该视频可能没有有效的 B 站链接信息'
			});
		}
	}

	// 切换播放模式
	function togglePlayMode() {
		onlinePlayMode = !onlinePlayMode;
		chargeLockedDisplayMode = null;
	}

	// 获取视频播放源
	function getVideoSource() {
		const videoId = getPlayVideoId();
		if (!videoId) return undefined;
		return `/api/videos/stream/${videoId}`;
	}

	// 删除视频
	async function handleDeleteVideo() {
		if (!videoData) return;

		deleting = true;
		try {
			const currentVideoId = videoData.video.id;
			const result = await api.deleteVideo(routeResourceId);
			const data = result.data;
			const queuedDelete = data.message?.includes('加入队列');

			if (data.success) {
				if (queuedDelete) {
					toast.info('视频删除任务已入队', {
						description: data.message || '将在扫描完成后自动处理'
					});
					deleteDialogOpen = false;
					return;
				}

				toast.success('视频删除成功', {
					description: data.message || '视频已被标记为删除状态'
				});
				deleteDialogOpen = false;

				// 获取当前视频列表，找到下一个视频
				const state = get(appStateStore);
				const oldVideoIds = state.videoIds;
				const currentIndex = oldVideoIds.indexOf(currentVideoId);

				if (currentIndex !== -1 && state.totalCount > 1) {
					// 先确定要跳转到的视频ID（在移除当前视频之前）
					// 优先跳转到下一个视频，如果是最后一个则跳转到上一个
					let targetVideoId: number;
					let targetIsNext = true;
					if (currentIndex < oldVideoIds.length - 1) {
						// 当前页内还有下一个视频
						targetVideoId = oldVideoIds[currentIndex + 1];
					} else if (currentIndex > 0) {
						// 当前页内没有下一个，但有上一个
						targetVideoId = oldVideoIds[currentIndex - 1];
						targetIsNext = false;
					} else {
						// 当前页只有这一个视频，需要从服务器重新加载
						// 重新加载当前页数据
						await loadPageVideos(state.currentPage);
						const newState = get(appStateStore);
						if (newState.videoIds.length > 0) {
							targetVideoId = newState.videoIds[0];
						} else if (state.currentPage > 0) {
							// 当前页没有数据了，尝试加载上一页
							await loadPageVideos(state.currentPage - 1);
							const prevState = get(appStateStore);
							if (prevState.videoIds.length > 0) {
								targetVideoId = prevState.videoIds[prevState.videoIds.length - 1];
							} else {
								// 没有更多视频，返回视频管理页面
								const query = ToQuery(state);
								goto(resolve(query ? `/videos?${query}` : '/videos'));
								return;
							}
						} else {
							// 没有更多视频，返回视频管理页面
							const query = ToQuery(state);
							goto(resolve(query ? `/videos?${query}` : '/videos'));
							return;
						}
					}

					// 如果是在当前页内跳转，需要重新加载当前页数据以保持同步
					if (targetIsNext || currentIndex > 0) {
						// 重新加载当前页数据
						await loadPageVideos(state.currentPage);
					}

					// 跳转到目标视频
					goto(videoDetailHref(targetVideoId));
				} else {
					// 列表为空或没有更多视频，返回视频管理页面
					const query = ToQuery(state);
					goto(resolve(query ? `/videos?${query}` : '/videos'));
				}
			} else {
				toast.error('视频删除失败', {
					description: data.message
				});
			}
		} catch (error) {
			console.error('删除视频失败:', error);
			toast.error('删除视频失败', {
				description: (error as ApiError).message
			});
		} finally {
			deleting = false;
		}
	}
</script>

<svelte:head>
	<title>{videoData?.video.name || '视频详情'}</title>
</svelte:head>

{#if loading}
	<Loading />
{:else if error}
	<div class="flex items-center justify-center py-12">
		<div class="space-y-2 text-center">
			<p class="text-destructive">{error}</p>
			<button
				class="text-muted-foreground hover:text-foreground text-sm transition-colors"
				onclick={() => goto(resolve('/'))}
			>
				返回首页
			</button>
		</div>
	</div>
{:else if videoData}
	<!-- 视频信息区域 -->
	<section class="mb-5">
		<div class="mb-3 flex {isMobile ? 'flex-col gap-2.5' : 'items-center justify-between gap-3'}">
			<div class="flex flex-wrap items-center gap-2">
				{#if totalCount > 1}
					<Button
						size="sm"
						variant="outline"
						class="h-8 w-8 cursor-pointer p-0"
						onclick={goToPrevVideo}
						disabled={!hasPrevVideo || navigating}
						title="上一个视频"
					>
						<ChevronLeftIcon class="h-4 w-4" />
					</Button>
				{/if}
				<h2 class="{isMobile ? 'text-base' : 'text-lg'} font-semibold">视频信息</h2>
				{#if totalCount > 1}
					<Button
						size="sm"
						variant="outline"
						class="h-8 w-8 cursor-pointer p-0"
						onclick={goToNextVideo}
						disabled={!hasNextVideo || navigating}
						title="下一个视频"
					>
						<ChevronRightIcon class="h-4 w-4" />
					</Button>
					<span class="text-muted-foreground text-xs tabular-nums">
						{globalIndex + 1} / {totalCount}
					</span>
				{/if}
			</div>
			<div class="flex flex-wrap items-center gap-2">
				<Button
					size="sm"
					variant="outline"
					class="h-8 cursor-pointer"
					onclick={openExternalPage}
					title="在 B 站打开此视频"
				>
					<svg class="mr-1.5 h-3.5 w-3.5" viewBox="0 0 24 24" fill="currentColor">
						<path
							d="M9.64 7.64c.23-.5.36-1.05.36-1.64 0-2.21-1.79-4-4-4S2 3.79 2 6s1.79 4 4 4c.59 0 1.14-.13 1.64-.36L10 12l-2.36 2.36c-.5-.23-1.05-.36-1.64-.36-2.21 0-4 1.79-4 4s1.79 4 4 4 4-1.79 4-4c0-.59-.13-1.14-.36-1.64L12 14l2.36 2.36c-.23.5-.36 1.05-.36 1.64 0 2.21 1.79 4 4 4s4-1.79 4-4-1.79-4-4-4c-.59 0-1.14.13-1.64.36L14 12l2.36-2.36c.5.23 1.05.36 1.64.36 2.21 0 4-1.79 4-4s-1.79-4-4-4-4 1.79-4 4c0 .59.13 1.14.36 1.64L12 10 9.64 7.64z"
						/>
					</svg>
					访问 B 站
				</Button>
				<Button
					size="sm"
					variant="outline"
					class="h-8 cursor-pointer"
					onclick={() => (resetDialogOpen = true)}
					disabled={resetting}
					title="打开重置对话框，可选择只重置失败任务或强制重置全部任务"
				>
					<RotateCcwIcon class="mr-1.5 h-3.5 w-3.5" />
					重置
				</Button>
				<Button
					size="sm"
					variant="outline"
					class="h-8 cursor-pointer"
					onclick={() => (statusEditorOpen = true)}
					disabled={statusEditorLoading}
					title="编辑视频和分页的下载状态"
				>
					<EditIcon class="mr-1.5 h-3.5 w-3.5" />
					编辑状态
				</Button>
				<Button
					size="sm"
					variant="destructive"
					class="h-8 cursor-pointer"
					onclick={() => (deleteDialogOpen = true)}
					disabled={deleting}
					title="删除当前视频记录和关联状态"
				>
					<TrashIcon class="mr-1.5 h-3.5 w-3.5" />
					删除视频
				</Button>
			</div>
		</div>

		<!-- 紧凑视频概览卡片（封面 + 信息 + 进度 + 保存路径一体化） -->
		<div class="bg-card overflow-hidden rounded-xl border">
			<div
				class="flex flex-col gap-3.5 p-3.5 md:flex-row md:items-center md:justify-between md:gap-5 md:p-4"
			>
				<div class="flex min-w-0 flex-1 items-start gap-3.5">
					{#if !coverFailed && getDetailCoverUrl()}
						<div
							class="bg-muted/40 hidden aspect-video w-32 shrink-0 overflow-hidden rounded-lg border sm:block"
						>
							<img
								src={getDetailCoverUrl()}
								alt={videoData.video.name}
								class="h-full w-full object-cover"
								loading="lazy"
								onerror={handleDetailCoverError}
							/>
						</div>
					{/if}
					<div class="min-w-0 flex-1 space-y-2">
						<div class="flex flex-wrap items-center gap-2">
							<h3
								class="text-foreground min-w-0 text-base leading-snug font-semibold break-words"
								title={videoData.video.name}
							>
								{#if videoData.video.category === 1 && videoData.video.bangumi_title}
									{videoData.video.bangumi_title}
									<span class="text-muted-foreground ml-1.5 text-sm font-normal">
										{videoData.video.name}
									</span>
								{:else}
									{videoData.video.name}
								{/if}
							</h3>
							<Tooltip.Root>
								<Tooltip.Trigger>
									<Badge
										variant={videoOverallStatus.color}
										class="h-5 cursor-help px-2 text-[11px]"
										title={videoOverallStatus.description}
									>
										{videoOverallStatus.text}
									</Badge>
								</Tooltip.Trigger>
								<Tooltip.Content>
									<p>{videoOverallStatus.description}</p>
								</Tooltip.Content>
							</Tooltip.Root>
							{#if videoData.video.is_charge_video}
								<Badge
									class="h-5 bg-amber-500 px-2 text-[11px] text-white hover:bg-amber-500"
									title="充电专属视频，播放前需先为 UP 主充电"
								>
									充电视频
								</Badge>
							{/if}
							{#if videoData.video.skip_reason}
								<Badge
									class="h-5 border border-yellow-500/60 bg-yellow-200 px-2 text-[11px] text-yellow-950 hover:bg-yellow-200"
									title={videoData.video.skip_reason}
								>
									未达下载标准
								</Badge>
							{/if}
						</div>

						{#if videoMetaBadges.length > 0}
							<div class="flex flex-wrap items-center gap-1.5">
								{#each videoMetaBadges as badge (`${badge.label}-${badge.value}`)}
									<div
										class="bg-muted/60 inline-flex max-w-full min-w-0 items-center gap-1 rounded-md border px-2 py-0.5 text-xs"
										title={badge.title ?? `${badge.label}：${badge.value}`}
									>
										<span class="text-muted-foreground shrink-0">{badge.label}</span>
										<span class="text-foreground min-w-0 truncate font-medium">{badge.value}</span>
									</div>
								{/each}
							</div>
						{/if}
					</div>
				</div>

				<!-- 右侧固定宽度紧凑进度条 -->
				{#if videoTotalCount > 0}
					<div class="w-full shrink-0 space-y-1.5 md:w-56 lg:w-64">
						<div class="text-muted-foreground flex items-center justify-between text-xs">
							<span>下载进度</span>
							<span class="font-medium tabular-nums">{videoCompletedCount}/{videoTotalCount}</span>
						</div>
						<div class="flex w-full gap-1.5">
							{#each videoData.video.download_status as status, index (index)}
								<Tooltip.Root>
									<Tooltip.Trigger class="flex-1">
										<div
											class="h-2 w-full cursor-help rounded-full transition-colors {getTaskSegmentColor(
												status
											)}"
										></div>
									</Tooltip.Trigger>
									<Tooltip.Content>
										<p>
											{videoTaskNames[index] || `任务${index + 1}`}: {getTaskStatusText(status)}
										</p>
									</Tooltip.Content>
								</Tooltip.Root>
							{/each}
						</div>
					</div>
				{/if}
			</div>

			{#if displayVideoDirPath || displayFirstPagePath}
				<div
					class="bg-muted/25 grid grid-cols-1 gap-2 border-t px-3.5 py-2.5 md:px-4 {displayVideoDirPath &&
					displayFirstPagePath
						? 'lg:grid-cols-2 lg:gap-4'
						: ''}"
				>
					{#if displayVideoDirPath}
						<div class="flex min-w-0 items-center gap-2">
							<FolderIcon class="text-muted-foreground h-3.5 w-3.5 shrink-0" />
							<span class="text-muted-foreground shrink-0 text-xs">保存目录</span>
							<code
								class="bg-background/70 text-foreground min-w-0 flex-1 truncate rounded border px-2 py-1 font-mono text-xs"
								title={displayVideoDirPath}
							>
								{displayVideoDirPath}
							</code>
							<Button
								size="sm"
								variant="ghost"
								class="h-7 w-7 shrink-0 cursor-pointer p-0"
								onclick={() => copyDisplayPath('dir', displayVideoDirPath)}
								title="复制保存目录"
							>
								{#if copiedPathKey === 'dir'}
									<CheckIcon class="h-3.5 w-3.5 text-green-500" />
								{:else}
									<CopyIcon class="text-muted-foreground h-3.5 w-3.5" />
								{/if}
							</Button>
						</div>
					{/if}
					{#if displayFirstPagePath}
						<div class="flex min-w-0 items-center gap-2">
							<FileVideoCameraIcon class="text-muted-foreground h-3.5 w-3.5 shrink-0" />
							<span class="text-muted-foreground shrink-0 text-xs">视频文件</span>
							<code
								class="bg-background/70 text-foreground min-w-0 flex-1 truncate rounded border px-2 py-1 font-mono text-xs"
								title={displayFirstPagePath}
							>
								{displayFirstPagePath}
							</code>
							<Button
								size="sm"
								variant="ghost"
								class="h-7 w-7 shrink-0 cursor-pointer p-0"
								onclick={() => copyDisplayPath('file', displayFirstPagePath)}
								title="复制视频文件路径"
							>
								{#if copiedPathKey === 'file'}
									<CheckIcon class="h-3.5 w-3.5 text-green-500" />
								{:else}
									<CopyIcon class="text-muted-foreground h-3.5 w-3.5" />
								{/if}
							</Button>
						</div>
					{/if}
				</div>
			{/if}
		</div>

		{#if videoData.video.skip_reason}
			<div
				class="mt-3 flex items-start gap-2 rounded-lg border border-yellow-500/60 bg-yellow-50 px-3 py-2.5 text-xs text-yellow-900 dark:bg-yellow-950/30 dark:text-yellow-200"
			>
				<TriangleAlertIcon class="mt-0.5 h-4 w-4 shrink-0" />
				<span>
					该视频未达到设定的最低下载标准，已跳过下载，不会生成本地媒体文件。详情：{videoData.video
						.skip_reason}
				</span>
			</div>
		{/if}
	</section>

	<section>
		{#if videoData.pages && videoData.pages.length > 0}
			<div class="mb-3 flex {isMobile ? 'flex-col gap-2' : 'items-center justify-between'}">
				<div class="flex items-center gap-2">
					<h2 class="{isMobile ? 'text-base' : 'text-lg'} font-semibold">分页列表</h2>
					<span class="text-muted-foreground text-xs tabular-nums">
						共 {videoData.pages.length} 个分页
					</span>
				</div>
				<Button
					size="sm"
					variant="outline"
					class="h-8 cursor-pointer {isMobile ? 'w-full' : ''}"
					title={getRefreshVideoDanmakuTitle()}
					onclick={handleRefreshVideoDanmaku}
					disabled={refreshingVideoDanmaku}
				>
					<RefreshCwIcon
						class="mr-1.5 h-3.5 w-3.5 {refreshingVideoDanmaku ? 'animate-spin' : ''}"
					/>
					{refreshingVideoDanmaku ? '刷新中...' : '刷新全部弹幕'}
				</Button>
			</div>

			<!-- 响应式布局：大屏幕左右布局，小屏幕上下布局 -->
			<div class="flex flex-col gap-5 xl:flex-row">
				<!-- 左侧/上方：分页列表 -->
				<div class="min-w-0 flex-1">
					<div
						class="grid gap-3"
						style="grid-template-columns: repeat(auto-fill, minmax({isMobile
							? '280px'
							: '340px'}, 1fr));"
					>
						{#each videoData.pages as pageInfo, index (`${pageInfo.id}-${pageInfo.pid}`)}
							{@const pageStatus = getPageOverallStatus(pageInfo.download_status)}
							{@const pageCompleted = pageInfo.download_status.filter((s) => s === 7).length}
							{@const pageTotal = pageInfo.download_status.length}
							{@const isActivePlaying = showVideoPlayer && safePlayingPageIndex === index}
							<div
								class="bg-card flex flex-col overflow-hidden rounded-xl border transition-all hover:shadow-sm {isActivePlaying
									? 'border-primary ring-primary/40 ring-1'
									: ''}"
							>
								<!-- 头部：分 P 标题 + 状态 + 进度 -->
								<div class="space-y-2.5 p-3.5">
									<div class="flex items-start justify-between gap-2">
										<div class="flex min-w-0 flex-1 items-start gap-2">
											<span
												class="bg-muted text-muted-foreground mt-0.5 shrink-0 rounded px-1.5 py-0.5 font-mono text-[11px] font-medium"
											>
												P{pageInfo.pid}
											</span>
											<h3
												class="text-foreground line-clamp-2 min-w-0 flex-1 text-sm leading-snug font-medium"
												title="P{pageInfo.pid}: {pageInfo.name}"
											>
												{pageInfo.name}
											</h3>
										</div>
										<Tooltip.Root>
											<Tooltip.Trigger>
												<Badge
													variant={pageStatus.color}
													class="h-5 shrink-0 cursor-help px-2 text-[11px]"
													title={pageStatus.description}
												>
													{pageStatus.text}
												</Badge>
											</Tooltip.Trigger>
											<Tooltip.Content>
												<p>{pageStatus.description}</p>
											</Tooltip.Content>
										</Tooltip.Root>
									</div>

									<div class="space-y-1.5">
										<div class="text-muted-foreground flex items-center justify-between text-xs">
											<span>下载进度</span>
											<span class="font-medium tabular-nums">{pageCompleted}/{pageTotal}</span>
										</div>
										<div class="flex w-full gap-1">
											{#each pageInfo.download_status as status, taskIndex (taskIndex)}
												<Tooltip.Root>
													<Tooltip.Trigger class="flex-1">
														<div
															class="h-1.5 w-full cursor-help rounded-full transition-colors {getTaskSegmentColor(
																status
															)}"
														></div>
													</Tooltip.Trigger>
													<Tooltip.Content>
														<p>
															{pageTaskNames[taskIndex] || `任务${taskIndex + 1}`}: {getTaskStatusText(
																status
															)}
														</p>
													</Tooltip.Content>
												</Tooltip.Root>
											{/each}
										</div>
									</div>
								</div>

								<!-- 中部：弹幕同步紧凑条 -->
								<div
									class="bg-muted/25 flex items-center justify-between gap-2 border-t px-3.5 py-2"
								>
									<div class="min-w-0 space-y-0.5">
										<div
											class="cursor-help truncate text-xs font-medium"
											title={getDanmakuSyncTitle(
												pageInfo.danmaku_sync_generation,
												pageInfo.danmaku_last_synced_at
											)}
										>
											<span class="text-muted-foreground font-normal">弹幕 ·</span>
											{getDanmakuStageLabel(pageInfo.danmaku_sync_generation)}
											{#if pageInfo.danmaku_last_synced_at}
												<span class="text-muted-foreground font-normal">
													· {getRelativeDanmakuTime(pageInfo.danmaku_last_synced_at)}
												</span>
											{/if}
										</div>
										{#if pageInfo.danmaku_last_synced_at}
											<div
												class="text-muted-foreground flex flex-wrap items-center gap-x-2 text-[11px] tabular-nums"
											>
												<span
													class="cursor-help"
													title={getDanmakuLastSyncedTitle(pageInfo.danmaku_last_synced_at)}
												>
													{pageInfo.danmaku_last_synced_at}
												</span>
												<span
													class="cursor-help"
													title="显示最近一次写入到弹幕文件的条数。首次刷新通常是全量写入，之后会按日期增量追加。"
												>
													· 写入 {formatDanmakuWriteCount(pageInfo.danmaku_last_write_count)}
												</span>
											</div>
										{/if}
									</div>
									<Button
										size="sm"
										variant="outline"
										class="h-7 shrink-0 cursor-pointer px-2.5 text-xs"
										title={getRefreshPageDanmakuTitle(pageInfo.path)}
										onclick={() => handleRefreshPageDanmaku(pageInfo.id)}
										disabled={isRefreshingPage(pageInfo.id) || !pageInfo.path}
									>
										<RefreshCwIcon
											class="mr-1.5 h-3.5 w-3.5 {isRefreshingPage(pageInfo.id)
												? 'animate-spin'
												: ''}"
										/>
										{isRefreshingPage(pageInfo.id) ? '刷新中...' : '刷新弹幕'}
									</Button>
								</div>

								<!-- 底部：播放与下载操作栏 -->
								<div class="mt-auto flex flex-wrap items-center gap-2 border-t px-3.5 py-2.5">
									{#if pageInfo.download_status[1] === 7}
										<Button
											size="sm"
											variant="default"
											class="h-8 flex-1 cursor-pointer text-xs"
											title="播放已下载视频"
											onclick={() => {
												currentPlayingPageIndex = index;
												onlinePlayMode = false;
												chargeLockedDisplayMode = null;
												showVideoPlayer = true;
												if (videoData?.video.skip_reason) showSkipReasonToast();
											}}
										>
											<PlayIcon class="mr-1.5 h-3.5 w-3.5" />
											播放视频
										</Button>
									{/if}
									{#if (pageInfo.download_status[1] !== 7 || pageInfo.download_status[0] === 1 || pageInfo.download_status[2] === 1 || pageInfo.download_status[4] === 1) && (videoData.source?.source_type === 'favorite' || videoData.source?.source_type === 'watch_later' || videoData.source?.source_type === 'collection' || videoData.source?.source_type === 'submission' || videoData.source?.source_type === 'bangumi')}
										<Button
											size="sm"
											variant="outline"
											class="h-8 flex-1 cursor-pointer text-xs"
											disabled={submittingDownloads.has(pageInfo.id) ||
												queuedDownloads.has(pageInfo.id)}
											onclick={() => queuePageDownload(pageInfo.id)}
										>
											{queuedDownloads.has(pageInfo.id)
												? '下载任务进行中'
												: pageInfo.download_status[1] === 7
													? '重试附属文件'
													: '下载此分 P'}
										</Button>
										{#if queuedDownloads.has(pageInfo.id)}
											<Button
												size="sm"
												variant="outline"
												class="h-8 cursor-pointer text-xs"
												disabled={cancellingDownloads.has(pageInfo.id)}
												onclick={() => cancelPageDownload(pageInfo.id)}
											>
												{cancellingDownloads.has(pageInfo.id) ? '正在取消' : '取消下载'}
											</Button>
										{/if}
									{/if}
									{#if getEmbeddedPlayerUrl()}
										<Button
											size="sm"
											variant="outline"
											class="h-8 flex-1 cursor-pointer text-xs"
											title="B站内嵌播放（清晰度由平台控制）"
											onclick={() => {
												currentPlayingPageIndex = index;
												onlinePlayMode = true;
												chargeLockedDisplayMode = null;
												showVideoPlayer = true;
											}}
										>
											<PlayIcon class="mr-1.5 h-3.5 w-3.5" />
											在线播放
										</Button>
									{/if}
								</div>
							</div>
						{/each}
					</div>
				</div>

				<!-- 右侧/下方：视频播放器 -->
				{#if showVideoPlayer && videoData}
					<div class="w-full shrink-0 xl:w-[45%] 2xl:w-[40%]">
						<div class="sticky top-4">
							<div class="mb-4 flex items-center justify-between">
								<div class="flex items-center gap-2">
									<h3 class="text-lg font-semibold">视频播放</h3>
									<span
										class="rounded px-2 py-1 text-sm {onlinePlayMode
											? 'bg-blue-100 text-blue-700'
											: 'bg-gray-100 text-gray-700'}"
									>
										{onlinePlayMode ? 'B站内嵌播放' : '本地播放'}
									</span>
								</div>
								<div class="flex items-center gap-2">
									{#if getEmbeddedPlayerUrl()}
										<Button size="sm" variant="ghost" onclick={togglePlayMode}>
											{onlinePlayMode ? '切换到本地' : '切换到 B 站内嵌'}
										</Button>
									{/if}
									<Button size="sm" variant="outline" onclick={() => (showVideoPlayer = false)}>
										<XIcon class="mr-2 h-4 w-4" />
										关闭
									</Button>
								</div>
							</div>

							<!-- 当前播放的分页信息 -->
							{#if videoData.pages.length > 1}
								<div class="mb-2 text-sm text-gray-600">
									正在播放: P{videoData.pages[safePlayingPageIndex].pid} - {videoData.pages[
										safePlayingPageIndex
									].name}
								</div>
							{/if}
							{#if onlinePlayMode}
								<div class="mb-3 text-sm text-gray-500">
									当前为 B 站内嵌播放，清晰度和码率由平台播放器控制，不继承本程序 的清晰度设置。
								</div>
							{/if}

							{#if videoData.video.skip_reason}
								<div
									class="mb-3 rounded-lg border border-yellow-500/60 bg-yellow-50 p-3 text-sm text-yellow-900 dark:bg-yellow-950/30 dark:text-yellow-200"
								>
									⚠️ 该视频未达到最低下载标准，未下载本地媒体，无法进行本地播放。
								</div>
							{/if}
							<div class="overflow-hidden rounded-lg bg-black">
								{#if chargeLockedDisplayMode === 'local' && !onlinePlayMode}
									<div class="flex h-64 items-center justify-center text-white">
										<div>充电视频未充电</div>
									</div>
								{:else if onlinePlayMode}
									{#if getEmbeddedPlayerUrl()}
										{#key `${currentVideoId}-${currentPlayingPageIndex}-${onlinePlayMode}`}
											<iframe
												class="embedded-player-frame block h-auto w-full border-0"
												style={embeddedFrameStyle}
												src={getEmbeddedPlayerUrl() ?? undefined}
												title={getEmbeddedPlayerTitle()}
												allow="autoplay; fullscreen"
												referrerpolicy="unsafe-url"
											></iframe>
										{/key}
									{:else}
										<div class="flex h-64 items-center justify-center text-white">
											<div>当前视频缺少 B 站标识，无法内嵌播放</div>
										</div>
									{/if}
								{:else}
									{#key `${currentVideoId}-${currentPlayingPageIndex}-${onlinePlayMode}`}
										<div class="video-container relative" role="group">
											<!-- svelte-ignore a11y_media_has_caption (字幕根据分 P 的本地文件动态加载) -->
											<video
												controls
												autoplay
												class="h-auto w-full"
												style="aspect-ratio: 16/9; max-height: 70vh;"
												src={getVideoSource()}
												onerror={(event) => {
													console.warn('视频加载错误:', event);
													if (videoData?.video.is_charge_video) {
														chargeLockedDisplayMode = 'local';
														showChargeLockedToast('local');
													} else if (videoData?.video.skip_reason) {
														showSkipReasonToast();
													}
												}}
												onloadstart={() => {
													console.log('开始加载视频:', getVideoSource());
												}}
											>
												{#each subtitleTracks as track (track.url)}
													<track
														kind="captions"
														src={track.url}
														srclang={track.language}
														label={track.tag === 'und' ? '未标注语言' : track.tag}
													/>
												{/each}
												您的浏览器不支持视频播放。
											</video>
										</div>
									{/key}
								{/if}
							</div>

							<!-- 分页选择按钮 -->
							{#if videoData.pages.length > 1}
								<div class="mt-4 space-y-2">
									<div class="text-sm font-medium text-gray-700">选择分页:</div>
									<div class="grid max-h-60 grid-cols-2 gap-2 overflow-y-auto">
										{#each videoData.pages as page, index (`${page.id}-${page.pid}`)}
											{#if onlinePlayMode || page.download_status[1] === 7}
												<Button
													size="sm"
													variant={currentPlayingPageIndex === index ? 'default' : 'outline'}
													class="justify-start text-left"
													onclick={() => {
														currentPlayingPageIndex = index;
														chargeLockedDisplayMode = null;
														if (!onlinePlayMode) {
															chargeLockedDisplayMode = null;
															// 本地播放模式：强制重新加载视频
															setTimeout(() => {
																const videoElement = document.querySelector('video');
																if (videoElement) {
																	try {
																		videoElement.load();
																	} catch (e) {
																		console.warn('视频重载失败:', e);
																	}
																}
															}, 100);
														}
													}}
												>
													<span class="truncate">P{page.pid}: {page.name}</span>
												</Button>
											{/if}
										{/each}
									</div>
								</div>
							{/if}
						</div>
					</div>
				{/if}
			</div>
		{:else}
			<div class="py-12 text-center">
				<div class="space-y-2">
					<p class="text-muted-foreground">暂无分P数据</p>
					<p class="text-muted-foreground text-sm">该视频可能为单P视频</p>
				</div>
			</div>
		{/if}
	</section>

	<!-- 状态编辑器 -->
	{#if videoData}
		<StatusEditor
			bind:open={statusEditorOpen}
			video={videoData.video}
			pages={videoData.pages}
			loading={statusEditorLoading}
			onsubmit={handleStatusEditorSubmit}
		/>
	{/if}

	<!-- 重置确认对话框 -->
	<AlertDialog.Root bind:open={resetDialogOpen}>
		<AlertDialog.Content>
			<AlertDialog.Header>
				<AlertDialog.Title>确认重置</AlertDialog.Title>
				<AlertDialog.Description>
					<p class="mb-2">确定要重置视频 "{videoData?.video.name}" 的下载状态吗？</p>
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
					onclick={() => handleResetVideo(false)}
					disabled={resetting}
					title="仅重置失败的任务，已成功的任务保持不变"
				>
					{resetting ? '重置中...' : '重置失败'}
				</Button>
				<Button
					variant="destructive"
					onclick={() => handleResetVideo(true)}
					disabled={resetting}
					title="重置所有任务状态并重新下载，可能覆盖现有文件"
				>
					{resetting ? '重置中...' : '强制重置'}
				</Button>
			</AlertDialog.Footer>
		</AlertDialog.Content>
	</AlertDialog.Root>

	<!-- 删除确认对话框 -->
	{#if deleteDialogOpen}
		<div class="fixed inset-0 z-50 flex items-center justify-center bg-black/50">
			<div class="bg-background mx-4 w-full max-w-md rounded-lg border p-6 shadow-lg">
				<div class="space-y-4">
					<div class="space-y-2">
						<h3 class="text-lg font-semibold">确认删除视频</h3>
						<p class="text-muted-foreground">
							确定要删除视频 "<span class="font-medium">{videoData?.video.name}</span>" 吗？
						</p>
						<p class="text-muted-foreground text-sm">
							删除当前视频后，在视频源设置中开启"扫描已删除视频"后可重新下载。
						</p>
					</div>
					<div class="flex justify-end gap-2">
						<Button
							variant="outline"
							onclick={() => (deleteDialogOpen = false)}
							disabled={deleting}
						>
							取消
						</Button>
						<Button variant="destructive" onclick={handleDeleteVideo} disabled={deleting}>
							{deleting ? '删除中...' : '确认删除'}
						</Button>
					</div>
				</div>
			</div>
		</div>
	{/if}
{/if}

<style>
	.video-container {
		position: relative;
	}

	.embedded-player-frame {
		background: #000;
	}
</style>
