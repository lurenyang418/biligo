<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { Card, CardContent } from '$lib/components/ui/card/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import { Badge } from '$lib/components/ui/badge/index.js';
	import { setBreadcrumb } from '$lib/stores/breadcrumb';
	import { toast } from 'svelte-sonner';
	import api from '$lib/api';
	import { VIDEO_SOURCES, type VideoSourceType } from '$lib/consts';
	import { VideoSourceBulkStore } from '$lib/stores/video-sources/bulk.svelte';
	import { VideoSourceScanConfigStore } from '$lib/stores/video-sources/scan-config.svelte';
	import { VideoSourceFilterOptionStore } from '$lib/stores/video-sources/filter-option.svelte';
	import { VideoSourceDialogsStore } from '$lib/stores/video-sources/dialogs.svelte';
	import { VideoSourceListStore } from '$lib/stores/video-sources/list.svelte';
	import { videoSourceStore } from '$lib/stores/video-source';
	import { runRequest } from '$lib/utils/request.js';
	import { IsMobile } from '$lib/hooks/is-mobile.svelte.js';
	import DeleteVideoSourceDialog from '$lib/components/delete-video-source-dialog.svelte';
	import ResetPathDialog from '$lib/components/reset-path-dialog.svelte';
	import SubmissionSelectionDialog from '$lib/components/submission-selection-dialog.svelte';
	import KeywordFilterDialog from '$lib/components/keyword-filter-dialog.svelte';
	import SubmissionScanConfigDialog from '$lib/components/submission-scan-config-dialog.svelte';
	import SourceFilterOptionDialog from '$lib/components/source-filter-option-dialog.svelte';
	import SourceSettingsDialog from '$lib/components/source-settings-dialog.svelte';
	import VideoSourceStatusBadges from '$lib/components/video-source-status-badges.svelte';
	import Loading from '$lib/components/ui/Loading.svelte';
	import SelectAllButton from '$lib/components/select-all-button.svelte';
	import EmptyState from '$lib/components/empty-state.svelte';
	import type {
		AudioQuality,
		ConfigResponse,
		FilterOption,
		VideoCodec,
		VideoQuality,
		VideoSource
	} from '$lib/types';

	// 图标导入
	import FolderIcon from '@lucide/svelte/icons/folder';
	import ListChecksIcon from '@lucide/svelte/icons/list-checks';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import PowerIcon from '@lucide/svelte/icons/power';
	import SettingsIcon from '@lucide/svelte/icons/settings';
	import SlidersHorizontalIcon from '@lucide/svelte/icons/sliders-horizontal';
	import TrashIcon from '@lucide/svelte/icons/trash-2';
	import XIcon from '@lucide/svelte/icons/x';
	import { goto, resolve } from '$lib/router';
	import { formatTimestampOrFallback } from '$lib/utils/timezone';
	import { SvelteSet } from 'svelte/reactivity';

	const DEFAULT_AI_SUBTITLE_LANGUAGE = 'zh-CN';
	const AI_SUBTITLE_LANGUAGE_OPTIONS = [
		{ value: 'zh-CN', label: '中文' },
		{ value: 'zh-CN+en', label: '中文 + 英语（双语）' },
		{ value: 'en-US', label: '英语' },
		{ value: 'ja-JP', label: '日语' },
		{ value: 'ko-KR', label: '韩语' }
	];
	const VALID_VIDEO_QUALITIES = new Set<VideoQuality>([
		'Quality360p',
		'Quality480p',
		'Quality720p',
		'Quality1080p',
		'Quality1080pPLUS',
		'Quality1080p60',
		'Quality4k',
		'QualityHdr',
		'QualityDolby',
		'Quality8k'
	]);
	const VALID_AUDIO_QUALITIES = new Set<AudioQuality>([
		'Quality64k',
		'Quality132k',
		'QualityDolby',
		'QualityHiRES',
		'QualityDolbyBangumi',
		'Quality192k'
	]);
	const VALID_VIDEO_CODECS = new Set<VideoCodec>(['AVC', 'HEV', 'AV1']);
	const DEFAULT_FILTER_OPTION: FilterOption = {
		video_max_quality: 'Quality8k',
		video_min_quality: 'Quality360p',
		audio_max_quality: 'QualityHiRES',
		audio_min_quality: 'Quality64k',
		codecs: ['AVC', 'HEV', 'AV1'],
		no_dolby_video: false,
		no_dolby_audio: false,
		no_hdr: false,
		no_hires: false
	};

	const bulk = new VideoSourceBulkStore({
		updateSources: updateSourcesInStore
	});

	const scanConfig = new VideoSourceScanConfigStore();

	const filterOptionStore = new VideoSourceFilterOptionStore({
		updateSource: updateSourceInStore,
		loadGlobalFilterOption: async () => {
			const response = await runRequest(() => api.getConfig(), {
				context: '加载全局流过滤设置失败'
			});

			return response ? filterOptionFromConfig(response.data) : null;
		}
	});

	const dialogs = new VideoSourceDialogsStore();
	const list = new VideoSourceListStore();

	// 响应式相关
	const isMobileQuery = new IsMobile();
	// let isTablet: boolean = false; // 未使用，已注释
	// $: isTablet = innerWidth >= 768 && innerWidth < 1024; // md断点 - 未使用

	// Tab 状态管理 - 首次加载后自动选中第一个有数据的分类
	const sourceEntries = Object.entries(VIDEO_SOURCES);
	let activeTab = sourceEntries[0]?.[0] ?? 'FAVORITE';
	let initialTabSelected = false;

	$: if (!initialTabSelected && $videoSourceStore) {
		const firstWithSources = sourceEntries.find(
			([, cfg]) => ($videoSourceStore?.[cfg.type]?.length ?? 0) > 0
		);
		if (firstWithSources) {
			activeTab = firstWithSources[0];
		}
		initialTabSelected = true;
	}

	$: activeEntry = sourceEntries.find(([key]) => key === activeTab) ?? sourceEntries[0];

	// 批量操作状态（按分类）
	const retryingChargeVideoSources = new SvelteSet<string>();

	// 删除对话框状态

	// 路径重设对话框状态

	// 投稿选择对话框状态

	// 关键词过滤对话框状态

	// 源级流过滤/码率设置对话框状态

	// AI提示词对话框状态

	// AI批量重命名历史对话框状态

	function normalizeBeijingDateTime(value: string | null | undefined): string | null {
		if (!value || value === '1970-01-01 00:00:00') return null;
		if (/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/.test(value)) {
			return `${value.replace(' ', 'T')}+08:00`;
		}
		return value;
	}

	function formatLatestVideoTime(value: string | null | undefined): string {
		const normalized = normalizeBeijingDateTime(value);
		if (!normalized) return '-';
		return formatTimestampOrFallback(normalized, 'Asia/Shanghai', 'datetime', value ?? '-').slice(
			0,
			16
		);
	}

	function getLatestVideoAgeDays(value: string | null | undefined): number | null {
		const normalized = normalizeBeijingDateTime(value);
		if (!normalized) return null;

		const timestamp = new Date(normalized).getTime();
		if (Number.isNaN(timestamp)) return null;

		const diffMs = Date.now() - timestamp;
		if (diffMs <= 0) return 0;
		return Math.floor(diffMs / (1000 * 60 * 60 * 24));
	}

	function getLatestVideoTimeBadgeClass(value: string | null | undefined): string {
		const ageDays = getLatestVideoAgeDays(value);
		if (ageDays === null) {
			return 'text-muted-foreground';
		}
		if (ageDays <= 7) {
			return 'border-green-200 bg-green-50 text-green-700 dark:border-green-800 dark:bg-green-950/20 dark:text-green-300';
		}
		if (ageDays <= 30) {
			return 'border-yellow-200 bg-yellow-50 text-yellow-700 dark:border-yellow-800 dark:bg-yellow-950/20 dark:text-yellow-300';
		}
		return 'border-red-200 bg-red-50 text-red-700 dark:border-red-800 dark:bg-red-950/20 dark:text-red-300';
	}

	// B站合集/收藏夹/投稿源扫描策略配置（分批/自适应）

	type UpdateResult = { success: boolean; message: string };
	type SuccessToast = {
		title: string;
		description?: string;
		variant?: 'success' | 'info';
	};
	type SourceUpdater = (source: VideoSource) => VideoSource;

	function isQueuedMessage(message?: string | null): boolean {
		return message?.includes('加入队列') ?? false;
	}

	function normalizeAiSubtitleLanguage(language?: string | null): string {
		const normalized = language?.trim();
		return normalized || DEFAULT_AI_SUBTITLE_LANGUAGE;
	}

	function getAiSubtitleLanguageLabel(language?: string | null): string {
		const normalized = normalizeAiSubtitleLanguage(language);
		return (
			AI_SUBTITLE_LANGUAGE_OPTIONS.find((option) => option.value === normalized)?.label ??
			normalized
		);
	}

	function normalizeVideoQuality(value: string | undefined, fallback: VideoQuality): VideoQuality {
		return value && VALID_VIDEO_QUALITIES.has(value as VideoQuality)
			? (value as VideoQuality)
			: fallback;
	}

	function normalizeAudioQuality(value: string | undefined, fallback: AudioQuality): AudioQuality {
		return value && VALID_AUDIO_QUALITIES.has(value as AudioQuality)
			? (value as AudioQuality)
			: fallback;
	}

	function normalizeVideoCodecs(values: string[] | undefined): VideoCodec[] {
		const codecs = values?.filter((codec): codec is VideoCodec =>
			VALID_VIDEO_CODECS.has(codec as VideoCodec)
		);
		return codecs && codecs.length > 0 ? codecs : [...DEFAULT_FILTER_OPTION.codecs];
	}

	function filterOptionFromConfig(config: ConfigResponse): FilterOption {
		return {
			video_max_quality: normalizeVideoQuality(
				config.video_max_quality,
				DEFAULT_FILTER_OPTION.video_max_quality
			),
			video_min_quality: normalizeVideoQuality(
				config.video_min_quality,
				DEFAULT_FILTER_OPTION.video_min_quality
			),
			audio_max_quality: normalizeAudioQuality(
				config.audio_max_quality,
				DEFAULT_FILTER_OPTION.audio_max_quality
			),
			audio_min_quality: normalizeAudioQuality(
				config.audio_min_quality,
				DEFAULT_FILTER_OPTION.audio_min_quality
			),
			codecs: normalizeVideoCodecs(config.codecs),
			no_dolby_video: config.no_dolby_video ?? DEFAULT_FILTER_OPTION.no_dolby_video,
			no_dolby_audio: config.no_dolby_audio ?? DEFAULT_FILTER_OPTION.no_dolby_audio,
			no_hdr: config.no_hdr ?? DEFAULT_FILTER_OPTION.no_hdr,
			no_hires: config.no_hires ?? DEFAULT_FILTER_OPTION.no_hires
		};
	}

	function updateSourceInStore(sourceType: string, sourceId: number, updater: SourceUpdater) {
		videoSourceStore.update((sources) => {
			if (!sources) return sources;

			const key = sourceType as VideoSourceType;
			const sourceList = sources[key];
			if (!sourceList) return sources;

			let changed = false;
			const nextSourceList = sourceList.map((source) => {
				if (source.id !== sourceId) return source;
				changed = true;
				return updater(source);
			});

			return changed ? { ...sources, [key]: nextSourceList } : sources;
		});
	}

	function updateSourcesInStore(sourceType: string, sourceIds: number[], updater: SourceUpdater) {
		const targetIds = new Set(sourceIds);
		videoSourceStore.update((sources) => {
			if (!sources) return sources;

			const key = sourceType as VideoSourceType;
			const sourceList = sources[key];
			if (!sourceList) return sources;

			let changed = false;
			const nextSourceList = sourceList.map((source) => {
				if (!targetIds.has(source.id)) return source;
				changed = true;
				return updater(source);
			});

			return changed ? { ...sources, [key]: nextSourceList } : sources;
		});
	}

	function removeSourceFromStore(sourceType: string, sourceId: number) {
		videoSourceStore.update((sources) => {
			if (!sources) return sources;

			const key = sourceType as VideoSourceType;
			const sourceList = sources[key];
			if (!sourceList) return sources;

			const nextSourceList = sourceList.filter((source) => source.id !== sourceId);
			return nextSourceList.length === sourceList.length
				? sources
				: { ...sources, [key]: nextSourceList };
		});
	}

	async function updateAndApply<T extends UpdateResult>(
		action: () => Promise<{ data: T }>,
		{
			successToast,
			errorTitle = '设置更新失败',
			applyLocalUpdate
		}: {
			successToast?: (data: T) => SuccessToast;
			errorTitle?: string;
			applyLocalUpdate?: (data: T) => void;
		} = {}
	) {
		const result = await runRequest(action, { context: errorTitle });
		if (!result) return;

		if (!result.data.success) {
			toast.error(errorTitle, { description: result.data.message });
			return;
		}

		const toastInfo = successToast ? successToast(result.data) : { title: result.data.message };
		const showToast = toastInfo.variant === 'info' ? toast.info : toast.success;
		if (toastInfo.description) {
			showToast(toastInfo.title, { description: toastInfo.description });
		} else {
			showToast(toastInfo.title);
		}

		applyLocalUpdate?.(result.data);
	}

	// 切换视频源启用状态
	async function handleToggleEnabled(
		sourceType: string,
		sourceId: number,
		currentEnabled: boolean,
		_sourceName: string // eslint-disable-line @typescript-eslint/no-unused-vars
	) {
		await updateAndApply(
			() => api.updateVideoSourceEnabled(sourceType, sourceId, !currentEnabled),
			{
				errorTitle: '操作失败',
				applyLocalUpdate: (data) => {
					updateSourceInStore(sourceType, sourceId, (source) => ({
						...source,
						enabled: data.enabled
					}));
				}
			}
		);
	}

	// 打开删除确认对话框
	function handleDeleteSource(sourceType: string, sourceId: number, sourceName: string) {
		dialogs.deleteInfo = {
			type: sourceType,
			id: sourceId,
			name: sourceName
		};
		dialogs.deleteOpen = true;
	}

	// 打开路径重设对话框
	function handleResetPath(
		sourceType: string,
		sourceId: number,
		sourceName: string,
		currentPath: string
	) {
		dialogs.resetPathInfo = {
			type: sourceType,
			id: sourceId,
			name: sourceName,
			currentPath: currentPath
		};
		dialogs.resetPathOpen = true;
	}

	async function handleRetryChargeVideos(sourceType: string, sourceId: number) {
		const key = `${sourceType}:${sourceId}`;
		if (retryingChargeVideoSources.has(key)) return;

		retryingChargeVideoSources.add(key);
		try {
			const result = await runRequest(() => api.retryChargeVideosForSource(sourceType, sourceId), {
				context: '重试充电视频失败'
			});
			if (!result) return;

			const data = result.data;
			if (!data.success) {
				toast.error('重试充电视频失败', { description: data.message });
				return;
			}

			if (data.resetted) {
				toast.success('已重置充电视频', {
					description: `已重置 ${data.resetted_videos_count} 个视频、${data.resetted_pages_count} 个分页，后续由现有下载流程重试`
				});
			} else {
				toast.info('该视频源没有可重试的充电视频');
			}
		} finally {
			retryingChargeVideoSources.delete(key);
		}
	}

	// 切换扫描已删除视频设置
	async function handleToggleScanDeleted(
		sourceType: string,
		sourceId: number,
		currentScanDeleted: boolean
	) {
		const newScanDeleted = !currentScanDeleted;
		await updateAndApply(
			() => api.updateVideoSourceScanDeleted(sourceType, sourceId, newScanDeleted),
			{
				successToast: () => ({
					title: '设置更新成功',
					description: newScanDeleted ? '已持续启用扫描已删除视频' : '已关闭持续扫描已删除视频'
				}),
				applyLocalUpdate: (data) => {
					updateSourceInStore(sourceType, sourceId, (source) => ({
						...source,
						scan_deleted_videos: data.scan_deleted_videos,
						scan_deleted_videos_once: data.scan_deleted_videos_once
					}));
				}
			}
		);
	}

	async function handleToggleScanDeletedOnce(
		sourceType: string,
		sourceId: number,
		currentScanDeletedOnce: boolean
	) {
		const newScanDeletedOnce = !currentScanDeletedOnce;
		await updateAndApply(
			() => api.updateVideoSourceScanDeletedOnce(sourceType, sourceId, newScanDeletedOnce),
			{
				successToast: () => ({
					title: '设置更新成功',
					description: newScanDeletedOnce
						? '已启用本轮扫描已删除视频，本轮成功扫描后会自动关闭'
						: '已取消本轮扫描已删除视频'
				}),
				applyLocalUpdate: (data) => {
					updateSourceInStore(sourceType, sourceId, (source) => ({
						...source,
						scan_deleted_videos: data.scan_deleted_videos,
						scan_deleted_videos_once: data.scan_deleted_videos_once
					}));
				}
			}
		);
	}

	// 切换仅下载音频设置
	async function handleToggleAudioOnly(
		sourceType: string,
		sourceId: number,
		currentAudioOnly: boolean
	) {
		const newAudioOnly = !currentAudioOnly;
		await updateAndApply(
			() =>
				api.updateVideoSourceDownloadOptions(sourceType, sourceId, {
					audio_only: newAudioOnly
				}),
			{
				successToast: () => ({
					title: '设置更新成功',
					description: newAudioOnly ? '已启用仅下载音频模式' : '已禁用仅下载音频模式'
				}),
				applyLocalUpdate: (data) => {
					updateSourceInStore(sourceType, sourceId, (source) => ({
						...source,
						audio_only: data.audio_only
					}));
				}
			}
		);
	}

	// 切换仅保留M4A设置
	async function handleToggleAudioOnlyM4aOnly(
		sourceType: string,
		sourceId: number,
		currentAudioOnlyM4aOnly: boolean
	) {
		const newAudioOnlyM4aOnly = !currentAudioOnlyM4aOnly;
		await updateAndApply(
			() =>
				api.updateVideoSourceDownloadOptions(sourceType, sourceId, {
					audio_only_m4a_only: newAudioOnlyM4aOnly
				}),
			{
				successToast: () => ({
					title: '设置更新成功',
					description: newAudioOnlyM4aOnly ? '已启用仅保留M4A模式' : '已禁用仅保留M4A模式'
				}),
				applyLocalUpdate: (data) => {
					updateSourceInStore(sourceType, sourceId, (source) => ({
						...source,
						audio_only_m4a_only: data.audio_only_m4a_only
					}));
				}
			}
		);
	}

	// 切换平铺目录设置
	async function handleToggleFlatFolder(
		sourceType: string,
		sourceId: number,
		currentFlatFolder: boolean
	) {
		const newFlatFolder = !currentFlatFolder;
		await updateAndApply(
			() =>
				api.updateVideoSourceDownloadOptions(sourceType, sourceId, {
					flat_folder: newFlatFolder
				}),
			{
				successToast: () => ({
					title: '设置更新成功',
					description: newFlatFolder ? '已启用平铺目录模式' : '已禁用平铺目录模式'
				}),
				applyLocalUpdate: (data) => {
					updateSourceInStore(sourceType, sourceId, (source) => ({
						...source,
						flat_folder: data.flat_folder
					}));
				}
			}
		);
	}

	let settingsDialogOpen = false;
	let settingsTarget: { type: VideoSourceType; id: number } | null = null;
	$: activeSettingsSource =
		settingsTarget && $videoSourceStore
			? (($videoSourceStore[settingsTarget.type] as VideoSource[] | undefined)?.find(
					(item) => item.id === settingsTarget?.id
				) ?? null)
			: null;

	function openSourceSettings(sourceType: VideoSourceType, sourceId: number) {
		settingsTarget = { type: sourceType, id: sourceId };
		settingsDialogOpen = true;
	}

	// 切换充电视频媒体下载设置
	async function handleToggleDownloadChargeVideos(
		sourceType: string,
		sourceId: number,
		currentDownloadChargeVideos: boolean
	) {
		const newDownloadChargeVideos = !currentDownloadChargeVideos;
		await updateAndApply(
			() =>
				api.updateVideoSourceDownloadOptions(sourceType, sourceId, {
					download_charge_videos: newDownloadChargeVideos
				}),
			{
				successToast: () => ({
					title: '设置更新成功',
					description: newDownloadChargeVideos ? '已启用充电视频下载' : '已禁用充电视频下载'
				}),
				applyLocalUpdate: (data) => {
					updateSourceInStore(sourceType, sourceId, (source) => ({
						...source,
						download_charge_videos: data.download_charge_videos
					}));
				}
			}
		);
	}

	// 切换动态API（仅投稿源）
	async function handleToggleDynamicApi(sourceId: number, currentUseDynamicApi: boolean) {
		const newUseDynamicApi = !currentUseDynamicApi;
		await updateAndApply(
			() =>
				api.updateVideoSourceDownloadOptions('submission', sourceId, {
					use_dynamic_api: newUseDynamicApi
				}),
			{
				successToast: () => ({
					title: '设置更新成功',
					description: newUseDynamicApi ? '已启用动态API' : '已关闭动态API'
				}),
				applyLocalUpdate: (data) => {
					updateSourceInStore('submission', sourceId, (source) => ({
						...source,
						use_dynamic_api: data.use_dynamic_api
					}));
				}
			}
		);
	}

	// 切换下载封面设置
	async function handleToggleDownloadCover(
		sourceType: string,
		sourceId: number,
		currentDownloadCover: boolean
	) {
		const newDownloadCover = !currentDownloadCover;
		await updateAndApply(
			() =>
				api.updateVideoSourceDownloadOptions(sourceType, sourceId, {
					download_cover: newDownloadCover
				}),
			{
				successToast: () => ({
					title: '设置更新成功',
					description: newDownloadCover ? '已启用本地封面下载' : '已禁用本地封面下载'
				}),
				applyLocalUpdate: (data) => {
					updateSourceInStore(sourceType, sourceId, (source) => ({
						...source,
						download_cover: data.download_cover
					}));
				}
			}
		);
	}

	// 切换生成 NFO 设置
	async function handleToggleDownloadNfo(
		sourceType: string,
		sourceId: number,
		currentDownloadNfo: boolean
	) {
		const newDownloadNfo = !currentDownloadNfo;
		await updateAndApply(
			() =>
				api.updateVideoSourceDownloadOptions(sourceType, sourceId, {
					download_nfo: newDownloadNfo
				}),
			{
				successToast: () => ({
					title: '设置更新成功',
					description: newDownloadNfo ? '已启用 NFO 元数据生成' : '已禁用 NFO 元数据生成'
				}),
				applyLocalUpdate: (data) => {
					updateSourceInStore(sourceType, sourceId, (source) => ({
						...source,
						download_nfo: data.download_nfo
					}));
				}
			}
		);
	}

	// 切换下载弹幕设置
	async function handleToggleDownloadDanmaku(
		sourceType: string,
		sourceId: number,
		currentDownloadDanmaku: boolean
	) {
		const newDownloadDanmaku = !currentDownloadDanmaku;
		await updateAndApply(
			() =>
				api.updateVideoSourceDownloadOptions(sourceType, sourceId, {
					download_danmaku: newDownloadDanmaku
				}),
			{
				successToast: () => ({
					title: '设置更新成功',
					description: newDownloadDanmaku ? '已启用弹幕下载' : '已禁用弹幕下载'
				}),
				applyLocalUpdate: (data) => {
					updateSourceInStore(sourceType, sourceId, (source) => ({
						...source,
						download_danmaku: data.download_danmaku
					}));
				}
			}
		);
	}

	// 切换下载字幕设置
	async function handleToggleDownloadSubtitle(
		sourceType: string,
		sourceId: number,
		currentDownloadSubtitle: boolean
	) {
		const newDownloadSubtitle = !currentDownloadSubtitle;
		await updateAndApply(
			() =>
				api.updateVideoSourceDownloadOptions(sourceType, sourceId, {
					download_subtitle: newDownloadSubtitle
				}),
			{
				successToast: () => ({
					title: '设置更新成功',
					description: newDownloadSubtitle ? '已启用字幕下载' : '已禁用字幕下载'
				}),
				applyLocalUpdate: (data) => {
					updateSourceInStore(sourceType, sourceId, (source) => ({
						...source,
						download_subtitle: data.download_subtitle
					}));
				}
			}
		);
	}

	async function handleToggleDownloadAiSubtitle(
		sourceType: string,
		sourceId: number,
		currentDownloadAiSubtitle: boolean
	) {
		const newDownloadAiSubtitle = !currentDownloadAiSubtitle;
		await updateAndApply(
			() =>
				api.updateVideoSourceDownloadOptions(sourceType, sourceId, {
					download_ai_subtitle: newDownloadAiSubtitle
				}),
			{
				successToast: () => ({
					title: '设置更新成功',
					description: newDownloadAiSubtitle ? '已启用 AI 字幕下载' : '已禁用 AI 字幕下载'
				}),
				applyLocalUpdate: (data) => {
					updateSourceInStore(sourceType, sourceId, (source) => ({
						...source,
						download_ai_subtitle: data.download_ai_subtitle,
						ai_subtitle_language: data.ai_subtitle_language
					}));
				}
			}
		);
	}

	async function handleUpdateAiSubtitleLanguage(
		sourceType: string,
		sourceId: number,
		language: string
	) {
		const nextLanguage = normalizeAiSubtitleLanguage(language);
		await updateAndApply(
			() =>
				api.updateVideoSourceDownloadOptions(sourceType, sourceId, {
					ai_subtitle_language: nextLanguage
				}),
			{
				successToast: () => ({
					title: '设置更新成功',
					description: `AI 字幕优先语言已设置为 ${getAiSubtitleLanguageLabel(nextLanguage)}`
				}),
				applyLocalUpdate: (data) => {
					updateSourceInStore(sourceType, sourceId, (source) => ({
						...source,
						download_ai_subtitle: data.download_ai_subtitle,
						ai_subtitle_language: data.ai_subtitle_language
					}));
				}
			}
		);
	}

	// 确认删除
	async function handleConfirmDelete(event: CustomEvent<{ deleteLocalFiles: boolean }>) {
		const { deleteLocalFiles } = event.detail;

		await updateAndApply(
			() => api.deleteVideoSource(dialogs.deleteInfo.type, dialogs.deleteInfo.id, deleteLocalFiles),
			{
				errorTitle: '删除失败',
				successToast: (data) => {
					if (isQueuedMessage(data.message)) {
						return {
							title: '删除任务已入队',
							description:
								data.message +
								(deleteLocalFiles ? '，处理完成后会同步删除本地文件' : '，本地文件将保留'),
							variant: 'info'
						};
					}

					return {
						title: '删除成功',
						description: data.message + (deleteLocalFiles ? '，本地文件已删除' : '，本地文件已保留')
					};
				},
				applyLocalUpdate: (data) => {
					if (isQueuedMessage(data.message)) {
						list.markQueuedDeletePending(
							dialogs.deleteInfo.type as VideoSourceType,
							dialogs.deleteInfo.id,
							dialogs.deleteInfo.name
						);
						return;
					}
					removeSourceFromStore(dialogs.deleteInfo.type, dialogs.deleteInfo.id);
				}
			}
		);
	}

	// 取消删除
	function handleCancelDelete() {
		dialogs.deleteOpen = false;
	}

	// 确认路径重设
	async function handleConfirmResetPath(
		event: CustomEvent<{
			new_path: string;
			apply_rename_rules?: boolean;
			clean_empty_folders?: boolean;
		}>
	) {
		const request = event.detail;

		await updateAndApply(
			() => api.resetVideoSourcePath(dialogs.resetPathInfo.type, dialogs.resetPathInfo.id, request),
			{
				errorTitle: '路径重设失败',
				successToast: (data) => ({
					title: '路径重设成功',
					description:
						data.message +
						(request.apply_rename_rules ? `，已移动 ${data.moved_files_count} 个文件` : '')
				}),
				applyLocalUpdate: (data) => {
					updateSourceInStore(dialogs.resetPathInfo.type, dialogs.resetPathInfo.id, (source) => ({
						...source,
						path: data.new_path
					}));
				}
			}
		);
	}

	// 取消路径重设
	function handleCancelResetPath() {
		dialogs.resetPathOpen = false;
	}

	// 打开投稿选择对话框
	function handleSelectSubmissionVideos(
		sourceId: number,
		upperId: number | undefined,
		upperName: string,
		selectedVideosJson: string | null | undefined
	) {
		if (!upperId) {
			toast.error('无法选择历史投稿', { description: '缺少 UP 主 ID' });
			return;
		}

		let selectedVideos: string[] = [];
		if (selectedVideosJson) {
			try {
				selectedVideos = JSON.parse(selectedVideosJson);
			} catch (e) {
				console.error('解析选中视频列表失败:', e);
			}
		}
		dialogs.submissionSelectionInfo = {
			id: sourceId,
			upperId,
			upperName,
			selectedVideos
		};
		dialogs.submissionSelectionOpen = true;
	}

	// 确认投稿选择
	async function handleConfirmSubmissionSelection(event: CustomEvent<string[]>) {
		const selectedVideos = event.detail;
		try {
			const result = await api.updateSubmissionSelectedVideos(
				dialogs.submissionSelectionInfo.id,
				selectedVideos
			);
			if (result.data.success) {
				toast.success('历史投稿选择已更新', {
					description: result.data.message
				});
				updateSourceInStore('submission', dialogs.submissionSelectionInfo.id, (source) => ({
					...source,
					selected_videos: JSON.stringify(selectedVideos)
				}));
			} else {
				toast.error('更新失败', { description: result.data.message });
			}
		} catch (error: unknown) {
			console.error('更新投稿选择失败:', error);
			toast.error('更新失败', { description: (error as Error).message });
		}
	}

	// 取消投稿选择
	function handleCancelSubmissionSelection() {
		dialogs.submissionSelectionOpen = false;
	}

	// 打开关键词过滤对话框
	function handleOpenKeywordFilter(sourceType: string, sourceId: number, sourceName: string) {
		dialogs.keywordFilterInfo = {
			type: sourceType,
			id: sourceId,
			name: sourceName
		};
		dialogs.keywordFilterOpen = true;
	}

	// 关键词保存成功
	function handleKeywordFilterSave(
		event: CustomEvent<{
			blacklistKeywords: string[];
			whitelistKeywords: string[];
			caseSensitive: boolean;
			minDurationSeconds: number | null;
			maxDurationSeconds: number | null;
			publishedAfter: string;
			publishedBefore: string;
		}>
	) {
		toast.success('关键词过滤器已更新');
		const detail = event.detail;
		updateSourceInStore(dialogs.keywordFilterInfo.type, dialogs.keywordFilterInfo.id, (source) => ({
			...source,
			blacklist_keywords: detail.blacklistKeywords,
			whitelist_keywords: detail.whitelistKeywords,
			case_sensitive: detail.caseSensitive,
			min_duration_seconds: detail.minDurationSeconds ?? undefined,
			max_duration_seconds: detail.maxDurationSeconds ?? undefined,
			published_after: detail.publishedAfter || undefined,
			published_before: detail.publishedBefore || undefined
		}));
	}

	// 取消关键词过滤
	function handleKeywordFilterCancel() {
		dialogs.keywordFilterOpen = false;
	}

	// 切换分类 Tab 时退出之前分类的批量模式
	function selectTab(nextKey: string) {
		if (nextKey === activeTab) return;
		if (bulk.modeSections[activeTab]) {
			bulk.modeSections = { ...bulk.modeSections, [activeTab]: false };
			bulk.clearSelection(activeTab);
		}
		activeTab = nextKey;
	}

	function navigateToAddSource() {
		goto(resolve('/add-source'));
	}

	function getSourcesForSection(sourceConfig: { type: VideoSourceType }): VideoSource[] {
		return $videoSourceStore?.[sourceConfig.type] ?? [];
	}

	onMount(() => {
		setBreadcrumb([{ label: '视频源管理' }]);
		list.load();
		list.startStream();
		scanConfig.load();
	});

	onDestroy(() => {
		list.stopStream();
	});
