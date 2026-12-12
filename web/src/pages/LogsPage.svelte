<script lang="ts">
	import { onMount, onDestroy } from 'svelte';
	import { SvelteURLSearchParams } from 'svelte/reactivity';
	import { toast } from 'svelte-sonner';
	import { Button } from '$lib/components/ui/button';
	import { Input } from '$lib/components/ui/input';
	import { CustomSelect } from '$lib/components/ui/select';
	import * as Card from '$lib/components/ui/card';
	import { setBreadcrumb } from '$lib/stores/breadcrumb';
	import api from '$lib/api';
	import { runRequest } from '$lib/utils/request.js';
	import { IsMobile } from '$lib/hooks/is-mobile.svelte.js';
	import { RefreshCw, Download, Search, X } from '@lucide/svelte';
	import LogEntryList from '$lib/components/log-entry-list.svelte';

	type LogLevel = 'info' | 'warn' | 'error' | 'debug';
	type LogLevelFilter = 'all' | LogLevel;

	interface LogEntry {
		timestamp: string;
		level: LogLevel;
		message: string;
		target?: string;
	}

	const LEVEL_OPTIONS: Array<{ value: LogLevelFilter; label: string }> = [
		{ value: 'all', label: '全部' },
		{ value: 'info', label: 'INFO' },
		{ value: 'warn', label: 'WARN' },
		{ value: 'error', label: 'ERROR' },
		{ value: 'debug', label: 'DEBUG' }
	];

	const isMobileQuery = new IsMobile();
	// eslint-disable-next-line svelte/no-immutable-reactive-statements -- isMobileQuery.current 是 MediaQuery 的响应式 getter
	$: isMobile = isMobileQuery.current;

	let logs: LogEntry[] = [];
	let searchQuery = '';
	let isLoading = false;
	let autoRefresh = true;
	let logsEventSource: EventSource | null = null;
	let liveStreamStatus: 'idle' | 'connecting' | 'connected' | 'error' = 'idle';
	let pendingLiveCount = 0;
	let pendingLiveLogs: LogEntry[] = [];
	let pendingLiveNeedsReload = false;
	let logsContainer: HTMLDivElement | null = null;
	let isLogsPaneHovered = false;
	let isLogsSelectionActive = false;
	let currentLevel: LogLevelFilter = 'all';
	let isAuthenticated = false;
	let authError = '';
	let totalLogCount = 0;

	let currentPage = 1;
	let totalPages = 0;
	let perPage = 100;

	$: normalizedQuery = searchQuery.trim().toLowerCase();
	$: filteredLogs = normalizedQuery
		? logs.filter(
				(log) =>
					log.message.toLowerCase().includes(normalizedQuery) ||
					(log.target ?? '').toLowerCase().includes(normalizedQuery)
			)
		: logs;

	async function checkAuth(): Promise<boolean> {
		const token = localStorage.getItem('auth_token');
		if (!token) {
			authError = '未找到认证token，请先登录';
			return false;
		}

		const response = await runRequest(() => api.getVideoSources(), {
			context: '认证验证失败',
			showErrorToast: false,
			onError: () => {
				authError = '认证失败，请重新登录';
			}
		});
		return Boolean(response);
	}

	type ParsedLogsResponse = {
		logs: LogEntry[];
		total: number;
		page: number;
		per_page: number;
		total_pages: number;
	};

	function parseLogsResponse(
		result: unknown,
		fallback: { page: number; perPage: number }
	): ParsedLogsResponse {
		const defaultResponse: ParsedLogsResponse = {
			logs: [],
			total: 0,
			page: fallback.page,
			per_page: fallback.perPage,
			total_pages: 1
		};

		if (!result) return defaultResponse;
		if (Array.isArray(result)) {
			return {
				logs: result as LogEntry[],
				total: result.length,
				page: 1,
				per_page: result.length,
				total_pages: 1
			};
		}

		// eslint-disable-next-line @typescript-eslint/no-explicit-any
		const obj = result as any;
		if (typeof obj !== 'object') return defaultResponse;

		if ((obj.status_code === 200 || obj.success) && obj.data && typeof obj.data === 'object') {
			// eslint-disable-next-line @typescript-eslint/no-explicit-any
			const data = obj.data as any;
			const parsedLogs = Array.isArray(data.logs) ? (data.logs as LogEntry[]) : [];
			return {
				logs: parsedLogs,
				total: typeof data.total === 'number' ? data.total : parsedLogs.length,
				page: typeof data.page === 'number' ? data.page : fallback.page,
				per_page: typeof data.per_page === 'number' ? data.per_page : fallback.perPage,
				total_pages: typeof data.total_pages === 'number' ? data.total_pages : 1
			};
		}

		if (Array.isArray(obj.logs)) {
			const parsedLogs = obj.logs as LogEntry[];
			return {
				logs: parsedLogs,
				total: typeof obj.total === 'number' ? obj.total : parsedLogs.length,
				page: typeof obj.page === 'number' ? obj.page : fallback.page,
				per_page: typeof obj.per_page === 'number' ? obj.per_page : fallback.perPage,
				total_pages: typeof obj.total_pages === 'number' ? obj.total_pages : 1
			};
		}

		return defaultResponse;
	}

	function getCurrentLevelFilter(): LogLevel | undefined {
		return currentLevel === 'all' ? undefined : currentLevel;
	}

	function buildLogsStreamUrl(level?: LogLevel): string | null {
		const token = localStorage.getItem('auth_token');
		if (!token) return null;

		const params = new SvelteURLSearchParams();
		params.append('token', token);
		if (level) {
			params.append('level', level);
		}
		return `/api/logs/stream?${params.toString()}`;
	}

	function stopLogsStream() {
		if (logsEventSource) {
			logsEventSource.close();
			logsEventSource = null;
		}
		liveStreamStatus = 'idle';
	}

	function hasSelectionInsideLogs(): boolean {
		if (!logsContainer) return false;
		const selection = window.getSelection();
		if (!selection || selection.isCollapsed || selection.rangeCount === 0) return false;

		const anchorNode = selection.anchorNode;
		const focusNode = selection.focusNode;
		return Boolean(
			(anchorNode && logsContainer.contains(anchorNode)) ||
				(focusNode && logsContainer.contains(focusNode))
		);
	}

	function shouldDeferLiveApply(): boolean {
		return isLogsPaneHovered || isLogsSelectionActive;
	}

	function flushPendingLiveLogs() {
		if (currentPage !== 1 || pendingLiveCount === 0) {
			return;
		}

		if (pendingLiveNeedsReload) {
			pendingLiveLogs = [];
			pendingLiveNeedsReload = false;
			void loadLogs(getCurrentLevelFilter(), 1);
			return;
		}

		if (pendingLiveLogs.length === 0) {
			pendingLiveCount = 0;
			return;
		}

		const bufferedLogs = [...pendingLiveLogs].reverse();
		logs = [...bufferedLogs, ...logs].slice(0, perPage);
		pendingLiveLogs = [];
		pendingLiveCount = 0;
	}

	function updateLogsSelectionState() {
		isLogsSelectionActive = hasSelectionInsideLogs();
		if (!shouldDeferLiveApply()) {
			flushPendingLiveLogs();
		}
	}

	function handleLogsMouseEnter() {
		isLogsPaneHovered = true;
	}

	function handleLogsMouseLeave() {
		isLogsPaneHovered = false;
		updateLogsSelectionState();
	}

	async function handlePendingLiveClick() {
		if (currentPage !== 1) {
			await loadLogs(getCurrentLevelFilter(), 1);
			return;
		}
		flushPendingLiveLogs();
	}

	function applyIncomingLog(entry: LogEntry) {
		if (currentPage === 1) {
			totalLogCount += 1;
			totalPages = Math.max(1, Math.ceil(totalLogCount / perPage));

			if (shouldDeferLiveApply()) {
				pendingLiveLogs.push(entry);
				pendingLiveCount += 1;
				return;
			}

			logs = [entry, ...logs].slice(0, perPage);
			return;
		}

		pendingLiveCount += 1;
		totalLogCount += 1;
		totalPages = Math.max(1, Math.ceil(totalLogCount / perPage));
	}

	function startLogsStream() {
		if (!autoRefresh || !isAuthenticated) return;

		const streamUrl = buildLogsStreamUrl(getCurrentLevelFilter());
		if (!streamUrl) return;

		stopLogsStream();
		liveStreamStatus = 'connecting';

		const eventSource = new EventSource(streamUrl);
		logsEventSource = eventSource;

		eventSource.addEventListener('ready', () => {
			liveStreamStatus = 'connected';
		});

		eventSource.addEventListener('log', (event) => {
			try {
				const entry = JSON.parse((event as MessageEvent).data) as LogEntry;
				applyIncomingLog(entry);
			} catch (error) {
				console.error('解析实时日志失败:', error);
			}
		});

		eventSource.addEventListener('lagged', () => {
			if (currentPage === 1) {
				if (shouldDeferLiveApply()) {
					pendingLiveNeedsReload = true;
					pendingLiveCount = Math.max(pendingLiveCount, 1);
					return;
				}
				void loadLogs(getCurrentLevelFilter(), 1);
				return;
			}
			pendingLiveCount = Math.max(pendingLiveCount, 1);
		});

		eventSource.onerror = () => {
			if (!autoRefresh) return;
			liveStreamStatus = 'error';
		};
	}

	function selectLevel(next: LogLevelFilter) {
		if (next === currentLevel) return;
		currentLevel = next;
		currentPage = 1;
		void loadLogs(getCurrentLevelFilter(), 1);
		if (autoRefresh) {
			startLogsStream();
		}
	}

	onMount(async () => {
		setBreadcrumb([
			{ label: '首页', href: '/' },
			{ label: '日志', isActive: true }
		]);

		isAuthenticated = await checkAuth();

		if (isAuthenticated) {
			await loadLogs();
			if (autoRefresh) {
				startLogsStream();
			}
		}

		document.addEventListener('selectionchange', updateLogsSelectionState);
	});

	onDestroy(() => {
		document.removeEventListener('selectionchange', updateLogsSelectionState);
		stopLogsStream();
	});

	async function loadLogs(level?: LogLevel, page: number = currentPage) {
		if (!isAuthenticated) {
			return;
		}

		authError = '';
		const params = new SvelteURLSearchParams();
		params.append('limit', perPage.toString());
		params.append('page', page.toString());

		if (level) {
			params.append('level', level);
		}

		const parsed = await runRequest(
			async () => {
				const token = localStorage.getItem('auth_token');
				if (!token) {
					throw new Error('未找到认证token');
				}

				const response = await fetch(`/api/logs?${params.toString()}`, {
					headers: {
						Authorization: token,
						'Content-Type': 'application/json'
					}
				});

				if (!response.ok) {
					if (response.status === 401) {
						isAuthenticated = false;
						authError = '认证失败，请重新登录';
						return null;
					}
					throw new Error(`HTTP ${response.status}: 加载日志失败`);
				}

				const result = await response.json();
				return parseLogsResponse(result, { page, perPage });
			},
			{
				setLoading: (value) => (isLoading = value),
				context: '加载日志失败',
				onError: (error) => {
					authError = error instanceof Error ? error.message : '加载日志失败';
				}
			}
		);
		if (!parsed) return;

		logs = parsed.logs;
		totalLogCount = parsed.total;
		currentPage = parsed.page;
		totalPages = parsed.total_pages;
		perPage = parsed.per_page;
		pendingLiveCount = 0;
		pendingLiveLogs = [];
		pendingLiveNeedsReload = false;
	}

	function goToPage(page: number) {
		if (page >= 1 && page <= totalPages && page !== currentPage) {
			void loadLogs(getCurrentLevelFilter(), page);
		}
	}

	async function handleRefresh() {
		await loadLogs(getCurrentLevelFilter(), currentPage);
	}

	function toggleAutoRefresh() {
		autoRefresh = !autoRefresh;
		if (autoRefresh) {
			startLogsStream();
		} else {
			stopLogsStream();
		}
	}

	async function exportLogs() {
		if (!isAuthenticated) return;

		const maxExport = 10000;

		await runRequest(
			async () => {
				const params = new SvelteURLSearchParams();
				params.append('limit', String(maxExport));
				params.append('page', '1');

				if (currentLevel !== 'all') {
					params.append('level', currentLevel);
				}

				const token = localStorage.getItem('auth_token');
				if (!token) {
					throw new Error('未找到认证token');
				}

				const response = await fetch(`/api/logs?${params.toString()}`, {
					headers: {
						Authorization: token,
						'Content-Type': 'application/json'
					}
				});

				if (!response.ok) {
					throw new Error(`HTTP ${response.status}: 获取日志失败`);
				}

				const result = await response.json();
				const parsed = parseLogsResponse(result, { page: 1, perPage: maxExport });
				const allLogs = parsed.logs;

				if (allLogs.length === 0) {
					toast.error('没有日志可导出');
					return;
				}

				const csvContent = [
					'时间,级别,消息,来源',
					...allLogs.map(
						(log) =>
							`"${formatTimestamp(log.timestamp)}","${log.level}","${log.message.replace(/"/g, '""')}","${log.target || ''}"`
					)
				].join('\n');

				const fileName = `logs-${currentLevel}-${new Date().toISOString().split('T')[0]}.csv`;

				const blob = new Blob([csvContent], { type: 'text/csv;charset=utf-8;' });
				const link = document.createElement('a');
				link.href = URL.createObjectURL(blob);
				link.download = fileName;
				link.click();

				toast.success(`成功导出 ${allLogs.length} 条日志`);
			},
			{
				setLoading: (value) => (isLoading = value),
				context: '导出日志失败'
			}
		);
	}

	function formatTimestamp(timestamp: string): string {
		const date = new Date(timestamp);
		if (Number.isNaN(date.getTime())) return timestamp;
		return date.toLocaleString('zh-CN', {
			month: '2-digit',
			day: '2-digit',
			hour: '2-digit',
			minute: '2-digit',
			second: '2-digit',
			hour12: false
		});
	}

	function goToLogin() {
		window.location.href = '/';
	}
