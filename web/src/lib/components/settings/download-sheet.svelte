<script lang="ts">
	import { Button } from '$lib/components/ui/button';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import { Switch } from '$lib/components/ui/switch';
	import ResponsiveSheet from '$lib/components/responsive-sheet.svelte';
	import GaugeIcon from '@lucide/svelte/icons/gauge';
	import LayersIcon from '@lucide/svelte/icons/layers';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import SaveIcon from '@lucide/svelte/icons/save';
	import type { MainConfigStore } from '$lib/stores/settings/config.svelte';

	interface Props {
		store: MainConfigStore;
		open?: boolean;
		onOpenChange?: (open: boolean) => void;
		isMobile?: boolean;
	}

	let { store, open = false, onOpenChange = () => {}, isMobile = false }: Props = $props();
</script>

<!-- 下载设置抽屉 / 内联面板 -->
<ResponsiveSheet
	{open}
	{onOpenChange}
	title="下载设置"
	titleTooltip="控制下载并发、速率限制、任务执行方式和下载器行为。"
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
		<div class="space-y-4 {isMobile ? 'px-4 py-4' : 'px-6 py-5'}">
			<div class="grid grid-cols-1 gap-3.5 lg:grid-cols-2">
				<!-- 左卡：下载并发 -->
				<div class="bg-muted/20 flex flex-col justify-between gap-3.5 rounded-xl border p-4">
					<div class="space-y-3.5">
						<div class="flex items-center justify-between gap-3">
							<div
								class="flex items-center gap-1.5 text-sm font-medium"
								data-glossary-ignore="true"
							>
								<LayersIcon class="text-muted-foreground h-4 w-4" />
								<span>并发下载</span>
							</div>
							<label
								for="parallel-download"
								class="flex cursor-pointer items-center gap-2 text-xs"
								title="关闭后单文件按顺序下载，仍支持断点续传"
								data-glossary-ignore="true"
							>
								<span class="text-muted-foreground" data-glossary-ignore="true">多线程分片</span>
								<Switch id="parallel-download" bind:checked={store.parallelDownloadEnabled} />
							</label>
						</div>

						<div class="grid grid-cols-3 gap-2.5">
							<div
								class="space-y-1.5 transition-opacity {store.parallelDownloadEnabled
									? ''
									: 'opacity-50'}"
							>
								<Label
									for="threads"
									class="text-muted-foreground text-xs"
									title="单个文件的并发连接数（1–32）"
									data-glossary-ignore="true"
								>
									单文件线程
								</Label>
								<Input
									id="threads"
									type="number"
									class="h-9 tabular-nums"
									bind:value={store.parallelDownloadThreads}
									disabled={!store.parallelDownloadEnabled}
									min="1"
									max="32"
									placeholder="4"
								/>
							</div>

							<div class="space-y-1.5">
								<Label
									for="concurrent-video"
									class="text-muted-foreground text-xs"
									title="同时处理的视频数量（建议 1–5）"
									data-glossary-ignore="true"
								>
									视频并发
								</Label>
								<Input
									id="concurrent-video"
									type="number"
									class="h-9 tabular-nums"
									bind:value={store.concurrentVideo}
									min="1"
									max="10"
									placeholder="2"
								/>
							</div>

							<div class="space-y-1.5">
								<Label
									for="concurrent-page"
									class="text-muted-foreground text-xs"
									title="每个视频内的并发分页数（建议 1–3）"
									data-glossary-ignore="true"
								>
									分页并发
								</Label>
								<Input
									id="concurrent-page"
									type="number"
									class="h-9 tabular-nums"
									bind:value={store.concurrentPage}
									min="1"
									max="10"
									placeholder="1"
								/>
							</div>
						</div>
					</div>

					<div
						class="text-muted-foreground flex items-center justify-between gap-2 border-t pt-2.5 text-xs"
						title="理论峰值 = 单文件线程 × 视频并发 × 分页并发，实际受带宽与源站限制"
						data-glossary-ignore="true"
					>
						<span>预估峰值连接</span>
						<span class="tabular-nums">
							<strong class="text-foreground font-semibold">{store.estimatedMaxConnections}</strong>
							<span class="ml-1 opacity-75">
								({store.effectiveMaxFileConnections} × {store.effectiveConcurrentVideo} × {store.effectiveConcurrentPage})
							</span>
						</span>
					</div>
				</div>

				<!-- 右卡：API 速率限制 -->
				<div class="bg-muted/20 flex flex-col justify-between gap-3.5 rounded-xl border p-4">
					<div class="space-y-3.5">
						<div class="flex items-center gap-1.5 text-sm font-medium" data-glossary-ignore="true">
							<GaugeIcon class="text-muted-foreground h-4 w-4" />
							<span>API 速率限制</span>
						</div>

						<div class="grid grid-cols-2 gap-2.5">
							<div class="space-y-1.5">
								<Label
									for="rate-limit"
									class="text-muted-foreground text-xs"
									title="每个时间窗口内最多发起的 B 站 API 请求数，0 表示关闭限制"
									data-glossary-ignore="true"
								>
									请求数上限
								</Label>
								<Input
									id="rate-limit"
									type="number"
									class="h-9 tabular-nums"
									bind:value={store.rateLimit}
									min="0"
									max="100"
									placeholder="4"
								/>
							</div>

							<div class="space-y-1.5">
								<Label
									for="rate-duration"
									class="text-muted-foreground text-xs"
									title="速率限制统计窗口（毫秒），设置页与后台任务共享此限制"
									data-glossary-ignore="true"
								>
									时间窗口 (ms)
								</Label>
								<Input
									id="rate-duration"
									type="number"
									class="h-9 tabular-nums"
									bind:value={store.rateDuration}
									min="100"
									max="5000"
									placeholder="250"
								/>
							</div>
						</div>
					</div>

					<div
						class="text-muted-foreground flex items-center justify-between gap-2 border-t pt-2.5 text-xs"
						data-glossary-ignore="true"
					>
						<span>当前策略</span>
						<span class="text-foreground font-medium tabular-nums">
							{#if Number(store.rateLimit) === 0}
								不限速
							{:else}
								{store.rateLimit} 次 / {store.rateDuration} ms
							{/if}
						</span>
					</div>
				</div>
			</div>
		</div>
	</form>
</ResponsiveSheet>
