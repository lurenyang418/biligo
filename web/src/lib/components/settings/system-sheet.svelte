<script lang="ts">
	import { Badge } from '$lib/components/ui/badge';
	import { Button } from '$lib/components/ui/button';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import { Switch } from '$lib/components/ui/switch';
	import ResponsiveSheet from '$lib/components/responsive-sheet.svelte';
	import FolderIcon from '@lucide/svelte/icons/folder';
	import GraduationCapIcon from '@lucide/svelte/icons/graduation-cap';
	import HeartIcon from '@lucide/svelte/icons/heart';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import SaveIcon from '@lucide/svelte/icons/save';
	import TvIcon from '@lucide/svelte/icons/tv';
	import UserIcon from '@lucide/svelte/icons/user';
	import WifiIcon from '@lucide/svelte/icons/wifi';
	import type { MainConfigStore } from '$lib/stores/settings/config.svelte';

	interface Props {
		store: MainConfigStore;
		open?: boolean;
		onOpenChange?: (open: boolean) => void;
		isMobile?: boolean;
	}

	let { store, open = false, onOpenChange = () => {}, isMobile = false }: Props = $props();

	const intervalHint = $derived.by(() => {
		const sec = Number(store.interval);
		if (!Number.isFinite(sec) || sec <= 0) return '定时扫描已关闭';
		if (sec < 60) return `${sec} 秒`;
		if (sec < 3600) {
			const min = Math.round((sec / 60) * 10) / 10;
			return `约 ${min} 分钟`;
		}
		const hrs = Math.round((sec / 3600) * 10) / 10;
		return `约 ${hrs} 小时`;
	});
</script>

<!-- 常规与代理设置面板 -->
<ResponsiveSheet
	{open}
	{onOpenChange}
	title="常规与代理"
	titleTooltip="调整扫描间隔、网络代理、路径模板和基础系统行为。"
	{isMobile}