</script>

<svelte:head>
	<title>日志</title>
</svelte:head>

{#if !isAuthenticated}
	<div class="container mx-auto py-12">
		<div class="text-center">
			<h1 class="mb-4 text-3xl font-bold">访问被拒绝</h1>
			<p class="text-muted-foreground mb-6">{authError}</p>
			<Button onclick={goToLogin}>返回登录</Button>
		</div>
	</div>
{:else}
	<Card.Root class="gap-0 py-0">
		<!-- 单行筛选与操作工具栏 -->
		<div
			class="bg-muted/30 flex flex-wrap items-center justify-between gap-2 rounded-t-xl border-b px-3 py-2"
		>
			<div class="flex flex-wrap items-center gap-2">
				<!-- 紧凑日志级别胶囊 -->
				<div
					class="bg-muted inline-flex items-center rounded-md p-0.5"
					role="radiogroup"
					aria-label="日志级别筛选"
				>
					{#each LEVEL_OPTIONS as opt (opt.value)}
						<button
							type="button"
							role="radio"
							aria-checked={currentLevel === opt.value}
							onclick={() => selectLevel(opt.value)}
							class="cursor-pointer rounded px-2.5 py-1 text-xs font-medium transition-colors {currentLevel ===
							opt.value
								? 'bg-background text-foreground shadow-xs'
								: 'text-muted-foreground hover:text-foreground'}"
						>
							{opt.label}
						</button>
					{/each}
				</div>

				<!-- 关键词筛选 -->
				<div class="relative w-48 sm:w-60">
					<Search
						class="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2"
					/>
					<Input
						type="text"
						bind:value={searchQuery}
						placeholder="筛选消息或来源..."
						class="h-8 pr-7 pl-8 text-xs"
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

				<span class="text-muted-foreground text-xs tabular-nums">
					{#if normalizedQuery}
						匹配 {filteredLogs.length} / {logs.length} 条
					{:else}
						共 {totalLogCount} 条
					{/if}
				</span>

				{#if pendingLiveCount > 0}
					<Button
						variant="secondary"
						size="sm"
						class="h-7 px-2 text-xs"
						onclick={handlePendingLiveClick}
					>
						+{pendingLiveCount} 条新日志，点击刷新
					</Button>
				{/if}
			</div>

			<div class="flex shrink-0 items-center gap-1.5">
				<CustomSelect
					id="perPage"
					value={perPage}
					options={[
						{ value: 50, label: '50 条/页' },
						{ value: 100, label: '100 条/页' },
						{ value: 200, label: '200 条/页' },
						{ value: 500, label: '500 条/页' },
						{ value: 1000, label: '1000 条/页' }
					]}
					onChange={(nextValue) => {
						perPage = Number(nextValue ?? 100);
						currentPage = 1;
						void loadLogs(getCurrentLevelFilter(), 1);
					}}
					size="sm"
					class="border-input bg-background h-8 w-28 rounded-md border px-2.5 text-xs"
				/>

				<Button
					variant="outline"
					size="sm"
					onclick={toggleAutoRefresh}
					class="h-8 cursor-pointer gap-1.5 px-2.5 text-xs"
					title={autoRefresh ? '点击暂停实时日志推送' : '点击开启实时日志推送'}
				>
					<span
						class="h-2 w-2 rounded-full {liveStreamStatus === 'connected'
							? 'bg-emerald-500'
							: liveStreamStatus === 'connecting'
								? 'animate-pulse bg-blue-500'
								: liveStreamStatus === 'error'
									? 'bg-amber-500'
									: 'bg-muted-foreground/40'}"
					></span>
					{autoRefresh ? '实时' : '已暂停'}
				</Button>

				<Button
					variant="outline"
					size="icon"
					onclick={handleRefresh}
					disabled={isLoading}
					class="h-8 w-8 cursor-pointer"
					title="刷新日志"
					aria-label="刷新日志"
				>
					<RefreshCw class="h-3.5 w-3.5 {isLoading ? 'animate-spin' : ''}" />
				</Button>

				<Button
					variant="outline"
					size="icon"
					onclick={exportLogs}
					disabled={isLoading || !isAuthenticated}
					class="h-8 w-8 cursor-pointer"
					title="导出内存缓冲区中的当前级别日志（最多 10000 条）"
					aria-label="导出日志"
				>
					<Download class="h-3.5 w-3.5" />
				</Button>
			</div>
		</div>

		{#if authError}
			<div class="border-b bg-red-500/10 px-3 py-1.5 text-xs text-red-600 dark:text-red-400">
				{authError}
			</div>
		{/if}

		<Card.Content class="p-0">
			<LogEntryList
				bind:container={logsContainer}
				logs={filteredLogs}
				{isLoading}
				{isMobile}
				{formatTimestamp}
				onMouseEnter={handleLogsMouseEnter}
				onMouseLeave={handleLogsMouseLeave}
			/>

			{#if totalPages > 1}
				<div
					class="border-t px-3 py-2 {isMobile
						? 'space-y-2'
						: 'flex items-center justify-between gap-4'}"
				>
					<div class="text-muted-foreground text-xs tabular-nums">
						第 {(currentPage - 1) * perPage + 1}–{Math.min(currentPage * perPage, totalLogCount)} 条，共
						{totalLogCount} 条
					</div>
					<div class="flex flex-wrap items-center gap-1.5">
						<Button
							variant="outline"
							size="sm"
							class="h-7 px-2 text-xs"
							onclick={() => goToPage(1)}
							disabled={currentPage === 1 || isLoading}
						>
							首页
						</Button>
						<Button
							variant="outline"
							size="sm"
							class="h-7 px-2 text-xs"
							onclick={() => goToPage(currentPage - 1)}
							disabled={currentPage === 1 || isLoading}
						>
							上一页
						</Button>
						{#each Array.from({ length: Math.min(5, totalPages) }, (_, i) => {
							const startPage = Math.max(1, Math.min(currentPage - 2, totalPages - 4));
							return startPage + i;
						}) as pageNum (pageNum)}
							<Button
								variant={pageNum === currentPage ? 'default' : 'outline'}
								size="sm"
								class="h-7 min-w-7 px-2 text-xs"
								onclick={() => goToPage(pageNum)}
								disabled={isLoading}
							>
								{pageNum}
							</Button>
						{/each}
						<Button
							variant="outline"
							size="sm"
							class="h-7 px-2 text-xs"
							onclick={() => goToPage(currentPage + 1)}
							disabled={currentPage === totalPages || isLoading}
						>
							下一页
						</Button>
						<Button
							variant="outline"
							size="sm"
							class="h-7 px-2 text-xs"
							onclick={() => goToPage(totalPages)}
							disabled={currentPage === totalPages || isLoading}
						>
							末页
						</Button>
					</div>
				</div>
			{/if}
		</Card.Content>
	</Card.Root>
{/if}
