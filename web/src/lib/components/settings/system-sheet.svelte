<script lang="ts">
	import { Badge } from '$lib/components/ui/badge';
	import { Button } from '$lib/components/ui/button';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import { Switch } from '$lib/components/ui/switch';
	import ResponsiveSheet from '$lib/components/responsive-sheet.svelte';
	import FolderIcon from '@lucide/svelte/icons/folder';
	import GlobeIcon from '@lucide/svelte/icons/globe';
	import type { MainConfigStore } from '$lib/stores/settings/config.svelte';

	interface Props {
		store: MainConfigStore;
		open?: boolean;
		onOpenChange?: (open: boolean) => void;
		isMobile?: boolean;
	}

	let { store, open = false, onOpenChange = () => {}, isMobile = false }: Props = $props();
</script>

<!-- 常规与代理设置面板 -->
<ResponsiveSheet
	{open}
	{onOpenChange}
	title="常规与代理"
	description="定时扫描间隔、网络代理与快捷订阅路径模板"
	titleTooltip="调整扫描间隔、网络代理、路径模板和基础系统行为。"
	{isMobile}
>
	<form
		onsubmit={(e) => {
			e.preventDefault();
			store.save();
		}}
		class="flex flex-col"
	>
		<div class="space-y-4 {isMobile ? 'px-4 py-4' : 'px-6 py-5'}">
			<!-- 1. 扫描与代理 -->
			<section class="bg-muted/20 space-y-3.5 rounded-xl border p-4">
				<div class="flex items-center justify-between gap-2">
					<div class="flex items-center gap-1.5 text-sm font-medium" data-glossary-ignore="true">
						<GlobeIcon class="text-muted-foreground h-4 w-4" />
						<span>扫描与网络</span>
					</div>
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
						<Label
							for="system-interval"
							class="text-muted-foreground text-xs"
							title="自动扫描周期（秒），设为 0 关闭定时扫描；若设置了环境变量则以环境变量为准"
							data-glossary-ignore="true"
						>
							扫描间隔 (秒)
						</Label>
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
								variant="outline"
								class="h-9 shrink-0 cursor-pointer px-3 text-xs"
								onclick={() => store.testProxy()}
								disabled={store.testingProxy || store.saving}
							>
								{store.testingProxy ? '测试中…' : '测试连接'}
							</Button>
						</div>
					</div>
				</div>
			</section>

			<!-- 2. 快捷订阅路径模板 -->
			<section class="bg-muted/20 space-y-3 rounded-xl border p-4">
				<div class="flex flex-wrap items-center justify-between gap-2">
					<div class="flex items-center gap-1.5 text-sm font-medium" data-glossary-ignore="true">
						<FolderIcon class="text-muted-foreground h-4 w-4" />
						<span>快捷订阅路径模板</span>
					</div>
					<Badge variant="outline" class="h-5 font-mono text-[11px] font-normal">
						{'支持 {{name}} 变量'}
					</Badge>
				</div>

				<div class="grid grid-cols-1 gap-3 md:grid-cols-2">
					<div class="space-y-1">
						<Label
							for="favorite-quick-subscribe-path"
							class="text-muted-foreground text-xs"
							data-glossary-ignore="true"
						>
							收藏夹
						</Label>
						<Input
							id="favorite-quick-subscribe-path"
							type="text"
							class="h-9 font-mono text-xs"
							bind:value={store.favoriteQuickSubscribePath}
							placeholder={'/Downloads/收藏夹/{{name}}'}
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="collection-quick-subscribe-path"
							class="text-muted-foreground text-xs"
							data-glossary-ignore="true"
						>
							合集
						</Label>
						<Input
							id="collection-quick-subscribe-path"
							type="text"
							class="h-9 font-mono text-xs"
							bind:value={store.collectionQuickSubscribePath}
							placeholder={'/Downloads/合集/{{name}}'}
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="submission-quick-subscribe-path"
							class="text-muted-foreground text-xs"
							data-glossary-ignore="true"
						>
							UP 主投稿
						</Label>
						<Input
							id="submission-quick-subscribe-path"
							type="text"
							class="h-9 font-mono text-xs"
							bind:value={store.submissionQuickSubscribePath}
							placeholder={'/Downloads/UP投稿/{{name}}'}
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="bangumi-quick-subscribe-path"
							class="text-muted-foreground text-xs"
							data-glossary-ignore="true"
						>
							番剧
						</Label>
						<Input
							id="bangumi-quick-subscribe-path"
							type="text"
							class="h-9 font-mono text-xs"
							bind:value={store.bangumiQuickSubscribePath}
							placeholder={'/Downloads/番剧/{{name}}'}
						/>
					</div>

					<div class="space-y-1 md:col-span-2">
						<Label
							for="pugv-quick-subscribe-path"
							class="text-muted-foreground text-xs"
							data-glossary-ignore="true"
						>
							课程
						</Label>
						<Input
							id="pugv-quick-subscribe-path"
							type="text"
							class="h-9 font-mono text-xs"
							bind:value={store.pugvQuickSubscribePath}
							placeholder={'/Downloads/课程/{{name}}'}
						/>
					</div>
				</div>
			</section>
		</div>

		<div
			class="bg-muted/20 flex items-center justify-end border-t {isMobile
				? 'px-4 py-3'
				: 'px-6 py-3.5'}"
		>
			<Button
				type="submit"
				disabled={store.saving}
				class="cursor-pointer {isMobile ? 'w-full' : 'min-w-[120px]'}"
			>
				{store.saving ? '保存中...' : '保存设置'}
			</Button>
		</div>
	</form>
</ResponsiveSheet>
