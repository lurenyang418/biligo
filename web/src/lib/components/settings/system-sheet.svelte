<script lang="ts">
	import { Button } from '$lib/components/ui/button';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import { SheetFooter } from '$lib/components/ui/sheet';
	import ResponsiveSheet from '$lib/components/responsive-sheet.svelte';

	import type { MainConfigStore } from '$lib/stores/settings/config.svelte';

	export let store: MainConfigStore;
	export let open = false;
	export let onOpenChange: (open: boolean) => void = () => {};
	export let isMobile = false;
</script>

<!-- 系统设置抽屉 -->
<ResponsiveSheet
	{open}
	{onOpenChange}
	title="系统设置"
	description="扫描间隔、代理与快捷订阅路径设置"
	titleTooltip="调整扫描间隔、网络代理、路径模板和基础系统行为。"
	{isMobile}
>
	<form
		onsubmit={(e) => {
			e.preventDefault();
			store.save();
		}}
		class="flex flex-col {isMobile ? 'h-[calc(90vh-8rem)]' : 'h-[calc(100vh-12rem)]'}"
	>
		<div class="min-h-0 flex-1 space-y-4 overflow-y-auto {isMobile ? 'px-4 py-4' : 'px-6 py-6'}">
			<!-- Basic System Settings -->
			<div class="mt-2 space-y-4">
				<h3 class="text-base font-semibold">基本系统设置</h3>

				<div class="space-y-2">
					<Label for="store.interval">扫描间隔（秒）</Label>
					<Input
						id="store.interval"
						type="number"
						bind:value={store.interval}
						min="0"
						placeholder="1200"
					/>
					<p class="text-muted-foreground text-sm">
						每次自动扫描的时间间隔（设为 0 可关闭定时扫描；若已通过环境变量设置则以环境变量为准）
					</p>
				</div>

				<div class="space-y-2">
					<Label for="network-proxy">网络代理</Label>
					<div class="flex gap-2">
						<Input
							id="network-proxy"
							type="password"
							autocomplete="off"
							spellcheck="false"
							bind:value={store.proxy}
							placeholder="http://127.0.0.1:7890"
						/>
						<Button
							type="button"
							variant="outline"
							onclick={() => store.testProxy()}
							disabled={store.testingProxy || store.saving}
						>
							{store.testingProxy ? '测试中…' : '测试连接'}
						</Button>
					</div>
					<p class="text-muted-foreground text-sm">
						支持 HTTP、HTTPS 和 SOCKS5。留空保存后使用系统代理设置，留空测试时使用已保存的地址。
					</p>
				</div>

				<div class="flex items-center space-x-2">
					<input
						type="checkbox"
						id="scan-deleted-videos"
						bind:checked={store.scanDeletedVideos}
						class="text-primary focus:ring-primary h-4 w-4 rounded border-gray-300"
					/>
					<Label for="scan-deleted-videos" class="text-sm">显示已删除视频</Label>
					<p class="text-muted-foreground ml-2 text-sm">在视频列表中显示已删除的视频</p>
				</div>

				<div class="space-y-3">
					<div class="space-y-1">
						<h4 class="text-sm font-medium">快捷订阅路径模板</h4>
						<p class="text-muted-foreground text-sm">
							添加收藏夹、合集、UP主投稿、番剧、课程源时可直接带出保存路径。支持使用 <code
								>{'{{name}}'}</code
							>
							代表源名称。
						</p>
					</div>

					<div class="grid grid-cols-1 items-start gap-3 md:grid-cols-2">
						<div class="space-y-2">
							<Label for="favorite-quick-subscribe-path">收藏夹快捷订阅路径模板</Label>
							<Input
								id="favorite-quick-subscribe-path"
								type="text"
								bind:value={store.favoriteQuickSubscribePath}
								placeholder={'/Downloads/收藏夹/{{name}}'}
							/>
						</div>

						<div class="space-y-2">
							<Label for="collection-quick-subscribe-path">合集快捷订阅路径模板</Label>
							<Input
								id="collection-quick-subscribe-path"
								type="text"
								bind:value={store.collectionQuickSubscribePath}
								placeholder={'/Downloads/合集/{{name}}'}
							/>
						</div>

						<div class="space-y-2">
							<Label for="submission-quick-subscribe-path">UP主投稿快捷订阅路径模板</Label>
							<Input
								id="submission-quick-subscribe-path"
								type="text"
								bind:value={store.submissionQuickSubscribePath}
								placeholder={'/Downloads/UP投稿/{{name}}'}
							/>
						</div>
						<div class="space-y-2">
							<Label for="bangumi-quick-subscribe-path">番剧快捷订阅路径模板</Label>
							<Input
								id="bangumi-quick-subscribe-path"
								type="text"
								bind:value={store.bangumiQuickSubscribePath}
								placeholder={'/Downloads/番剧/{{name}}'}
							/>
						</div>
						<div class="space-y-2">
							<Label for="pugv-quick-subscribe-path">课程快捷订阅路径模板</Label>
							<Input
								id="pugv-quick-subscribe-path"
								type="text"
								bind:value={store.pugvQuickSubscribePath}
								placeholder={'/Downloads/课程/{{name}}'}
							/>
						</div>
					</div>
				</div>
			</div>
		</div>
		<SheetFooter class={isMobile ? 'pb-safe border-t px-4 pt-3' : 'pb-safe border-t pt-4'}>
			<Button type="submit" disabled={store.saving} class="w-full">
				{store.saving ? '保存中...' : '保存设置'}
			</Button>
		</SheetFooter>
	</form>
</ResponsiveSheet>
