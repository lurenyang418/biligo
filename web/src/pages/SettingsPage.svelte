<script lang="ts">
	import api from '$lib/api';
	import DatabaseSheet from '$lib/components/settings/database-sheet.svelte';
	import NotificationSheet from '$lib/components/settings/notification-sheet.svelte';
	import NamingSheet from '$lib/components/settings/naming-sheet.svelte';
	import QualitySheet from '$lib/components/settings/quality-sheet.svelte';
	import DownloadSheet from '$lib/components/settings/download-sheet.svelte';
	import SystemSheet from '$lib/components/settings/system-sheet.svelte';
	import DanmakuSheet from '$lib/components/settings/danmaku-sheet.svelte';
	import CredentialSheet from '$lib/components/settings/credential-sheet.svelte';
	import { setBreadcrumb } from '$lib/stores/breadcrumb';
	import type { ConfigResponse } from '$lib/types';
	import {
		DownloadIcon,
		FileTextIcon,
		KeyIcon,
		MessageSquareIcon,
		SettingsIcon,
		VideoIcon,
		BellIcon,
		DatabaseIcon
	} from '@lucide/svelte';
	import { onMount } from 'svelte';
	import { runRequest } from '$lib/utils/request.js';
	import { NotificationSettingsStore } from '$lib/stores/settings/notification.svelte';
	import { SettingsNamingStore } from '$lib/stores/settings/naming.svelte';
	import { CredentialSettingsStore } from '$lib/stores/settings/credential.svelte';
	import { MainConfigStore } from '$lib/stores/settings/config.svelte';
	import { DatabaseSettingsStore } from '$lib/stores/settings/database.svelte';
	import { IsMobile } from '$lib/hooks/is-mobile.svelte.js';
	import Loading from '$lib/components/ui/Loading.svelte';
	import { goto, page, resolve } from '$lib/router';

	type SettingSectionId =
		| 'credential'
		| 'system'
		| 'notification'
		| 'quality'
		| 'download'
		| 'naming'
		| 'danmaku'
		| 'database';

	type SettingNavItem = {
		id: SettingSectionId;
		label: string;
		tooltip: string;
		icon: typeof KeyIcon;
	};

	type SettingNavGroup = {
		label: string;
		items: SettingNavItem[];
	};

	const settingGroups: SettingNavGroup[] = [
		{
			label: '账号与常规',
			items: [
				{
					id: 'credential',
					label: '账号凭证',
					tooltip: '填写登录凭证，影响会员画质、互动内容和受限接口访问。',
					icon: KeyIcon
				},
				{
					id: 'system',
					label: '常规与代理',
					tooltip: '调整扫描间隔、网络代理、快捷订阅路径模板和基础系统行为。',
					icon: SettingsIcon
				},
				{
					id: 'notification',
					label: '推送通知',
					tooltip: '配置扫描完成后的推送渠道、测试发送和通知内容。',
					icon: BellIcon
				}
			]
		},
		{
			label: '下载与媒体',
			items: [
				{
					id: 'quality',
					label: '视频质量',
					tooltip: '限制视频与音频清晰度、编码格式和优先选择范围。',
					icon: VideoIcon
				},
				{
					id: 'download',
					label: '下载设置',
					tooltip: '控制下载并发、速率限制和任务执行方式。',
					icon: DownloadIcon
				},
				{
					id: 'naming',
					label: '文件命名',
					tooltip: '调整视频、分页、番剧等文件命名规则，以及目录结构和媒体库兼容方式。',
					icon: FileTextIcon
				},
				{
					id: 'danmaku',
					label: '弹幕设置',
					tooltip: '配置弹幕文件的显示样式、布局参数和同步策略。',
					icon: MessageSquareIcon
				}
			]
		},
		{
			label: '维护',
			items: [
				{
					id: 'database',
					label: '数据库管理',
					tooltip: '查看数据库文件信息与各表数据量；可清理缓存、压缩或备份与恢复数据库。',
					icon: DatabaseIcon
				}
			]
		}
	];

	const allSettingItems = settingGroups.flatMap((group) => group.items);

	let config: ConfigResponse | null = null;
	let loading = false;
	let activeSection: SettingSectionId = 'credential';
	let databaseLoaded = false;

	// 各设置域的状态容器（runes class，见 $lib/stores/settings）
	const notification = new NotificationSettingsStore();
	const naming = new SettingsNamingStore();
	const credential = new CredentialSettingsStore({
		reloadConfig: loadConfig,
		closeSheet: () => {}
	});

	const mainConfig = new MainConfigStore({
		closeSheet: () => {},
		naming
	});

	const database = new DatabaseSettingsStore();

	function getProxiedImageUrl(originalUrl: string): string {
		if (!originalUrl) return '';
		return `/api/proxy/image?url=${encodeURIComponent(originalUrl)}`;
	}

	function resolveSection(value: string | null): SettingSectionId {
		if (value && allSettingItems.some((item) => item.id === value)) {
			return value as SettingSectionId;
		}
		return 'credential';
	}

	function selectSection(id: SettingSectionId) {
		if (activeSection === id) return;
		activeSection = id;
		const target = id === 'credential' ? '/settings' : `/settings?tab=${id}`;
		void goto(resolve(target), { replaceState: true });
	}

	const isMobileQuery = new IsMobile();
	let isMobile = false;
	// eslint-disable-next-line svelte/no-immutable-reactive-statements
	$: isMobile = isMobileQuery.current;

	$: {
		const tabParam = $page.url.searchParams.get('tab');
		const nextSection = resolveSection(tabParam);
		if (tabParam && nextSection !== activeSection) {
			activeSection = nextSection;
		}
	}

	onMount(async () => {
		setBreadcrumb([
			{ label: '主页', href: '/' },
			{ label: '设置', isActive: true }
		]);
		activeSection = resolveSection($page.url.searchParams.get('tab'));

		await loadConfig();
		await Promise.all([
			credential.checkCurrentUser(),
			notification.loadStatus(),
			notification.loadConfig()
		]);
	});

	async function loadConfig() {
		const response = await runRequest(() => api.getConfig(), {
			setLoading: (value) => (loading = value),
			context: '加载配置失败'
		});
		if (!response) return;

		config = response.data;
		mainConfig.applyFromConfig(config);
		naming.applyFromConfig(config);
		credential.applyFromConfig(config);
		mainConfig.rememberLoadedValues();
	}

	// 命名模板变化时按需刷新预览
	$: naming.refreshOnChange(naming.signature, activeSection === 'naming');

	$: if (activeSection === 'database' && !databaseLoaded) {
		databaseLoaded = true;
		database.loadAll();
	}
