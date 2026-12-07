<script lang="ts">
	import { onMount, type Component } from 'svelte';
	import AppLayout from './layouts/AppLayout.svelte';
	import { goto, installLinkInterceptor, page, resolve, type RouteId } from '$lib/router';

	const routeLoaders: Record<RouteId, () => Promise<{ default: Component }>> = {
		home: () => import('./pages/DashboardPage.svelte'),
		'add-source': () => import('./pages/AddSourcePage.svelte'),
		logs: () => import('./pages/LogsPage.svelte'),
		queue: () => import('./pages/QueuePage.svelte'),
		settings: () => import('./pages/SettingsPage.svelte'),
		'video-sources': () => import('./pages/VideoSourcesPage.svelte'),
		videos: () => import('./pages/VideosPage.svelte'),
		'video-detail': () => import('./pages/VideoDetailPage.svelte')
	};

	const loadedComponents: Partial<Record<RouteId, Component>> = {};
	let ActiveComponent: Component | null = null;
	let loadedRouteId: RouteId | null = null;
	let loadError = false;
	let loadToken = 0;

	async function loadRoute(routeId: RouteId | null) {
		if (!routeId) {
			loadToken += 1;
			loadedRouteId = null;
			ActiveComponent = null;
			loadError = false;
			return;
		}

		if (loadedRouteId === routeId && ActiveComponent) {
			return;
		}

		const cached = loadedComponents[routeId];
		if (cached) {
			loadToken += 1;
			loadedRouteId = routeId;
			ActiveComponent = cached;
			loadError = false;
			return;
		}

		const token = ++loadToken;
		loadError = false;
		try {
			const mod = await routeLoaders[routeId]();
			if (token !== loadToken) return;
			loadedComponents[routeId] = mod.default;
			loadedRouteId = routeId;
			ActiveComponent = mod.default;
		} catch (error) {
			if (token !== loadToken) return;
			console.error('加载页面组件失败:', error);
			loadedRouteId = null;
			ActiveComponent = null;
			loadError = true;
		}
	}

	$: void loadRoute($page.routeId);

	onMount(() => installLinkInterceptor(document));
</script>

<AppLayout>
	{#if ActiveComponent}
		<svelte:component this={ActiveComponent} />
	{:else if $page.routeId === null}
		<div class="flex flex-col items-center justify-center gap-4 py-20 text-center">
			<div class="text-muted-foreground text-5xl font-semibold">404</div>
			<p class="text-muted-foreground text-sm">页面不存在：{$page.url.pathname}</p>
			<button
				type="button"
				class="bg-primary text-primary-foreground hover:bg-primary/90 inline-flex h-9 cursor-pointer items-center justify-center rounded-md px-4 text-sm font-medium"
				onclick={() => goto(resolve('/'))}
			>
				返回首页
			</button>
		</div>
	{:else if loadError}
		<div class="flex flex-col items-center justify-center gap-4 py-20 text-center">
			<p class="text-muted-foreground text-sm">页面资源加载失败，请刷新重试。</p>
			<button
				type="button"
				class="bg-primary text-primary-foreground hover:bg-primary/90 inline-flex h-9 cursor-pointer items-center justify-center rounded-md px-4 text-sm font-medium"
				onclick={() => window.location.reload()}
			>
				刷新页面
			</button>
		</div>
	{/if}
</AppLayout>
