<script lang="ts">
	import { onMount, onDestroy } from 'svelte';
	import { Card, CardContent, CardHeader, CardTitle } from '$lib/components/ui/card/index.js';
	import { Progress } from '$lib/components/ui/progress/index.js';
	import { Badge } from '$lib/components/ui/badge/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import * as Dialog from '$lib/components/ui/dialog/index.js';
	import { setBreadcrumb } from '$lib/stores/breadcrumb';
	import { resolve } from '$lib/router';
	import { toast } from 'svelte-sonner';
	import api from '$lib/api';
	import { wsManager } from '$lib/ws';
	import { runRequest } from '$lib/utils/request.js';
	import { formatTimestampOrFallback } from '$lib/utils/timezone';
	import type {
		DashBoardResponse,
		SysInfo,
		TaskStatus,
		TaskControlStatusResponse,
		LatestIngestItem,
		DownloadProgressItem
	} from '$lib/types';
	import AuthLogin from '$lib/components/auth-login.svelte';
	import InitialSetup from '$lib/components/initial-setup.svelte';
	import EmptyState from '$lib/components/empty-state.svelte';
	import Loading from '$lib/components/ui/Loading.svelte';

	// 图标导入
	import CloudDownloadIcon from '@lucide/svelte/icons/cloud-download';
	import DatabaseIcon from '@lucide/svelte/icons/database';
	import HeartIcon from '@lucide/svelte/icons/heart';
	import FolderIcon from '@lucide/svelte/icons/folder';
	import UserIcon from '@lucide/svelte/icons/user';
	import ClockIcon from '@lucide/svelte/icons/clock';
	import VideoIcon from '@lucide/svelte/icons/video';
	import TvIcon from '@lucide/svelte/icons/tv';
	import GraduationCapIcon from '@lucide/svelte/icons/graduation-cap';
	import HardDriveIcon from '@lucide/svelte/icons/hard-drive';
	import CpuIcon from '@lucide/svelte/icons/cpu';
	import MemoryStickIcon from '@lucide/svelte/icons/memory-stick';
	import PlayIcon from '@lucide/svelte/icons/play';
	import CheckCircleIcon from '@lucide/svelte/icons/check-circle';
	import PauseIcon from '@lucide/svelte/icons/pause';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import XCircleIcon from '@lucide/svelte/icons/x-circle';
	import Trash2Icon from '@lucide/svelte/icons/trash-2';
	import MoreHorizontalIcon from '@lucide/svelte/icons/more-horizontal';

	// 认证状态
	let isAuthenticated = false;
	let needsInitialSetup = false;
	let checkingSetup = true;

	let dashboardData: DashBoardResponse | null = null;
	let sysInfo: SysInfo | null = null;
	let taskStatus: TaskStatus | null = null;
	let taskControlStatus: TaskControlStatusResponse | null = null;
	let latestIngests: LatestIngestItem[] = [];
	let loading = false;
	let loadingTaskControl = false;
	let loadingLatestIngests = false;
	let loadingTaskRefresh = false;
	let showDownloadsSheet = false;
	type IngestView = 'latest' | 'recent';
	let ingestView: IngestView = 'latest';
	let unsubscribeSysInfo: (() => void) | null = null;
	let unsubscribeTasks: (() => void) | null = null;
	let unsubscribeDownloads: (() => void) | null = null;
	let downloads: DownloadProgressItem[] = [];

	function formatBytes(bytes: number): string {
		if (bytes === 0) return '0 B';
		const k = 1024;
		const sizes = ['B', 'KB', 'MB', 'GB', 'TB'];
		const i = Math.floor(Math.log(bytes) / Math.log(k));
		return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i];
	}

	function formatCpu(cpu: number): string {
		return `${cpu.toFixed(1)}%`;
	}

	function formatSpeed(bps: number | null): string {
		if (!bps || bps <= 0) return '-';
		const mbps = bps / 1024 / 1024;
		if (mbps >= 1) return `${mbps.toFixed(2)} MB/s`;
		const kbps = bps / 1024;
		return `${kbps.toFixed(0)} KB/s`;
	}

	const BEIJING_TIMEZONE = 'Asia/Shanghai';

	// 统一按北京时间显示（24小时制）
	function formatTime(timeStr: string | null | undefined): string {
		return formatTimestampOrFallback(timeStr, BEIJING_TIMEZONE, 'time', timeStr ?? '-');
	}

	function formatShortDay(day: string): string {
		// 支持 YYYY-MM-DD -> MM-DD
		const parts = day.split('-');
		if (parts.length === 3) return `${parts[1]}-${parts[2]}`;
		return day;
	}

	function extractSeriesNameFromPath(path: string): string {
		if (!path) return '番剧';
		const parts = path.replace(/\\/g, '/').split('/');
		for (let i = parts.length - 1; i >= 0; i--) {
			const part = parts[i].trim();
			if (part && !part.includes('.')) {
				return part;
			}
		}
		return '番剧';
	}

	function getDisplaySeriesName(item: LatestIngestItem): string {
		if (item.series_name) {
			return item.series_name;
		}
		return extractSeriesNameFromPath(item.path);
	}

	function handleLoginSuccess() {
		isAuthenticated = true;
		loadInitialData();
	}

	function handleSetupComplete() {
		needsInitialSetup = false;
		checkingSetup = true;
		checkInitialSetup().then(() => {
			if (isAuthenticated) {
				window.dispatchEvent(new CustomEvent('login-success'));
			}
		});
	}

	async function checkInitialSetup() {
		try {
			const storedToken = localStorage.getItem('auth_token');

			if (!storedToken) {
				try {
					const setupCheck = await api.checkInitialSetup();
					if (setupCheck.data.needs_setup) {
						needsInitialSetup = true;
					} else {
						needsInitialSetup = false;
						isAuthenticated = false;
					}
				} catch {
					needsInitialSetup = true;
				}
				checkingSetup = false;
				return;
			}

			api.setAuthToken(storedToken);
			try {
				await api.getVideoSources();
				isAuthenticated = true;
				loadInitialData();
			} catch {
				localStorage.removeItem('auth_token');
				api.setAuthToken('');

				try {
					const setupCheck = await api.checkInitialSetup();
					if (setupCheck.data.needs_setup) {
						needsInitialSetup = true;
					} else {
						needsInitialSetup = false;
						isAuthenticated = false;
					}
				} catch {
					needsInitialSetup = false;
					isAuthenticated = false;
				}
			}
		} catch (error) {
			console.error('检查初始设置失败:', error);
			needsInitialSetup = false;
			isAuthenticated = false;
		} finally {
			checkingSetup = false;
		}
	}

	async function loadDashboard() {
		const response = await runRequest(() => api.getDashboard(), {
			setLoading: (value) => (loading = value),
			context: '加载仪表盘数据失败'
		});
		if (!response) return;
		dashboardData = response.data;
	}

	function getIngestViewTitle(view: IngestView = ingestView): string {
		return view === 'latest' ? '最新入库' : '最近处理';
	}

	async function loadIngests(view: IngestView = ingestView) {
		ingestView = view;
		const request =
			view === 'latest'
				? () => api.getLatestIngests(10, 'all')
				: () => api.getRecentIngests(10, 'all');
		const response = await runRequest(request, {
			setLoading: (value) => (loadingLatestIngests = value),
			context: `加载${getIngestViewTitle(view)}失败`
		});
		if (!response) return;
		latestIngests = response.data.items || [];
	}

	async function loadTaskControlStatus() {
		try {
			const response = await api.getTaskControlStatus();
			taskControlStatus = response.data;
		} catch (error) {
			console.error('获取任务控制状态失败:', error);
		}
	}

	async function pauseAllTasks() {
		if (loadingTaskControl) return;

		const response = await runRequest(() => api.pauseScanning(), {
			setLoading: (value) => (loadingTaskControl = value),
			context: '暂停任务失败'
		});
		if (!response) return;

		if (response.data.success) {
			toast.success(response.data.message);
			await loadTaskControlStatus();
		} else {
			toast.error('暂停任务失败', { description: response.data.message });
		}
	}

	async function resumeAllTasks() {
		if (loadingTaskControl) return;

		const response = await runRequest(() => api.resumeScanning(), {
			setLoading: (value) => (loadingTaskControl = value),
			context: '恢复任务失败'
		});
		if (!response) return;

		if (response.data.success) {
			toast.success(response.data.message);
			await loadTaskControlStatus();
		} else {
			toast.error('恢复任务失败', { description: response.data.message });
		}
	}

	async function refreshTasks() {
		if (loadingTaskRefresh) return;

		const response = await runRequest(() => api.refreshScanning(), {
			setLoading: (value) => (loadingTaskRefresh = value),
			context: '任务刷新失败'
		});
		if (!response) return;

		if (response.data.success) {
			toast.success(response.data.message);
			await loadTaskControlStatus();
			await loadDashboard();
			await loadIngests();
		} else {
			toast.error('任务刷新失败', { description: response.data.message });
		}
	}

	async function loadInitialData() {
		subscribeLiveStatus();
		await loadTaskControlStatus();
		await loadDashboard();
		await loadIngests('latest');
		await loadDownloads();
	}

	function downloadPercent(item: DownloadProgressItem): number {
		if (item.total_bytes <= 0) return 0;
		return Math.min(100, Math.round((item.downloaded_bytes / item.total_bytes) * 100));
	}

	$: primaryDownload = downloads.length > 0 ? downloads[0] : null;

	function formatEta(seconds: number): string {
		if (seconds < 60) return `${seconds} 秒`;
		const minutes = Math.floor(seconds / 60);
		const secs = seconds % 60;
		if (minutes < 60) return `${minutes} 分${secs > 0 ? ` ${secs} 秒` : ''}`;
		const hours = Math.floor(minutes / 60);
		return `${hours} 小时${minutes % 60 > 0 ? ` ${minutes % 60} 分` : ''}`;
	}

	async function loadDownloads() {
		try {
			const response = await api.getDownloadsProgress();
			downloads = response.data || [];
		} catch (error) {
			console.error('加载下载进度失败:', error);
		}
	}

	let mounted = false;

	function subscribeLiveStatus() {
		if (!mounted || unsubscribeSysInfo) return;
		unsubscribeSysInfo = wsManager.subscribeToSysInfo((data) => {
			sysInfo = data;
		});
		unsubscribeTasks = wsManager.subscribeToTasks((data: TaskStatus) => {
			taskStatus = data;
		});
		unsubscribeDownloads = wsManager.subscribeToDownloads((data: DownloadProgressItem[]) => {
			downloads = data;
		});
	}

	onMount(() => {
		mounted = true;
		setBreadcrumb([{ label: '首页' }]);
		checkInitialSetup();
	});

	onDestroy(() => {
		mounted = false;
		if (unsubscribeSysInfo) {
			unsubscribeSysInfo();
			unsubscribeSysInfo = null;
		}
		if (unsubscribeTasks) {
			unsubscribeTasks();
			unsubscribeTasks = null;
		}
		if (unsubscribeDownloads) {
			unsubscribeDownloads();
			unsubscribeDownloads = null;
		}
	});

	$: diskUsagePercent =
		sysInfo && sysInfo.total_disk > 0
			? Math.min(
					100,
					Math.max(0, ((sysInfo.total_disk - sysInfo.available_disk) / sysInfo.total_disk) * 100)
				)
			: 0;
	$: memoryUsagePercent =
		sysInfo && sysInfo.total_memory > 0
			? Math.min(100, Math.max(0, (sysInfo.used_memory / sysInfo.total_memory) * 100))
			: 0;
	$: cpuUsagePercent = sysInfo ? Math.min(100, Math.max(0, sysInfo.used_cpu)) : 0;

	$: isPaused = Boolean(taskControlStatus?.is_paused);
	$: isScanning = Boolean(taskStatus?.is_running || dashboardData?.monitoring_status.is_scanning);
	$: lastScanTime = taskStatus?.last_finish || dashboardData?.monitoring_status.last_scan_time;
	$: nextScanTime = taskStatus?.next_run || dashboardData?.monitoring_status.next_scan_time;

	$: sourceSummary = dashboardData
		? [
				{
					label: '收藏夹',
					icon: HeartIcon,
					enabled: dashboardData.enabled_favorites,
					total: dashboardData.total_favorites
				},
				{
					label: '合集',
					icon: FolderIcon,
					enabled: dashboardData.enabled_collections,
					total: dashboardData.total_collections
				},
				{
					label: '投稿',
					icon: UserIcon,
					enabled: dashboardData.enabled_submissions,
					total: dashboardData.total_submissions
				},
				{
					label: '稍后再看',
					icon: ClockIcon,
					enabled: dashboardData.enable_watch_later ? dashboardData.total_watch_later : 0,
					total: dashboardData.total_watch_later
				},
				{
					label: '番剧',
					icon: TvIcon,
					enabled: dashboardData.enabled_bangumi,
					total: dashboardData.total_bangumi
				},
				{
					label: '课程',
					icon: GraduationCapIcon,
					enabled: dashboardData.enabled_pugv,
					total: dashboardData.total_pugv
				}
			]
		: [];

	$: dayStats = dashboardData?.videos_by_day ?? [];
	$: totalWeekVideos = dayStats.reduce((sum, item) => sum + item.cnt, 0);
	$: maxDayVideos = Math.max(1, ...dayStats.map((item) => item.cnt));