</script>

<svelte:head>
	<title>设置</title>
</svelte:head>

<div class="mx-auto max-w-6xl py-2">
	{#if loading && !config}
		<div class="bg-card rounded-xl border p-8 shadow-sm">
			<Loading />
		</div>
	{:else}
		<!-- 移动端横向分组切换 -->
		<div class="-mx-1 mb-4 flex gap-1.5 overflow-x-auto px-1 pb-1 md:hidden">
			{#each allSettingItems as item (item.id)}
				{@const active = activeSection === item.id}
				<button
					type="button"
					onclick={() => selectSection(item.id)}
					class="flex shrink-0 cursor-pointer items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors {active
						? 'border-primary bg-primary text-primary-foreground'
						: 'bg-card text-muted-foreground hover:bg-accent hover:text-foreground'}"
				>
					<svelte:component this={item.icon} class="h-3.5 w-3.5" />
					<span>{item.label}</span>
					{#if item.id === 'credential'}
						<span
							class="h-1.5 w-1.5 rounded-full {credential.currentUser
								? 'bg-emerald-400'
								: 'bg-amber-400'}"
						></span>
					{:else if item.id === 'notification' && notification.enabled && notification.activeChannel !== 'none'}
						<span class="h-1.5 w-1.5 rounded-full bg-emerald-400"></span>
					{/if}
				</button>
			{/each}
		</div>

		<div class="flex flex-col gap-6 md:flex-row md:items-start">
			<!-- 桌面端左侧分类导航 -->
			<aside class="hidden w-52 shrink-0 md:sticky md:top-4 md:block">
				<nav class="space-y-5" aria-label="设置分类">
					{#each settingGroups as group (group.label)}
						<div class="space-y-1">
							<div class="text-muted-foreground/80 px-2.5 pb-1 text-xs font-medium tracking-wide">
								{group.label}
							</div>
							{#each group.items as item (item.id)}
								{@const active = activeSection === item.id}
								<button
									type="button"
									title={item.tooltip}
									onclick={() => selectSection(item.id)}
									aria-current={active ? 'page' : undefined}
									class="flex w-full cursor-pointer items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-left text-sm transition-colors {active
										? 'bg-accent text-foreground font-medium'
										: 'text-muted-foreground hover:bg-accent/50 hover:text-foreground'}"
								>
									<span class="flex min-w-0 items-center gap-2.5">
										<svelte:component
											this={item.icon}
											class="h-4 w-4 shrink-0 {active
												? 'text-foreground'
												: 'text-muted-foreground'}"
										/>
										<span class="truncate">{item.label}</span>
									</span>
									{#if item.id === 'credential'}
										<span
											class="h-2 w-2 shrink-0 rounded-full {credential.currentUser
												? 'bg-emerald-500'
												: 'bg-amber-500'}"
											title={credential.currentUser ? '已登录' : '未配置登录凭证'}
										></span>
									{:else if item.id === 'notification' && notification.enabled && notification.activeChannel !== 'none'}
										<span
											class="h-2 w-2 shrink-0 rounded-full bg-emerald-500"
											title="推送通知已开启"
										></span>
									{/if}
								</button>
							{/each}
						</div>
					{/each}
				</nav>
			</aside>

			<!-- 右侧主设置内容区 -->
			<div class="min-w-0 flex-1">
				<CredentialSheet
					open={activeSection === 'credential'}
					{isMobile}
					store={credential}
					{getProxiedImageUrl}
				/>

				<SystemSheet open={activeSection === 'system'} {isMobile} store={mainConfig} />

				<NotificationSheet
					open={activeSection === 'notification'}
					{isMobile}
					store={notification}
				/>

				<QualitySheet open={activeSection === 'quality'} {isMobile} store={mainConfig} />

				<DownloadSheet open={activeSection === 'download'} {isMobile} store={mainConfig} />

				<NamingSheet
					open={activeSection === 'naming'}
					{isMobile}
					store={naming}
					saving={mainConfig.saving}
					onSave={() => mainConfig.save()}
				/>

				<DanmakuSheet open={activeSection === 'danmaku'} {isMobile} store={mainConfig} />

				<DatabaseSheet open={activeSection === 'database'} {isMobile} store={database} />
			</div>
		</div>
	{/if}
</div>
