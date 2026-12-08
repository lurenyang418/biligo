<script lang="ts">
	import '../app.css';
	import { goto, page, resolve, type Pathname, type RouteId } from '$lib/router';
	import { clearAll } from '$lib/stores/filter';
	import { Toaster } from '$lib/components/ui/sonner/index.js';
	import * as Tooltip from '$lib/components/ui/tooltip/index.js';
	import { breadcrumbStore } from '$lib/stores/breadcrumb';
	import BreadCrumb from '$lib/components/bread-crumb.svelte';
	import { videoSourceStore, setVideoSources } from '$lib/stores/video-source';
	import { onDestroy, onMount } from 'svelte';
	import api from '$lib/api';
	import { toast } from 'svelte-sonner';
	import type { ApiError, BetaImageUpdateStatusResponse } from '$lib/types';
	import {
		BarChart3,
		Database,
		FileText,
		ListTodo,
		LogOut,
		Menu,
		RefreshCw,
		Settings,
		Video,
		X
	} from '@lucide/svelte';
	import ResponsiveButton from '$lib/components/responsive-button.svelte';
	import { initTheme } from '$lib/stores/theme';
	import ThemeToggle from '$lib/components/theme-toggle.svelte';
	import { APP_VERSION } from '$lib/generated/app-version';
	import { formatTimestampOrFallback } from '$lib/utils/timezone';
	import { installGlossaryTooltips } from '$lib/utils/glossary-tooltip';

	type NavItem = {
		label: string;
		href: Pathname;
		icon: typeof BarChart3;
		routes: RouteId[];
	};

	const NAV_ITEMS: NavItem[] = [
		{ label: '仪表盘', href: '/', icon: BarChart3, routes: ['home'] },
		{ label: '视频', href: '/videos', icon: Video, routes: ['videos', 'video-detail'] },
		{
			label: '视频源',
			href: '/video-sources',
			icon: Database,
			routes: ['video-sources', 'add-source']
		},
		{ label: '任务队列', href: '/queue', icon: ListTodo, routes: ['queue'] },
		{ label: '日志', href: '/logs', icon: FileText, routes: ['logs'] },
		{ label: '设置', href: '/settings', icon: Settings, routes: ['settings'] }
	];

	let dataLoaded = false;
	let isAuthenticated = false;
	let betaImageUpdateStatus: BetaImageUpdateStatusResponse | null = null;
	let showVersionTooltip = false;
	let versionBadgeContainer: HTMLDivElement | null = null;
	let cleanupGlossaryTooltips: (() => void) | null = null;
	let mobileMenuOpen = false;

	$: showSubPageBreadcrumb =
		isAuthenticated &&
		$breadcrumbStore.length > 1 &&
		($page.routeId === 'video-detail' || $page.routeId === 'add-source');

	function isNavActive(item: NavItem, routeId: RouteId | null): boolean {
		return routeId !== null && item.routes.includes(routeId);
	}

	function isModifiedClick(event: MouseEvent): boolean {
		return event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey;
	}

	function handleLogoClick(event: MouseEvent) {
		if (isModifiedClick(event)) return;
		event.preventDefault();
		clearAll();
		mobileMenuOpen = false;
		goto(resolve('/'));
	}

	function handleNavClick(event: MouseEvent) {
		if (isModifiedClick(event)) return;
		mobileMenuOpen = false;
	}

	// 退出登录
	function handleLogout() {
		api.setAuthToken('');
		isAuthenticated = false;
		mobileMenuOpen = false;
		goto(resolve('/'));
		window.location.reload(); // 重新加载页面以清除状态
	}

	// 检查认证状态
	async function checkAuthStatus() {
		const token = localStorage.getItem('auth_token');
		if (token) {
			api.setAuthToken(token);
			try {
				await api.getVideoSources();
				isAuthenticated = true;
				checkBetaImageUpdateStatus();
				if (!$videoSourceStore) {
					setVideoSources((await api.getVideoSources()).data);
				}
			} catch (error) {
				console.error('Token验证失败:', error);
				if ((error as ApiError).status === 401) {
					isAuthenticated = false;
					api.setAuthToken('');
					localStorage.removeItem('auth_token');
				} else {
					toast.error('加载视频来源失败', {
						description: (error as ApiError).message
					});
				}
			}
		} else {
			isAuthenticated = false;
		}
		dataLoaded = true;
	}

	function getVersionBadgeTitle() {
		const base = `当前版本：${APP_VERSION}`;
		if (!betaImageUpdateStatus) {
			return base;
		}
		if (betaImageUpdateStatus.error) {
			return `${base}\n更新检查失败：${betaImageUpdateStatus.error}`;
		}

		function formatUpdateTime(ts?: string | null): string {
			return formatTimestampOrFallback(ts, 'Asia/Shanghai', 'datetime', ts ?? '未知').replaceAll(
				'/',
				'-'
			);
		}

		const channel = betaImageUpdateStatus.release_channel ?? '未知';
		const channelLabel =
			channel === 'stable'
				? '正式版'
				: channel === 'beta'
					? '测试版'
					: channel === 'dev'
						? '开发版'
						: channel;

		const local = formatUpdateTime(betaImageUpdateStatus.local_built_at);
		const remote = formatUpdateTime(betaImageUpdateStatus.remote_pushed_at);
		const tag = betaImageUpdateStatus.checked_tag ?? '未知';
		const hint = betaImageUpdateStatus.update_available
			? `发现${channelLabel}镜像更新`
			: `${channelLabel}镜像已是最新`;
		return `${base}\n渠道：${channelLabel}（${tag}）\n${hint}\n当前版本构建时间：${local}\n仓库推送时间：${remote}`;
	}

	async function checkBetaImageUpdateStatus() {
		if (!isAuthenticated) return;

		try {
			const result = await api.getBetaImageUpdateStatus();
			betaImageUpdateStatus = result.data;
		} catch {
			// 静默失败，避免影响主流程
		}
	}

	function toggleVersionTooltip() {
		showVersionTooltip = !showVersionTooltip;
	}

	function handleDocumentClick(event: MouseEvent) {
		if (!showVersionTooltip) return;
		const target = event.target;
		if (!(target instanceof Node)) return;
		if (versionBadgeContainer && versionBadgeContainer.contains(target)) return;
		showVersionTooltip = false;
	}

	onMount(async () => {
		initTheme();
		cleanupGlossaryTooltips = installGlossaryTooltips(document);
		await checkAuthStatus();
		window.addEventListener('login-success', () => {
			isAuthenticated = true;
			checkAuthStatus();
		});
	});

	onMount(() => {
		document.addEventListener('click', handleDocumentClick);
	});

	onDestroy(() => {
		document.removeEventListener('click', handleDocumentClick);
		cleanupGlossaryTooltips?.();
		cleanupGlossaryTooltips = null;
	});