>
	<Button
		slot="header-actions"
		type="button"
		size="icon"
		disabled={store.saving}
		title={store.saving ? '保存中...' : '保存设置'}
		aria-label={store.saving ? '保存中...' : '保存设置'}
		class="h-8 w-8 cursor-pointer"
		onclick={() => store.save()}
	>
		{#if store.saving}
			<LoaderCircleIcon class="h-4 w-4 animate-spin" />
		{:else}
			<SaveIcon class="h-4 w-4" />
		{/if}
	</Button>
	<form
		onsubmit={(e) => {
			e.preventDefault();
			store.save();
		}}
		class="flex flex-col"
	>
		<div class="space-y-5 {isMobile ? 'px-4 py-4' : 'px-6 py-5'}">
			<!-- 1. 扫描与网络 -->
			<section class="space-y-3">
				<div class="flex items-center justify-between gap-2">
					<h3 class="text-muted-foreground text-xs font-medium" data-glossary-ignore="true">
						扫描与网络
					</h3>
					<label
						for="scan-deleted-videos"
						class="flex cursor-pointer items-center gap-2 text-xs"
						title="启用后在视频列表中显示已标记删除的视频"
						data-glossary-ignore="true"
					>
						<span class="text-muted-foreground" data-glossary-ignore="true">显示已删除视频</span>
						<Switch id="scan-deleted-videos" bind:checked={store.scanDeletedVideos} />
					</label>
				</div>

				<div class="grid grid-cols-1 gap-3 md:grid-cols-3">
					<div class="space-y-1">
						<div class="flex items-center justify-between gap-2">
							<Label
								for="system-interval"
								class="text-muted-foreground text-xs"
								title="自动扫描周期（秒），设为 0 关闭定时扫描；若设置了环境变量则以环境变量为准"
								data-glossary-ignore="true"
							>
								扫描间隔 (秒)
							</Label>
							<span class="text-muted-foreground/80 text-[11px] tabular-nums">{intervalHint}</span>
						</div>
						<Input
							id="system-interval"
							type="number"
							class="h-9 tabular-nums"
							bind:value={store.interval}
							min="0"
							placeholder="1200"
						/>
					</div>

					<div class="space-y-1 md:col-span-2">
						<Label
							for="network-proxy"
							class="text-muted-foreground text-xs"
							title="支持 HTTP / HTTPS / SOCKS5；留空保存使用系统代理，留空测试使用已保存地址"
							data-glossary-ignore="true"
						>
							网络代理
						</Label>
						<div class="flex gap-2">
							<Input
								id="network-proxy"
								type="password"
								class="h-9 font-mono text-xs"
								autocomplete="off"
								spellcheck="false"
								bind:value={store.proxy}
								placeholder="http://127.0.0.1:7890"
							/>
							<Button
								type="button"
								size="icon"
								variant="outline"
								class="h-9 w-9 shrink-0 cursor-pointer"
								title={store.testingProxy ? '测试中…' : '测试代理连接'}
								aria-label="测试代理连接"
								onclick={() => store.testProxy()}
								disabled={store.testingProxy || store.saving}
							>
								{#if store.testingProxy}
									<LoaderCircleIcon class="h-4 w-4 animate-spin" />
								{:else}
									<WifiIcon class="h-4 w-4" />
								{/if}
							</Button>
						</div>
					</div>
				</div>
			</section>

			<!-- 2. 快捷订阅路径模板（对齐单列列表） -->
			<section class="space-y-2.5 border-t pt-4">
				<div class="flex items-center justify-between gap-2">
					<h3 class="text-muted-foreground text-xs font-medium" data-glossary-ignore="true">
						快捷订阅路径模板
					</h3>
					<Badge variant="outline" class="h-5 font-mono text-[11px] font-normal">
						{'支持 {{name}} 变量'}
					</Badge>
				</div>

				<div class="space-y-2">
					<div class="flex flex-col gap-1 sm:flex-row sm:items-center sm:gap-3">
						<Label
							for="favorite-quick-subscribe-path"
							class="text-muted-foreground flex shrink-0 items-center gap-1.5 text-xs sm:w-24"
							data-glossary-ignore="true"
						>
							<HeartIcon class="h-3.5 w-3.5 shrink-0 opacity-75" />
							<span>收藏夹</span>
						</Label>
						<Input
							id="favorite-quick-subscribe-path"
							type="text"
							class="h-9 flex-1 font-mono text-xs"
							bind:value={store.favoriteQuickSubscribePath}
							placeholder={'/Downloads/收藏夹/{{name}}'}
						/>
					</div>

					<div class="flex flex-col gap-1 sm:flex-row sm:items-center sm:gap-3">
						<Label
							for="collection-quick-subscribe-path"
							class="text-muted-foreground flex shrink-0 items-center gap-1.5 text-xs sm:w-24"
							data-glossary-ignore="true"
						>
							<FolderIcon class="h-3.5 w-3.5 shrink-0 opacity-75" />
							<span>合集</span>
						</Label>
						<Input
							id="collection-quick-subscribe-path"
							type="text"
							class="h-9 flex-1 font-mono text-xs"
							bind:value={store.collectionQuickSubscribePath}
							placeholder={'/Downloads/合集/{{name}}'}
						/>
					</div>

					<div class="flex flex-col gap-1 sm:flex-row sm:items-center sm:gap-3">
						<Label
							for="submission-quick-subscribe-path"
							class="text-muted-foreground flex shrink-0 items-center gap-1.5 text-xs sm:w-24"
							data-glossary-ignore="true"
						>
							<UserIcon class="h-3.5 w-3.5 shrink-0 opacity-75" />
							<span>UP 主投稿</span>
						</Label>
						<Input
							id="submission-quick-subscribe-path"
							type="text"
							class="h-9 flex-1 font-mono text-xs"
							bind:value={store.submissionQuickSubscribePath}
							placeholder={'/Downloads/UP投稿/{{name}}'}
						/>
					</div>

					<div class="flex flex-col gap-1 sm:flex-row sm:items-center sm:gap-3">
						<Label
							for="bangumi-quick-subscribe-path"
							class="text-muted-foreground flex shrink-0 items-center gap-1.5 text-xs sm:w-24"
							data-glossary-ignore="true"
						>
							<TvIcon class="h-3.5 w-3.5 shrink-0 opacity-75" />
							<span>番剧</span>
						</Label>
						<Input
							id="bangumi-quick-subscribe-path"
							type="text"
							class="h-9 flex-1 font-mono text-xs"
							bind:value={store.bangumiQuickSubscribePath}
							placeholder={'/Downloads/番剧/{{name}}'}
						/>
					</div>

					<div class="flex flex-col gap-1 sm:flex-row sm:items-center sm:gap-3">
						<Label
							for="pugv-quick-subscribe-path"
							class="text-muted-foreground flex shrink-0 items-center gap-1.5 text-xs sm:w-24"
							data-glossary-ignore="true"
						>
							<GraduationCapIcon class="h-3.5 w-3.5 shrink-0 opacity-75" />
							<span>课程</span>
						</Label>
						<Input
							id="pugv-quick-subscribe-path"
							type="text"
							class="h-9 flex-1 font-mono text-xs"
							bind:value={store.pugvQuickSubscribePath}
							placeholder={'/Downloads/课程/{{name}}'}
						/>
					</div>
				</div>
			</section>
		</div>
	</form>
</ResponsiveSheet>