</script>

<svelte:head>
	<title>视频源管理</title>
</svelte:head>

<div class="space-y-4">
	<!-- 顶部工具栏：扫描策略摘要 + 操作按钮 -->
	<div class="flex flex-col gap-2.5 sm:flex-row sm:items-center sm:justify-between">
		<div
			class="text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-1 text-xs"
			title="分批扫描覆盖合集、收藏夹和UP主投稿源；新源优先，其余按最久未扫描顺序轮转。自适应会对长期无更新的源逐步降频。"
		>
			<span class="text-foreground font-medium">扫描策略</span>
			<span>·</span>
			<span>每轮 {Number(scanConfig.batchSize) === 0 ? '不限' : `${scanConfig.batchSize} 个`}</span>
			<span>·</span>
			<span>自适应 {scanConfig.adaptiveScan ? '已开启' : '已关闭'}</span>
			{#if scanConfig.adaptiveScan}
				<span>·</span>
				<span>最大间隔 {scanConfig.adaptiveMaxHours || '24'} 小时</span>
			{/if}
		</div>
		<div class="flex shrink-0 items-center gap-1.5">
			<Button
				size="icon"
				variant="outline"
				disabled={scanConfig.saving}
				onclick={() => scanConfig.open()}
				class="h-9 w-9 cursor-pointer"
				title="扫描策略设置（分批扫描与自适应降频）"
				aria-label="扫描策略设置"
			>
				<SlidersHorizontalIcon class="h-4 w-4" />
			</Button>
			<Button
				size="icon"
				onclick={navigateToAddSource}
				class="h-9 w-9 cursor-pointer"
				title="添加视频源"
				aria-label="添加视频源"
			>
				<PlusIcon class="h-4 w-4" />
			</Button>
		</div>
	</div>

	<div>
		{#if list.loading}
			<Loading />
		{:else}
			<Card class="gap-0 overflow-hidden py-0">
				<div
					class="bg-muted/30 flex items-center justify-between gap-2 overflow-x-auto border-b px-3 py-2"
				>
					<div class="flex items-center gap-1" role="tablist" aria-label="视频源分类">
						{#each sourceEntries as [tabKey, tabConfig] (tabKey)}
							{@const count = $videoSourceStore?.[tabConfig.type]?.length ?? 0}
							{@const isActive = activeTab === tabKey}
							<button
								type="button"
								role="tab"
								aria-selected={isActive}
								onclick={() => selectTab(tabKey)}
								class="flex shrink-0 cursor-pointer items-center gap-1.5 rounded-md px-3 py-1.5 text-sm font-medium transition-colors {isActive
									? 'bg-background text-foreground ring-border shadow-xs ring-1'
									: 'text-muted-foreground hover:bg-background/60 hover:text-foreground'}"
							>
								<tabConfig.icon class="h-4 w-4" />
								<span>{tabConfig.title}</span>
								<span
									class="rounded-full px-1.5 py-0.5 text-[11px] leading-none tabular-nums {isActive
										? 'bg-primary/15 text-primary'
										: count > 0
											? 'bg-muted text-foreground'
											: 'bg-muted/70 text-muted-foreground'}"
								>
									{count}
								</span>
							</button>
						{/each}
					</div>

					{#if activeEntry}
						{@const [tabSectionKey, tabSectionCfg] = activeEntry}
						{@const tabSources = getSourcesForSection(tabSectionCfg)}
						{@const inBulkMode = bulk.modeSections[tabSectionKey] === true}
						{#if tabSources.length > 1 || inBulkMode}
							<Button
								size="icon"
								variant={inBulkMode ? 'secondary' : 'ghost'}
								class="h-8 w-8 shrink-0 cursor-pointer"
								disabled={bulk.updating}
								title={inBulkMode ? '退出批量操作' : '批量启用/禁用'}
								aria-label={inBulkMode ? '退出批量操作' : '批量操作'}
								onclick={() => bulk.toggleBulkMode(tabSectionKey)}
							>
								{#if inBulkMode}
									<XIcon class="h-4 w-4" />
								{:else}
									<ListChecksIcon class="h-4 w-4" />
								{/if}
							</Button>
						{/if}
					{/if}
				</div>

				{#if activeEntry}
					{@const [sourceKey, sourceConfig] = activeEntry}
					{@const sources = getSourcesForSection(sourceConfig)}
					<CardContent class="p-4">
						{#if sources && sources.length > 0}
							{@const bulkMode = bulk.modeSections[sourceKey] === true}
							{@const selectedSet = bulk.selectedIds[sourceKey] ?? new SvelteSet<number>()}

							{#if bulkMode}
								<div
									class="bg-muted/30 mb-3 flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-2"
								>
									<span class="text-muted-foreground text-xs tabular-nums">
										已选 {selectedSet.size} / {sources.length}
									</span>

									<div class="flex flex-wrap items-center gap-1.5">
										<SelectAllButton
											disabled={bulk.updating}
											onclick={() => bulk.selectAll(sourceKey, sources)}
											className="text-xs h-7"
										/>
										<Button
											size="sm"
											variant="outline"
											class="h-7 text-xs"
											disabled={bulk.updating || selectedSet.size === 0}
											onclick={() => bulk.clearAll(sourceKey)}
										>
											清空
										</Button>
										<Button
											size="sm"
											class="h-7 text-xs"
											disabled={bulk.updating || selectedSet.size === 0}
											onclick={() => bulk.setEnabled(sourceKey, sourceConfig.type, true)}
										>
											批量启用
										</Button>
										<Button
											size="sm"
											variant="secondary"
											class="h-7 text-xs"
											disabled={bulk.updating || selectedSet.size === 0}
											onclick={() => bulk.setEnabled(sourceKey, sourceConfig.type, false)}
										>
											批量禁用
										</Button>
									</div>
								</div>
							{/if}

							<div class="space-y-2.5">
								{#each sources as source (source.id)}
									<div
										class="hover:bg-muted/20 flex {isMobileQuery.current
											? 'flex-col gap-3'
											: 'flex-row items-center justify-between gap-4'} rounded-xl border px-4 py-3 transition-colors"
									>
										{#if bulkMode}
											<label class="flex items-center {isMobileQuery.current ? 'self-start' : ''}">
												<input
													type="checkbox"
													checked={selectedSet.has(source.id)}
													disabled={bulk.updating}
													onchange={() => bulk.toggleSelect(sourceKey, source.id)}
													class="h-4 w-4 rounded"
												/>
											</label>
										{/if}
										<div class="min-w-0 flex-1 space-y-1.5">
											<!-- 第 1 行：名称 + 语义状态 + 最新视频时间 -->
											<div class="flex flex-wrap items-center gap-2">
												<span class="truncate text-sm font-semibold">{source.name}</span>
												<Badge
													variant={source.enabled ? 'default' : 'secondary'}
													class="h-5 px-1.5 text-[11px] {source.enabled
														? 'bg-emerald-600 text-white hover:bg-emerald-600'
														: ''}"
												>
													{source.enabled ? '已启用' : '已禁用'}
												</Badge>
												{#if source.latest_row_at && normalizeBeijingDateTime(source.latest_row_at)}
													<Badge
														variant="outline"
														class="h-5 px-1.5 text-[11px] font-normal tabular-nums {getLatestVideoTimeBadgeClass(
															source.latest_row_at
														)}"
														title="最新发现视频的发布时间（7 天内绿 / 30 天内黄 / 30 天以上红）"
													>
														最新 {formatLatestVideoTime(source.latest_row_at)}
													</Badge>
												{/if}
											</div>

											<!-- 第 2 行：保存路径 + 源 ID（合并为一行紧凑元数据） -->
											<div
												class="text-muted-foreground flex flex-wrap items-center gap-x-3 gap-y-1 text-xs"
											>
												<span
													class="flex max-w-md items-center gap-1 truncate font-mono"
													title={source.path}
												>
													<FolderIcon class="h-3.5 w-3.5 shrink-0 opacity-70" />
													<span class="truncate">{source.path || '未设置路径'}</span>
												</span>
												{#if sourceConfig.type === 'favorite' && source.f_id}
													<span class="tabular-nums">FID {source.f_id}</span>
												{:else if sourceConfig.type === 'collection' && source.s_id}
													<span class="tabular-nums">
														合集 {source.s_id}{#if source.m_id}
															· UID {source.m_id}{/if}
													</span>
												{:else if sourceConfig.type === 'submission' && source.upper_id}
													<span class="tabular-nums">UID {source.upper_id}</span>
													{#if source.selected_videos}
														{@const selectedCount = (() => {
															try {
																return JSON.parse(source.selected_videos).length;
															} catch {
																return 0;
															}
														})()}
														{#if selectedCount > 0}
															<span class="text-primary">已选 {selectedCount} 个历史投稿</span>
														{/if}
													{/if}
												{:else if sourceConfig.type === 'bangumi' || sourceConfig.type === 'pugv'}
													{#if source.season_id}
														<span class="tabular-nums">
															{sourceConfig.type === 'pugv' ? '课程' : '季度'}
															{source.season_id}
														</span>
													{/if}
													{#if source.selected_seasons?.length}
														<span class="tabular-nums">
															已选季度 {source.selected_seasons.join(', ')}
														</span>
													{/if}
													{#if source.media_id}
														<span class="tabular-nums">Media {source.media_id}</span>
													{/if}
												{/if}
											</div>

											<!-- 第 3 行：状态徽章 -->
											<VideoSourceStatusBadges {source} {getAiSubtitleLanguageLabel} />
										</div>

										<div class="flex shrink-0 items-center justify-end gap-1 sm:ml-4">
											<!-- 启用/禁用 -->
											<Button
												size="sm"
												variant="ghost"
												onclick={() =>
													handleToggleEnabled(
														sourceConfig.type,
														source.id,
														source.enabled,
														source.name
													)}
												title={source.enabled ? '禁用' : '启用'}
												class="h-8 w-8 p-0"
											>
												<PowerIcon
													class="h-4 w-4 {source.enabled ? 'text-green-600' : 'text-gray-400'}"
												/>
											</Button>

											<!-- 源设置（收纳所有下载/扫描/过滤选项） -->
											<Button
												size="sm"
												variant="ghost"
												onclick={() => openSourceSettings(sourceConfig.type, source.id)}
												title="源设置"
												class="h-8 w-8 p-0"
											>
												<SettingsIcon class="text-muted-foreground h-4 w-4" />
											</Button>

											<!-- 删除 -->
											<Button
												size="sm"
												variant="ghost"
												onclick={() =>
													handleDeleteSource(sourceConfig.type, source.id, source.name)}
												title="删除"
												class="h-8 w-8 p-0"
											>
												<TrashIcon class="text-destructive h-4 w-4" />
											</Button>
										</div>
									</div>
								{/each}
							</div>
						{:else}
							<EmptyState
								icon={sourceConfig.icon}
								title={`暂无${sourceConfig.title}`}
								description={sourceConfig.type === 'favorite'
									? '还没有添加任何收藏夹订阅'
									: sourceConfig.type === 'collection'
										? '还没有添加任何合集或列表订阅'
										: sourceConfig.type === 'submission'
											? '还没有添加任何UP主投稿订阅'
											: sourceConfig.type === 'bangumi'
												? '还没有添加任何番剧订阅'
												: sourceConfig.type === 'pugv'
													? '还没有添加任何课程订阅'
													: '还没有添加稍后再看订阅'}
								class="py-8"
							>
								{#snippet actions()}
									<Button size="sm" variant="outline" onclick={() => navigateToAddSource()}>
										<PlusIcon class="mr-2 h-4 w-4" />
										添加{sourceConfig.title}
									</Button>
								{/snippet}
							</EmptyState>
						{/if}
					</CardContent>
				{/if}
			</Card>
		{/if}
	</div>
</div>

<!-- 统一源设置对话框 -->
<SourceSettingsDialog
	bind:open={settingsDialogOpen}
	sourceType={settingsTarget?.type ?? ''}
	source={activeSettingsSource}
	aiSubtitleLanguageOptions={AI_SUBTITLE_LANGUAGE_OPTIONS}
	{normalizeAiSubtitleLanguage}
	retryingCharge={settingsTarget
		? retryingChargeVideoSources.has(`${settingsTarget.type}:${settingsTarget.id}`)
		: false}
	onToggleAudioOnly={() => {
		if (settingsTarget && activeSettingsSource) {
			handleToggleAudioOnly(
				settingsTarget.type,
				activeSettingsSource.id,
				activeSettingsSource.audio_only ?? false
			);
		}
	}}
	onToggleAudioOnlyM4aOnly={() => {
		if (settingsTarget && activeSettingsSource) {
			handleToggleAudioOnlyM4aOnly(
				settingsTarget.type,
				activeSettingsSource.id,
				activeSettingsSource.audio_only_m4a_only ?? false
			);
		}
	}}
	onToggleDownloadCover={() => {
		if (settingsTarget && activeSettingsSource) {
			handleToggleDownloadCover(
				settingsTarget.type,
				activeSettingsSource.id,
				activeSettingsSource.download_cover ?? true
			);
		}
	}}
	onToggleDownloadNfo={() => {
		if (settingsTarget && activeSettingsSource) {
			handleToggleDownloadNfo(
				settingsTarget.type,
				activeSettingsSource.id,
				activeSettingsSource.download_nfo ?? true
			);
		}
	}}
	onToggleDownloadDanmaku={() => {
		if (settingsTarget && activeSettingsSource) {
			handleToggleDownloadDanmaku(
				settingsTarget.type,
				activeSettingsSource.id,
				activeSettingsSource.download_danmaku ?? true
			);
		}
	}}
	onToggleDownloadSubtitle={() => {
		if (settingsTarget && activeSettingsSource) {
			handleToggleDownloadSubtitle(
				settingsTarget.type,
				activeSettingsSource.id,
				activeSettingsSource.download_subtitle ?? true
			);
		}
	}}
	onToggleDownloadAiSubtitle={() => {
		if (settingsTarget && activeSettingsSource) {
			handleToggleDownloadAiSubtitle(
				settingsTarget.type,
				activeSettingsSource.id,
				activeSettingsSource.download_ai_subtitle ?? true
			);
		}
	}}
	onChangeAiSubtitleLanguage={(language) => {
		if (settingsTarget && activeSettingsSource) {
			handleUpdateAiSubtitleLanguage(settingsTarget.type, activeSettingsSource.id, language);
		}
	}}
	onToggleFlatFolder={() => {
		if (settingsTarget && activeSettingsSource) {
			handleToggleFlatFolder(
				settingsTarget.type,
				activeSettingsSource.id,
				activeSettingsSource.flat_folder ?? false
			);
		}
	}}
	onToggleDownloadChargeVideos={() => {
		if (settingsTarget && activeSettingsSource) {
			handleToggleDownloadChargeVideos(
				settingsTarget.type,
				activeSettingsSource.id,
				activeSettingsSource.download_charge_videos ?? true
			);
		}
	}}
	onToggleDynamicApi={() => {
		if (activeSettingsSource) {
			handleToggleDynamicApi(
				activeSettingsSource.id,
				activeSettingsSource.use_dynamic_api ?? false
			);
		}
	}}
	onToggleScanDeleted={() => {
		if (settingsTarget && activeSettingsSource) {
			handleToggleScanDeleted(
				settingsTarget.type,
				activeSettingsSource.id,
				activeSettingsSource.scan_deleted_videos
			);
		}
	}}
	onToggleScanDeletedOnce={() => {
		if (settingsTarget && activeSettingsSource) {
			handleToggleScanDeletedOnce(
				settingsTarget.type,
				activeSettingsSource.id,
				activeSettingsSource.scan_deleted_videos_once
			);
		}
	}}
	onOpenFilterOption={() => {
		if (settingsTarget && activeSettingsSource) {
			filterOptionStore.open(settingsTarget.type, activeSettingsSource);
		}
	}}
	onOpenKeywordFilter={() => {
		if (settingsTarget && activeSettingsSource) {
			handleOpenKeywordFilter(
				settingsTarget.type,
				activeSettingsSource.id,
				activeSettingsSource.name
			);
		}
	}}
	onOpenResetPath={() => {
		if (settingsTarget && activeSettingsSource) {
			handleResetPath(
				settingsTarget.type,
				activeSettingsSource.id,
				activeSettingsSource.name,
				activeSettingsSource.path
			);
		}
	}}
	onOpenSubmissionSelection={() => {
		if (activeSettingsSource) {
			handleSelectSubmissionVideos(
				activeSettingsSource.id,
				activeSettingsSource.upper_id,
				activeSettingsSource.name,
				activeSettingsSource.selected_videos
			);
		}
	}}
	onRetryChargeVideos={() => {
		if (settingsTarget && activeSettingsSource) {
			handleRetryChargeVideos(settingsTarget.type, activeSettingsSource.id);
		}
	}}
/>

<!-- B站源扫描优化弹窗 -->
<SubmissionScanConfigDialog
	bind:open={scanConfig.dialogOpen}
	bind:batchSize={scanConfig.batchSize}
	bind:adaptiveScan={scanConfig.adaptiveScan}
	bind:adaptiveMaxHours={scanConfig.adaptiveMaxHours}
	loading={scanConfig.loading}
	saving={scanConfig.saving}
	onReload={() => scanConfig.load()}
	onSave={() => scanConfig.save()}
/>

<!-- 源级流过滤/码率设置对话框 -->
<SourceFilterOptionDialog
	bind:open={filterOptionStore.dialogOpen}
	sourceName={filterOptionStore.info.name}
	bind:inheritGlobal={filterOptionStore.inheritGlobal}
	bind:filterOptionDraft={filterOptionStore.draft}
	saving={filterOptionStore.saving}
	onSave={() => filterOptionStore.save()}
/>

<!-- 删除确认对话框 -->
<DeleteVideoSourceDialog
	bind:isOpen={dialogs.deleteOpen}
	sourceName={dialogs.deleteInfo.name}
	sourceType={dialogs.deleteInfo.type}
	on:confirm={handleConfirmDelete}
	on:cancel={handleCancelDelete}
/>

<!-- 路径重设对话框 -->
<ResetPathDialog
	bind:isOpen={dialogs.resetPathOpen}
	sourceName={dialogs.resetPathInfo.name}
	sourceType={dialogs.resetPathInfo.type}
	currentPath={dialogs.resetPathInfo.currentPath}
	on:confirm={handleConfirmResetPath}
	on:cancel={handleCancelResetPath}
/>

<!-- 投稿选择对话框 -->
<SubmissionSelectionDialog
	bind:isOpen={dialogs.submissionSelectionOpen}
	sourceId={dialogs.submissionSelectionInfo.id}
	upperId={dialogs.submissionSelectionInfo.upperId}
	upperName={dialogs.submissionSelectionInfo.upperName}
	initialSelectedVideos={dialogs.submissionSelectionInfo.selectedVideos}
	on:confirm={handleConfirmSubmissionSelection}
	on:cancel={handleCancelSubmissionSelection}
/>

<!-- 关键词过滤对话框 -->
<KeywordFilterDialog
	bind:isOpen={dialogs.keywordFilterOpen}
	sourceName={dialogs.keywordFilterInfo.name}
	sourceType={dialogs.keywordFilterInfo.type}
	sourceId={dialogs.keywordFilterInfo.id}
	on:save={handleKeywordFilterSave}
	on:cancel={handleKeywordFilterCancel}
/>