</script>

<svelte:head>
	<title>首页</title>
</svelte:head>

{#if checkingSetup}
	<div class="bg-background flex min-h-screen items-center justify-center">
		<div class="text-center">
			<div class="text-foreground mb-4 text-lg">正在检查系统状态...</div>
			<div class="text-muted-foreground text-sm">请稍候</div>
		</div>
	</div>
{:else if needsInitialSetup}
	<InitialSetup on:setup-complete={handleSetupComplete} />
{:else if !isAuthenticated}
	<AuthLogin on:login-success={handleLoginSuccess} />
{:else}
	<div class="space-y-3.5">
		{#if loading && !dashboardData}
			<Loading />
		{:else}
			<!-- 顶部唯一运行状态栏 -->
			<div
				class="bg-card flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-2.5 shadow-sm"
			>
				<div class="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-xs">
					<div class="flex items-center gap-2">
						<span
							class="h-2 w-2 rounded-full {isPaused
								? 'bg-destructive'
								: isScanning
									? 'bg-primary animate-pulse'
									: 'bg-emerald-500'}"
						></span>
						<span class="text-foreground text-sm font-medium">
							{isPaused ? '任务已暂停' : isScanning ? '正在扫描中' : '运行正常 · 等待下次扫描'}
						</span>
					</div>
					<div class="text-muted-foreground flex items-center gap-3 tabular-nums">
						<span
							>上次 <strong class="text-foreground/90 font-medium"
								>{formatTime(lastScanTime)}</strong
							></span
						>
						<span class="opacity-40">·</span>
						<span
							>下次 <strong class="text-foreground/90 font-medium"
								>{formatTime(nextScanTime)}</strong
							></span
						>
					</div>
				</div>

				<div class="flex items-center gap-1.5">
					{#if taskControlStatus}
						<Button
							size="icon"
							variant={isPaused ? 'default' : 'outline'}
							onclick={isPaused ? resumeAllTasks : pauseAllTasks}
							disabled={loadingTaskControl}
							class="h-8 w-8 cursor-pointer {isPaused
								? ''
								: 'hover:border-destructive/50 hover:text-destructive'}"
							title={isPaused ? '恢复扫描与下载任务' : '暂停扫描与下载任务'}
							aria-label={isPaused ? '恢复任务' : '暂停任务'}
						>
							{#if loadingTaskControl}
								<LoaderCircleIcon class="h-4 w-4 animate-spin" />
							{:else if isPaused}
								<PlayIcon class="h-4 w-4" />
							{:else}
								<PauseIcon class="h-4 w-4" />
							{/if}
						</Button>
					{/if}
					<Button
						size="icon"
						variant="outline"
						onclick={refreshTasks}
						disabled={loadingTaskRefresh}
						class="h-8 w-8 cursor-pointer"
						title="立即触发新一轮扫描并刷新"
						aria-label="立即扫描"
					>
						<RefreshCwIcon class="h-4 w-4 {loadingTaskRefresh ? 'animate-spin' : ''}" />
					</Button>
				</div>
			</div>

			<!-- 第一行：3 列等宽核心指标卡 -->
			<div class="grid gap-3 md:grid-cols-3">
				<!-- 1. 系统资源 -->
				<Card class="gap-3 py-4">
					<CardHeader class="flex flex-row items-center justify-between space-y-0 px-4">
						<CardTitle class="text-sm font-medium">系统资源</CardTitle>
						<HardDriveIcon class="text-muted-foreground h-4 w-4" />
					</CardHeader>
					<CardContent class="px-4">
						{#if sysInfo}
							<div class="space-y-3">
								<div class="space-y-1.5">
									<div class="flex items-baseline justify-between gap-2">
										<div class="text-lg font-bold tabular-nums">
											{formatBytes(sysInfo.available_disk)} 可用
										</div>
										<div class="text-muted-foreground text-xs tabular-nums">
											{diskUsagePercent.toFixed(1)}% / {formatBytes(sysInfo.total_disk)}
										</div>
									</div>
									<Progress value={diskUsagePercent} class="h-1.5" />
								</div>

								<div class="grid grid-cols-2 gap-3 border-t pt-2.5">
									<div class="space-y-1" title="进程占用 {formatBytes(sysInfo.process_memory)}">
										<div class="flex items-center justify-between text-xs">
											<span class="text-muted-foreground flex items-center gap-1">
												<MemoryStickIcon class="h-3.5 w-3.5" />
												内存
											</span>
											<span class="font-medium tabular-nums">{memoryUsagePercent.toFixed(1)}%</span>
										</div>
										<Progress value={memoryUsagePercent} class="h-1.5" />
										<div class="text-muted-foreground truncate text-[11px] tabular-nums">
											{formatBytes(sysInfo.used_memory)} / {formatBytes(sysInfo.total_memory)}
										</div>
									</div>

									<div class="space-y-1">
										<div class="flex items-center justify-between text-xs">
											<span class="text-muted-foreground flex items-center gap-1">
												<CpuIcon class="h-3.5 w-3.5" />
												CPU
											</span>
											<span class="font-medium tabular-nums">{formatCpu(sysInfo.used_cpu)}</span>
										</div>
										<Progress value={cpuUsagePercent} class="h-1.5" />
										<div class="text-muted-foreground truncate text-[11px] tabular-nums">
											进程 {formatCpu(sysInfo.process_cpu)}
										</div>
									</div>
								</div>
							</div>
						{:else}
							<Loading size="sm" align="start" textClass="text-sm" />
						{/if}
					</CardContent>
				</Card>

				<!-- 2. 监听源分布 -->
				<Card class="gap-3 py-4">
					<CardHeader class="flex flex-row items-center justify-between space-y-0 px-4">
						<CardTitle class="text-sm font-medium">监听源</CardTitle>
						<div class="flex items-center gap-1.5">
							{#if dashboardData}
								<a href={resolve('/video-sources')} class="hover:opacity-80">
									<Badge variant="secondary" class="h-5 px-2 text-xs tabular-nums">
										{dashboardData.monitoring_status.active_sources} / {dashboardData
											.monitoring_status.total_sources}
									</Badge>
								</a>
							{/if}
							<DatabaseIcon class="text-muted-foreground h-4 w-4" />
						</div>
					</CardHeader>
					<CardContent class="px-4">
						{#if dashboardData}
							<div class="grid grid-cols-2 gap-2">
								{#each sourceSummary as item (item.label)}
									{@const active = item.enabled > 0}
									<a
										href={resolve('/video-sources')}
										class="flex items-center justify-between rounded-lg border px-2.5 py-1.5 text-xs transition-colors {active
											? 'border-primary/25 bg-accent/55 text-foreground font-medium'
											: 'bg-muted/20 text-muted-foreground hover:bg-muted/40 opacity-65'}"
									>
										<span class="flex items-center gap-1.5 truncate">
											<svelte:component this={item.icon} class="h-3.5 w-3.5 shrink-0" />
											<span class="truncate">{item.label}</span>
										</span>
										<span class="shrink-0 font-mono text-[11px] tabular-nums">
											{item.enabled}/{item.total}
										</span>
									</a>
								{/each}
							</div>
						{:else}
							<Loading size="sm" align="start" textClass="text-sm" />
						{/if}
					</CardContent>
				</Card>

				<!-- 3. 实时下载 -->
				<Card class="gap-3 py-4">
					<CardHeader class="flex flex-row items-center justify-between space-y-0 px-4">
						<CardTitle class="text-sm font-medium">
							实时下载{downloads.length > 0 ? `（${downloads.length}）` : ''}
						</CardTitle>
						<div class="flex items-center gap-1">
							{#if downloads.length > 0}
								<Button
									size="icon"
									variant="ghost"
									class="h-6 w-6 cursor-pointer"
									title="查看全部下载"
									aria-label="查看全部下载"
									onclick={() => (showDownloadsSheet = true)}
								>
									<MoreHorizontalIcon class="h-4 w-4" />
								</Button>
							{/if}
							<CloudDownloadIcon class="text-muted-foreground h-4 w-4" />
						</div>
					</CardHeader>
					<CardContent class="flex flex-1 flex-col justify-center px-4">
						{#if primaryDownload}
							<div class="bg-muted/25 space-y-2 rounded-lg border p-2.5">
								<div class="flex items-center justify-between gap-2">
									<span class="truncate text-xs font-medium" title={primaryDownload.title}>
										{primaryDownload.title}
									</span>
									{#if primaryDownload.phase}
										<Badge variant="secondary" class="shrink-0 px-1.5 py-0 text-[10px]">
											{primaryDownload.phase}
										</Badge>
									{/if}
								</div>
								<div class="flex items-center gap-2">
									<Progress value={downloadPercent(primaryDownload)} class="h-1.5 flex-1" />
									<span
										class="text-muted-foreground w-9 shrink-0 text-right text-[11px] tabular-nums"
									>
										{primaryDownload.total_bytes > 0
											? `${downloadPercent(primaryDownload)}%`
											: '--'}
									</span>
								</div>
								<div
									class="text-muted-foreground flex flex-wrap items-center gap-x-2 text-[11px] tabular-nums"
								>
									<span
										>{formatBytes(primaryDownload.downloaded_bytes)}{primaryDownload.total_bytes > 0
											? ` / ${formatBytes(primaryDownload.total_bytes)}`
											: ''}</span
									>
									{#if primaryDownload.speed_bps > 0}
										<span>{formatSpeed(primaryDownload.speed_bps)}</span>
									{/if}
									{#if primaryDownload.eta_seconds}
										<span>约 {formatEta(primaryDownload.eta_seconds)}</span>
									{/if}
								</div>
							</div>
						{:else}
							<div
								class="text-muted-foreground flex flex-col items-center justify-center gap-1 py-4 text-center"
							>
								<span class="text-xs font-medium">当前空闲，无下载任务</span>
								{#if taskStatus?.last_run}
									<span class="text-[11px] tabular-nums opacity-75">
										上次运行 {formatTime(taskStatus.last_run)}
									</span>
								{/if}
							</div>
						{/if}
					</CardContent>
				</Card>
			</div>

			<!-- 第二行：左栏近七日入库趋势 + 右栏最新入库/最近处理 -->
			<div class="grid gap-3 lg:grid-cols-5">
				<!-- 近七日入库趋势 -->
				<Card class="gap-3 py-4 lg:col-span-3">
					<CardHeader class="flex flex-row items-center justify-between space-y-0 px-4">
						<CardTitle class="text-sm font-medium">近 7 日新增视频</CardTitle>
						<div class="flex items-center gap-2">
							<Badge variant="secondary" class="h-5 px-2 text-xs tabular-nums">
								共 {totalWeekVideos} 个
							</Badge>
							<VideoIcon class="text-muted-foreground h-4 w-4" />
						</div>
					</CardHeader>
					<CardContent class="px-4">
						{#if dayStats.length > 0}
							<div class="relative pt-4">
								<!-- 水平参考线 -->
								<div
									class="pointer-events-none absolute inset-x-0 top-4 bottom-6 flex flex-col justify-between"
								>
									<div class="border-border/50 border-t border-dashed"></div>
									<div class="border-border/50 border-t border-dashed"></div>
									<div class="border-border/60 border-t"></div>
								</div>

								<!-- 7 天柱状图 -->
								<div class="relative z-10 flex h-48 items-end justify-around gap-2 px-1">
									{#each dayStats as item (item.day)}
										{@const heightPct =
											item.cnt > 0 ? Math.max(8, Math.round((item.cnt / maxDayVideos) * 100)) : 0}
										<div class="group flex h-full flex-1 flex-col items-center justify-end gap-1.5">
											<div class="flex w-full flex-1 flex-col items-center justify-end">
												{#if item.cnt > 0}
													<span
														class="text-muted-foreground group-hover:text-foreground mb-1 text-[11px] font-medium tabular-nums transition-colors"
													>
														{item.cnt}
													</span>
													<div
														class="bg-primary/85 group-hover:bg-primary w-full max-w-9 rounded-t-md transition-all"
														style="height: {heightPct}%;"
														title="{item.day}：新增 {item.cnt} 个视频"
													></div>
												{:else}
													<div
														class="bg-muted/60 h-1 w-full max-w-9 rounded-full"
														title="{item.day}：新增 0 个视频"
													></div>
												{/if}
											</div>
											<span class="text-muted-foreground text-[11px] tabular-nums">
												{formatShortDay(item.day)}
											</span>
										</div>
									{/each}
								</div>
							</div>
						{:else}
							<div class="text-muted-foreground flex h-48 items-center justify-center text-xs">
								暂无近 7 日统计数据
							</div>
						{/if}
					</CardContent>
				</Card>

				<!-- 最新入库 / 最近处理直出列表 -->
				<Card class="gap-3 py-4 lg:col-span-2">
					<CardHeader class="flex flex-row items-center justify-between space-y-0 px-4">
						<div class="flex items-center gap-1 rounded-lg border p-0.5 text-xs">
							<button
								type="button"
								class="cursor-pointer rounded-md px-2.5 py-1 transition-colors {ingestView ===
								'latest'
									? 'bg-accent text-accent-foreground font-medium'
									: 'text-muted-foreground hover:text-foreground'}"
								onclick={() => loadIngests('latest')}
							>
								最新入库
							</button>
							<button
								type="button"
								class="cursor-pointer rounded-md px-2.5 py-1 transition-colors {ingestView ===
								'recent'
									? 'bg-accent text-accent-foreground font-medium'
									: 'text-muted-foreground hover:text-foreground'}"
								onclick={() => loadIngests('recent')}
							>
								最近处理
							</button>
						</div>
						<Button
							size="icon"
							variant="ghost"
							onclick={() => loadIngests()}
							disabled={loadingLatestIngests}
							class="h-7 w-7 cursor-pointer"
							title="刷新列表"
							aria-label="刷新列表"
						>
							<RefreshCwIcon class="h-3.5 w-3.5 {loadingLatestIngests ? 'animate-spin' : ''}" />
						</Button>
					</CardHeader>
					<CardContent class="px-4">
						{#if loadingLatestIngests && latestIngests.length === 0}
							<Loading size="sm" align="start" textClass="text-xs" />
						{:else if latestIngests.length === 0}
							<EmptyState
								title={`暂无${getIngestViewTitle()}记录`}
								class="border-0 bg-transparent py-10"
							/>
						{:else}
							<div class="divide-y">
								{#each latestIngests.slice(0, 5) as item (item.video_id)}
									<a
										href={resolve(`/video/${item.video_id}`)}
										class="hover:bg-muted/40 -mx-2 flex items-center justify-between gap-2.5 rounded-lg px-2 py-2 transition-colors"
									>
										<div class="min-w-0 flex-1">
											<div class="truncate text-xs font-medium" title={item.video_name}>
												{item.video_name}
											</div>
											<div
												class="text-muted-foreground mt-0.5 flex items-center gap-1.5 truncate text-[11px]"
											>
												<span class="truncate">
													{item.upper_name && item.upper_name.trim() !== ''
														? item.upper_name
														: getDisplaySeriesName(item)}
												</span>
												<span>·</span>
												<span class="shrink-0 tabular-nums">{item.ingested_at}</span>
											</div>
										</div>
										<div class="shrink-0" title={item.status}>
											{#if item.status === 'success'}
												<CheckCircleIcon class="h-4 w-4 text-emerald-500" />
											{:else if item.status === 'deleted'}
												<Trash2Icon class="h-4 w-4 text-amber-500" />
											{:else if item.status === 'pending'}
												<ClockIcon class="h-4 w-4 text-sky-500" />
											{:else}
												<XCircleIcon class="h-4 w-4 text-rose-500" />
											{/if}
										</div>
									</a>
								{/each}
							</div>
						{/if}
					</CardContent>
				</Card>
			</div>
		{/if}
	</div>

	<!-- 全部下载 Dialog 弹窗 -->
	<Dialog.Root bind:open={showDownloadsSheet}>
		<Dialog.Content class="sm:max-w-2xl">
			<Dialog.Header>
				<Dialog.Title>正在下载（{downloads.length}）</Dialog.Title>
			</Dialog.Header>
			<div class="mt-3 max-h-[60vh] space-y-2 overflow-auto">
				{#if downloads.length === 0}
					<EmptyState title="暂无下载任务" class="border-0 bg-transparent py-8" />
				{:else}
					{#each downloads as item (item.key)}
						<div class="hover:bg-muted/30 rounded-lg border p-3 transition-colors">
							<div class="min-w-0 flex-1">
								<div class="flex items-center gap-2">
									<div class="truncate font-medium" title={item.title}>{item.title}</div>
									{#if item.phase}
										<Badge variant="secondary" class="shrink-0 px-1.5 py-0 text-[10px]"
											>{item.phase}</Badge
										>
									{/if}
								</div>
								<div class="mt-2 flex items-center gap-2">
									<Progress value={downloadPercent(item)} class="h-2 flex-1" />
									<span class="text-muted-foreground w-12 shrink-0 text-right text-xs">
										{item.total_bytes > 0 ? `${downloadPercent(item)}%` : '--'}
									</span>
								</div>
								<div class="text-muted-foreground mt-1 flex flex-wrap items-center gap-x-2 text-xs">
									<span
										>{formatBytes(item.downloaded_bytes)}{item.total_bytes > 0
											? ` / ${formatBytes(item.total_bytes)}`
											: ''}</span
									>
									{#if item.speed_bps > 0}<span>{formatSpeed(item.speed_bps)}</span>{/if}
									{#if item.eta_seconds}<span>剩余约 {formatEta(item.eta_seconds)}</span>{/if}
									<span>·</span>
									<span>开始于 {item.started_at}</span>
								</div>
							</div>
						</div>
					{/each}
				{/if}
			</div>
		</Dialog.Content>
	</Dialog.Root>
{/if}