</script>

<Toaster />

<Tooltip.Provider>
	<div
		class="prevent-horizontal-scroll bg-background flex h-screen w-full flex-col overflow-hidden"
	>
		{#if isAuthenticated}
			<header
				class="bg-background/95 supports-[backdrop-filter]:bg-background/60 sticky top-0 z-50 w-full shrink-0 border-b backdrop-blur"
			>
				<div
					class="mx-auto flex h-14 w-full max-w-[1600px] items-center justify-between gap-3 px-4 sm:px-6"
				>
					<div class="flex min-w-0 items-center gap-4 lg:gap-6">
						<a
							href={resolve('/')}
							class="flex shrink-0 items-center gap-2 hover:cursor-pointer"
							onclick={handleLogoClick}
						>
							<img src="/favicon.png" alt="" class="h-6 w-6 rounded" />
							<span class="text-sm font-semibold tracking-tight">biligo</span>
						</a>

						<nav class="hidden items-center gap-1 md:flex" aria-label="主导航">
							{#each NAV_ITEMS as item (item.href)}
								{@const active = isNavActive(item, $page.routeId)}
								<a
									href={resolve(item.href)}
									onclick={handleNavClick}
									aria-current={active ? 'page' : undefined}
									class="flex cursor-pointer items-center gap-1.5 rounded-md px-3 py-1.5 text-sm transition-colors {active
										? 'bg-accent text-foreground font-medium'
										: 'text-muted-foreground hover:bg-accent/50 hover:text-foreground'}"
								>
									<svelte:component this={item.icon} class="h-4 w-4" />
									<span>{item.label}</span>
								</a>
							{/each}
						</nav>
					</div>

					<div class="flex shrink-0 items-center gap-1.5 sm:gap-2">
						<ThemeToggle />
						{#if betaImageUpdateStatus?.update_available}
							<div class="relative" bind:this={versionBadgeContainer}>
								<button
									type="button"
									class="border-border bg-background hover:bg-accent relative flex h-8 w-8 cursor-pointer items-center justify-center rounded-md border"
									title={getVersionBadgeTitle()}
									aria-label="发现新版本"
									onclick={toggleVersionTooltip}
									onkeydown={(e) => {
										if (e.key === 'Enter' || e.key === ' ') {
											e.preventDefault();
											toggleVersionTooltip();
										} else if (e.key === 'Escape') {
											showVersionTooltip = false;
										}
									}}
								>
									<RefreshCw class="h-4 w-4" />
									{#if betaImageUpdateStatus?.release_channel}
										<span
											class="border-border bg-background text-muted-foreground pointer-events-none absolute -right-1 -bottom-1 rounded border px-1 text-[10px] leading-[14px]"
										>
											{betaImageUpdateStatus.release_channel === 'stable'
												? '正'
												: betaImageUpdateStatus.release_channel === 'beta'
													? '测'
													: betaImageUpdateStatus.release_channel === 'dev'
														? '开'
														: betaImageUpdateStatus.release_channel}
										</span>
									{/if}
									<span
										class="bg-destructive border-background absolute -top-1 -right-1 h-2 w-2 rounded-full border-2"
										aria-label="发现更新"
									></span>
								</button>
								{#if showVersionTooltip}
									<div
										class="border-border bg-background fixed inset-x-4 top-[60px] z-50 max-h-[calc(100vh-80px)] overflow-auto rounded-lg border p-3 text-xs shadow-xl sm:absolute sm:inset-x-auto sm:top-full sm:right-0 sm:left-auto sm:mt-2 sm:max-h-[70vh] sm:w-[min(360px,calc(100vw-2rem))]"
									>
										<div class="leading-relaxed whitespace-pre-wrap">
											{getVersionBadgeTitle()}
										</div>
									</div>
								{/if}
							</div>
						{/if}
						<ResponsiveButton
							size="sm"
							variant="outline"
							onclick={handleLogout}
							icon={LogOut}
							title="退出"
						/>
						<button
							type="button"
							class="border-border bg-background hover:bg-accent flex h-8 w-8 cursor-pointer items-center justify-center rounded-md border md:hidden"
							aria-label={mobileMenuOpen ? '关闭导航菜单' : '打开导航菜单'}
							aria-expanded={mobileMenuOpen}
							onclick={() => (mobileMenuOpen = !mobileMenuOpen)}
						>
							{#if mobileMenuOpen}
								<X class="h-4 w-4" />
							{:else}
								<Menu class="h-4 w-4" />
							{/if}
						</button>
					</div>
				</div>

				{#if mobileMenuOpen}
					<nav
						class="border-border bg-background grid grid-cols-2 gap-1 border-t p-2 md:hidden"
						aria-label="移动端导航"
					>
						{#each NAV_ITEMS as item (item.href)}
							{@const active = isNavActive(item, $page.routeId)}
							<a
								href={resolve(item.href)}
								onclick={handleNavClick}
								aria-current={active ? 'page' : undefined}
								class="flex cursor-pointer items-center gap-2 rounded-md px-3 py-2 text-sm transition-colors {active
									? 'bg-accent text-foreground font-medium'
									: 'text-muted-foreground hover:bg-accent/50 hover:text-foreground'}"
							>
								<svelte:component this={item.icon} class="h-4 w-4" />
								<span>{item.label}</span>
							</a>
						{/each}
					</nav>
				{/if}
			</header>
		{/if}

		<main class="bg-background smooth-scroll flex-1 overflow-auto">
			<div class="mx-auto w-full max-w-[1600px] px-4 py-3 sm:px-6 sm:py-4">
				{#if showSubPageBreadcrumb}
					<div class="mb-3">
						<BreadCrumb items={$breadcrumbStore} />
					</div>
				{/if}
				{#if dataLoaded}
					<slot />
				{/if}
			</div>
		</main>
	</div>
</Tooltip.Provider>
