<script lang="ts">
	import { onMount, onDestroy } from 'svelte';
	import { Card, CardContent, CardHeader, CardTitle } from '$lib/components/ui/card/index.js';
	import { Progress } from '$lib/components/ui/progress/index.js';
	import { Badge } from '$lib/components/ui/badge/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import * as Chart from '$lib/components/ui/chart/index.js';
	import * as Dialog from '$lib/components/ui/dialog/index.js';
	import MyChartTooltip from '$lib/components/custom/my-chart-tooltip.svelte';
	import { BarChart } from 'layerchart';
	import { setBreadcrumb } from '$lib/stores/breadcrumb';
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
	import CalendarIcon from '@lucide/svelte/icons/calendar';
	import PauseIcon from '@lucide/svelte/icons/pause';
	import SettingsIcon from '@lucide/svelte/icons/settings';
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
	let showIngestSheet = false;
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

	// 从路径提取番剧名称（备用方案，当 series_name 不可用时）
	function extractSeriesNameFromPath(path: string): string {
		if (!path) return '番剧';
		// 处理 Windows 和 Unix 路径分隔符
		const parts = path.replace(/\\/g, '/').split('/');
		// 返回最后一个非空的文件夹名
		for (let i = parts.length - 1; i >= 0; i--) {
			const part = parts[i].trim();
			if (part && !part.includes('.')) {
				return part;
			}
		}
		return '番剧';
	}

	// 获取显示用的系列名称（优先使用 series_name，否则从路径提取）
	function getDisplaySeriesName(item: LatestIngestItem): string {
		if (item.series_name) {
			return item.series_name;
		}
		return extractSeriesNameFromPath(item.path);
	}

	// 处理登录成功
	function handleLoginSuccess() {
		isAuthenticated = true;
		loadInitialData();
	}

	// 处理初始设置完成
	function handleSetupComplete() {
		needsInitialSetup = false;
		checkingSetup = true;
		checkInitialSetup().then(() => {
			if (isAuthenticated) {
				window.dispatchEvent(new CustomEvent('login-success'));
			}
		});
	}

	// 检查是否需要初始设置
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
					console.log('无法检查后端状态，显示初始设置');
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

	// 加载任务控制状态
	async function loadTaskControlStatus() {
		try {
			const response = await api.getTaskControlStatus();
			taskControlStatus = response.data;
		} catch (error) {
			console.error('获取任务控制状态失败:', error);
		}
	}

	// 暂停所有任务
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

	// 恢复所有任务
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

	// 任务刷新（触发立即扫描/下载，不等待下一次定时触发）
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
			// 刷新后同步刷新首页数据
			await loadDashboard();
			await loadIngests();
		} else {
			toast.error('任务刷新失败', { description: response.data.message });
		}
	}

	async function loadInitialData() {
		subscribeLiveStatus();
		// 加载任务控制状态
		await loadTaskControlStatus();
		// 加载仪表盘数据
		await loadDashboard();
		// 加载最新入库
		await loadIngests('latest');
		// 加载当前下载进度
		await loadDownloads();
	}

	// 下载进度百分比（0-100），总大小未知时返回 0
	function downloadPercent(item: DownloadProgressItem): number {
		if (item.total_bytes <= 0) return 0;
		return Math.min(100, Math.round((item.downloaded_bytes / item.total_bytes) * 100));
	}

	// 卡片只显示第一个正在下载的任务，其余点「⋯」在弹窗里看
	$: primaryDownload = downloads.length > 0 ? downloads[0] : null;

	// 剩余时间可读化
	function formatEta(seconds: number): string {
		if (seconds < 60) return `${seconds} 秒`;
		const minutes = Math.floor(seconds / 60);
		const secs = seconds % 60;
		if (minutes < 60) return `${minutes} 分${secs > 0 ? ` ${secs} 秒` : ''}`;
		const hours = Math.floor(minutes / 60);
		return `${hours} 小时${minutes % 60 > 0 ? ` ${minutes % 60} 分` : ''}`;
	}

	// 加载当前下载进度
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

	// 计算系统资源使用率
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

	// 近七日新增视频
	const videoChartConfig = {
		bilibili: { label: '新增视频', color: 'var(--color-sky-600)' }
	} satisfies Chart.ChartConfig;
	type DayMultiCount = { day: string; bilibili: number };
	let dayMultiCounts: DayMultiCount[] = [];
	$: dayMultiCounts = dashboardData
		? dashboardData.videos_by_day.map(({ day, cnt }) => ({ day, bilibili: cnt }))
		: [];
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
	<div class="space-y-4">
		{#if loading}
			<Loading />
		{:else}
			<!-- 第一行：系统资源 + 当前监听 -->
			<div class="grid gap-3 md:grid-cols-2 lg:grid-cols-3">
				<Card class="gap-3 py-4 lg:col-span-1">
					<CardHeader class="flex flex-row items-center justify-between space-y-0 px-4">
						<CardTitle
							class="text-sm font-medium"
							title="显示当前磁盘可用空间、内存和 CPU 使用情况"
						>
							系统资源
						</CardTitle>
						<HardDriveIcon class="text-muted-foreground h-4 w-4" />
					</CardHeader>
					<CardContent class="px-4">
						{#if sysInfo}
							<div class="space-y-3">
								<!-- 存储空间 -->
								<div class="space-y-1.5">
									<div class="flex items-baseline justify-between gap-2">
										<div class="text-lg font-bold tabular-nums">
											{formatBytes(sysInfo.available_disk)} 可用
										</div>
										<div class="text-muted-foreground text-xs tabular-nums">
											共 {formatBytes(sysInfo.total_disk)} · {diskUsagePercent.toFixed(1)}%
										</div>
									</div>
									<Progress value={diskUsagePercent} class="h-1.5" />
								</div>

								<!-- 内存与 CPU（并排两列） -->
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
				<Card class="gap-3 py-4 lg:col-span-2">
					<CardHeader class="flex flex-row items-center justify-between space-y-0 px-4">
						<CardTitle
							class="text-sm font-medium"
							title="显示当前监听的视频源状态、下次扫描时间和监听统计"
						>
							当前监听
						</CardTitle>
						<DatabaseIcon class="text-muted-foreground h-4 w-4" />
					</CardHeader>
					<CardContent class="px-4">
						{#if dashboardData}
							<div class="space-y-2.5">
								<!-- 监听状态 -->
								<div class="flex flex-col gap-2 md:flex-row md:items-center md:justify-between">
									<div class="flex items-center gap-2">
										{#if taskControlStatus && taskControlStatus.is_paused}
											<Badge variant="destructive">已停止</Badge>
										{:else if dashboardData.monitoring_status.is_scanning}
											<Badge>扫描中</Badge>
										{:else}
											<Badge variant="outline">等待中</Badge>
										{/if}
									</div>
									<div class="flex items-center gap-2">
										<div class="text-muted-foreground text-xs">下次扫描</div>
										<div class="text-xs font-medium tabular-nums">
											{formatTime(dashboardData.monitoring_status.next_scan_time)}
										</div>
										<Button
											size="sm"
											variant="outline"
											onclick={() => {
												loadDashboard();
												loadIngests();
											}}
											class="h-7 px-2.5 text-xs"
											title="刷新首页数据"
										>
											<RefreshCwIcon class="h-3.5 w-3.5 lg:mr-1.5" />
											<span class="hidden lg:inline">刷新</span>
										</Button>
									</div>
								</div>

								<!-- 扫描摘要 -->
								<div class="grid grid-cols-1 gap-x-4 gap-y-2 sm:grid-cols-2 lg:grid-cols-3">
									<div class="flex items-center justify-between">
										<span class="text-muted-foreground text-xs">监听源</span>
										<Badge variant="outline" class="px-1.5 py-0 text-xs">
											{dashboardData.monitoring_status.active_sources} / {dashboardData
												.monitoring_status.total_sources}
										</Badge>
									</div>
									<div class="flex items-center justify-between">
										<span class="text-muted-foreground text-xs">上次扫描</span>
										<span class="text-muted-foreground text-xs tabular-nums">
											{formatTime(dashboardData.monitoring_status.last_scan_time)}
										</span>
									</div>
									<div class="flex items-center justify-between">
										<span class="text-muted-foreground text-xs">未启用</span>
										<span class="text-muted-foreground text-xs tabular-nums">
											{dashboardData.monitoring_status.inactive_sources}
										</span>
									</div>
								</div>

								<div class="grid grid-cols-2 gap-x-4 gap-y-2 border-t pt-2.5 lg:grid-cols-3">
									<div class="flex items-center justify-between">
										<div class="flex items-center gap-1.5">
											<HeartIcon class="text-muted-foreground h-3.5 w-3.5" />
											<span class="text-xs">收藏夹</span>
										</div>
										<Badge variant="outline" class="px-1.5 py-0 text-xs"
											>{dashboardData.enabled_favorites} / {dashboardData.total_favorites}</Badge
										>
									</div>
									<div class="flex items-center justify-between">
										<div class="flex items-center gap-1.5">
											<FolderIcon class="text-muted-foreground h-3.5 w-3.5" />
											<span class="text-xs">合集 / 列表</span>
										</div>
										<Badge variant="outline" class="px-1.5 py-0 text-xs"
											>{dashboardData.enabled_collections} / {dashboardData.total_collections}</Badge
										>
									</div>
									<div class="flex items-center justify-between">
										<div class="flex items-center gap-1.5">
											<UserIcon class="text-muted-foreground h-3.5 w-3.5" />
											<span class="text-xs">投稿</span>
										</div>
										<Badge variant="outline" class="px-1.5 py-0 text-xs"
											>{dashboardData.enabled_submissions} / {dashboardData.total_submissions}</Badge
										>
									</div>
									<div class="flex items-center justify-between">
										<div class="flex items-center gap-1.5">
											<ClockIcon class="text-muted-foreground h-3.5 w-3.5" />
											<span class="text-xs">稍后再看</span>
										</div>
										<Badge variant="outline" class="px-1.5 py-0 text-xs">
											{dashboardData.enable_watch_later
												? `启用 (${dashboardData.total_watch_later})`
												: `禁用 (${dashboardData.total_watch_later})`}
										</Badge>
									</div>
									<div class="flex items-center justify-between">
										<div class="flex items-center gap-1.5">
											<TvIcon class="text-muted-foreground h-3.5 w-3.5" />
											<span class="text-xs">番剧</span>
										</div>
										<Badge variant="outline" class="px-1.5 py-0 text-xs"
											>{dashboardData.enabled_bangumi} / {dashboardData.total_bangumi}</Badge
										>
									</div>
									<div class="flex items-center justify-between">
										<div class="flex items-center gap-1.5">
											<GraduationCapIcon class="text-muted-foreground h-3.5 w-3.5" />
											<span class="text-xs">课程</span>
										</div>
										<Badge variant="outline" class="px-1.5 py-0 text-xs"
											>{dashboardData.enabled_pugv} / {dashboardData.total_pugv}</Badge
										>
									</div>
								</div>
							</div>
						{:else}
							<Loading size="sm" align="start" textClass="text-sm" />
						{/if}
					</CardContent>
				</Card>
			</div>

			<!-- 第二行：入库概览 + 下载任务状态 -->
			<div class="grid gap-3 md:grid-cols-2 lg:grid-cols-3">
				<Card class="max-w-full gap-3 overflow-hidden py-4 lg:col-span-2">
					<CardHeader class="flex flex-row items-center justify-between space-y-0 px-4">
						<CardTitle class="text-sm font-medium" title="显示近七日新增视频统计">
							入库概览
						</CardTitle>
						<VideoIcon class="text-muted-foreground h-4 w-4" />
					</CardHeader>
					<CardContent class="px-4">
						{#if dayMultiCounts.length > 0}
							<div class="mb-2.5 flex items-center justify-between gap-2 text-xs">
								<span class="text-muted-foreground">近七日新增视频</span>
								<span class="font-medium tabular-nums">
									{dayMultiCounts.reduce((sum, v) => sum + v.bilibili, 0)}&nbsp;个
								</span>
							</div>
							<Chart.Container config={videoChartConfig} class="h-[180px] w-full">
								<BarChart
									data={dayMultiCounts}
									x="day"
									axis="x"
									series={[
										{
											key: 'bilibili',
											label: '新增视频',
											color: videoChartConfig.bilibili.color
										}
									]}
									props={{
										bars: {
											stroke: 'none',
											rounded: 'all',
											radius: 6,
											initialHeight: 0
										},
										highlight: { area: { fill: 'none' } },
										xAxis: { format: () => '' }
									}}
								>
									{#snippet tooltip()}
										<MyChartTooltip indicator="line" />
									{/snippet}
								</BarChart>
							</Chart.Container>
						{:else}
							<div class="text-muted-foreground flex h-[180px] items-center justify-center text-sm">
								暂无视频统计数据
							</div>
						{/if}

						<div
							class="mt-3 flex flex-col gap-2 border-t pt-3 sm:flex-row sm:items-center sm:justify-between"
						>
							<span class="text-xs font-medium">入库记录</span>
							<div class="flex flex-wrap gap-2">
								<Button
									size="sm"
									variant="outline"
									onclick={() => {
										loadIngests('latest');
										showIngestSheet = true;
									}}
									class="h-7 px-2.5 text-xs"
									title="查看最新入库记录"
								>
									<VideoIcon class="mr-1.5 h-3.5 w-3.5" />
									最新入库
								</Button>
								<Button
									size="sm"
									variant="outline"
									onclick={() => {
										loadIngests('recent');
										showIngestSheet = true;
									}}
									class="h-7 px-2.5 text-xs"
									title="查看最近处理记录"
								>
									<ClockIcon class="mr-1.5 h-3.5 w-3.5" />
									最近处理
								</Button>
							</div>
						</div>
					</CardContent>
				</Card>
				<Card class="max-w-full gap-3 py-4 md:col-span-1">
					<CardHeader class="flex flex-row items-center justify-between space-y-0 px-4">
						<CardTitle class="text-sm font-medium" title="显示下载与扫描任务的运行状态和控制入口">
							下载任务状态
						</CardTitle>
						<CloudDownloadIcon class="text-muted-foreground h-4 w-4" />
					</CardHeader>
					<CardContent class="px-4">
						{#if taskStatus}
							<div class="space-y-3">
								<div class="grid grid-cols-1 gap-2.5">
									<div class="flex items-center justify-between text-xs">
										<span class="text-muted-foreground">当前任务状态</span>
										{#if taskControlStatus && taskControlStatus.is_paused}
											<Badge variant="destructive" class="px-1.5 py-0 text-xs">已停止</Badge>
										{:else if taskStatus.is_running}
											<Badge class="px-1.5 py-0 text-xs">扫描中</Badge>
										{:else}
											<Badge variant="outline" class="px-1.5 py-0 text-xs">等待中</Badge>
										{/if}
									</div>
									<div class="flex items-center justify-between text-xs">
										<div class="flex items-center gap-1.5">
											<PlayIcon class="text-muted-foreground h-3.5 w-3.5" />
											<span>开始运行</span>
										</div>
										<span class="text-muted-foreground tabular-nums">
											{formatTime(taskStatus.last_run)}
										</span>
									</div>
									<div class="flex items-center justify-between text-xs">
										<div class="flex items-center gap-1.5">
											<CheckCircleIcon class="text-muted-foreground h-3.5 w-3.5" />
											<span>运行结束</span>
										</div>
										<span class="text-muted-foreground tabular-nums">
											{formatTime(taskStatus.last_finish)}
										</span>
									</div>
									<div class="flex items-center justify-between text-xs">
										<div class="flex items-center gap-1.5">
											<CalendarIcon class="text-muted-foreground h-3.5 w-3.5" />
											<span>下次运行</span>
										</div>
										<span class="text-muted-foreground tabular-nums">
											{formatTime(taskStatus.next_run)}
										</span>
									</div>
								</div>

								<!-- 正在下载实时进度 -->
								<div class="space-y-2 border-t pt-2.5">
									<div class="flex items-center justify-between">
										<span class="text-sm"
											>正在下载{downloads.length > 0 ? `（${downloads.length}）` : ''}</span
										>
										{#if downloads.length > 0}
											<Button
												size="sm"
												variant="ghost"
												class="h-6 w-6 p-0"
												title="查看全部下载"
												onclick={() => (showDownloadsSheet = true)}
											>
												<MoreHorizontalIcon class="h-4 w-4" />
											</Button>
										{/if}
									</div>
									{#if primaryDownload}
										<div class="hover:bg-muted/40 rounded-md border p-2 transition-colors">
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
											<div class="mt-1.5 flex items-center gap-2">
												<Progress value={downloadPercent(primaryDownload)} class="h-1.5 flex-1" />
												<span class="text-muted-foreground w-10 shrink-0 text-right text-[10px]">
													{primaryDownload.total_bytes > 0
														? `${downloadPercent(primaryDownload)}%`
														: '--'}
												</span>
											</div>
											<div
												class="text-muted-foreground mt-1 flex flex-wrap items-center gap-x-2 text-[10px]"
											>
												<span
													>{formatBytes(
														primaryDownload.downloaded_bytes
													)}{primaryDownload.total_bytes > 0
														? ` / ${formatBytes(primaryDownload.total_bytes)}`
														: ''}</span
												>
												{#if primaryDownload.speed_bps > 0}<span
														>{formatSpeed(primaryDownload.speed_bps)}</span
													>{/if}
												{#if primaryDownload.eta_seconds}<span
														>剩余约 {formatEta(primaryDownload.eta_seconds)}</span
													>{/if}
											</div>
										</div>
									{:else}
										<div class="text-muted-foreground text-xs">当前无下载任务</div>
									{/if}
								</div>

								<!-- 任务控制按钮 -->
								{#if taskControlStatus}
									<div class="grid grid-cols-2 gap-2">
										<Button
											size="sm"
											variant={taskControlStatus.is_paused ? 'default' : 'destructive'}
											onclick={taskControlStatus.is_paused ? resumeAllTasks : pauseAllTasks}
											disabled={loadingTaskControl}
											class="w-full"
											title={taskControlStatus.is_paused
												? '恢复所有下载和扫描任务'
												: '停止所有下载和扫描任务'}
										>
											{#if loadingTaskControl}
												<SettingsIcon class="mr-2 h-4 w-4 animate-spin" />
												处理中...
											{:else if taskControlStatus.is_paused}
												<PlayIcon class="mr-2 h-4 w-4" />
												恢复任务
											{:else}
												<PauseIcon class="mr-2 h-4 w-4" />
												停止任务
											{/if}
										</Button>

										<Button
											size="sm"
											variant="outline"
											onclick={refreshTasks}
											disabled={loadingTaskRefresh}
											class="w-full"
											title="立即刷新任务（触发新一轮扫描/下载）"
										>
											{#if loadingTaskRefresh}
												<SettingsIcon class="mr-2 h-4 w-4 animate-spin" />
												刷新中...
											{:else}
												<RefreshCwIcon class="mr-2 h-4 w-4" />
												任务刷新
											{/if}
										</Button>
									</div>
								{/if}
							</div>
						{:else}
							<Loading size="sm" align="start" textClass="text-sm" />
						{/if}
					</CardContent>
				</Card>
			</div>
		{/if}
	</div>

	<!-- 入库记录 Dialog 弹窗 -->
	<Dialog.Root bind:open={showIngestSheet}>
		<Dialog.Content class="sm:max-w-2xl">
			<Dialog.Header>
				<Dialog.Title class="flex items-center justify-between pr-8">
					<span>{getIngestViewTitle()}</span>
					<Button
						size="sm"
						variant="ghost"
						onclick={() => loadIngests()}
						disabled={loadingLatestIngests}
						class="h-7 px-2"
						title="刷新"
					>
						{#if loadingLatestIngests}
							<SettingsIcon class="h-4 w-4 animate-spin" />
						{:else}
							<RefreshCwIcon class="h-4 w-4" />
						{/if}
					</Button>
				</Dialog.Title>
			</Dialog.Header>
			<div class="mt-3 max-h-[60vh] space-y-2 overflow-auto">
				{#if latestIngests.length === 0}
					<EmptyState
						title={`暂无${getIngestViewTitle()}记录`}
						class="border-0 bg-transparent py-8"
					/>
				{:else}
					{#each latestIngests as item (item.video_id)}
						<div class="hover:bg-muted/30 rounded-lg border p-3 transition-colors">
							<div class="flex items-start justify-between gap-3">
								<div class="min-w-0 flex-1">
									<div class="flex items-center gap-2">
										<div class="truncate font-medium" title={item.video_name}>
											{item.video_name}
										</div>
									</div>
									<div class="text-muted-foreground mt-1 flex flex-wrap items-center gap-2 text-xs">
										{#if item.upper_name && item.upper_name.trim() !== ''}
											<span>{item.upper_name}</span>
										{:else}
											<span class="text-primary/70">{getDisplaySeriesName(item)}</span>
										{/if}
										<span>·</span>
										<span>{item.ingested_at}</span>
										{#if item.download_speed_bps && item.download_speed_bps > 0}
											<span>·</span>
											<span>{formatSpeed(item.download_speed_bps)}</span>
										{/if}
									</div>
									<div class="text-muted-foreground mt-1 truncate text-xs" title={item.path}>
										📁 {item.path}
									</div>
								</div>
								<div class="shrink-0">
									{#if item.status === 'success'}
										<div class="flex items-center gap-1 text-xs text-emerald-600">
											<CheckCircleIcon class="h-4 w-4" />
											<span class="hidden sm:inline">成功</span>
										</div>
									{:else if item.status === 'deleted'}
										<div class="flex items-center gap-1 text-xs text-amber-600">
											<Trash2Icon class="h-4 w-4" />
											<span class="hidden sm:inline">已删除</span>
										</div>
									{:else if item.status === 'pending'}
										<div class="flex items-center gap-1 text-xs text-sky-600">
											<ClockIcon class="h-4 w-4" />
											<span class="hidden sm:inline">处理中</span>
										</div>
									{:else}
										<div class="flex items-center gap-1 text-xs text-rose-600">
											<XCircleIcon class="h-4 w-4" />
											<span class="hidden sm:inline">失败</span>
										</div>
									{/if}
								</div>
							</div>
						</div>
					{/each}
				{/if}
			</div>
		</Dialog.Content>
	</Dialog.Root>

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
