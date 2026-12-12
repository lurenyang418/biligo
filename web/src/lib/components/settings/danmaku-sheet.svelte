<script lang="ts">
	import { Button } from '$lib/components/ui/button';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import { Switch } from '$lib/components/ui/switch';
	import ResponsiveSheet from '$lib/components/responsive-sheet.svelte';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import SaveIcon from '@lucide/svelte/icons/save';
	import SlidersHorizontalIcon from '@lucide/svelte/icons/sliders-horizontal';
	import TypeIcon from '@lucide/svelte/icons/type';
	import type { MainConfigStore } from '$lib/stores/settings/config.svelte';

	interface Props {
		store: MainConfigStore;
		open?: boolean;
		onOpenChange?: (open: boolean) => void;
		isMobile?: boolean;
	}

	let { store, open = false, onOpenChange = () => {}, isMobile = false }: Props = $props();

	const updateHelp: Record<string, string> = {
		section:
			'已下载分页会按视频发布时间分阶段刷新弹幕：新鲜期高频、成熟期与老化期逐步放缓，超期后自动冷冻并停止后台轮询。',
		freshDays: '视频发布后落在该天数范围内的分页视为新鲜期',
		freshIntervalHours: '新鲜期内后台检查弹幕更新的间隔（小时）',
		matureDays: '超过新鲜期且未达该天数的分页进入成熟期',
		matureIntervalDays: '成熟期内后台检查弹幕更新的间隔（天）',
		coldDays: '超过成熟期且未达该天数的分页进入老化期，超过后自动停止后台轮询',
		coldIntervalDays: '老化期内后台检查弹幕更新的间隔（天）'
	};
</script>

<!-- 弹幕设置抽屉 / 内联面板 -->
<ResponsiveSheet
	{open}
	{onOpenChange}
	title="弹幕设置"
	titleTooltip="配置弹幕文件的显示样式、布局参数和同步策略。"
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
			<!-- 1. 字体与外观 -->
			<section class="bg-muted/20 space-y-3 rounded-xl border p-4">
				<div class="flex items-center justify-between gap-3">
					<div class="flex items-center gap-1.5 text-sm font-medium" data-glossary-ignore="true">
						<TypeIcon class="text-muted-foreground h-4 w-4" />
						<span>字体与外观</span>
					</div>
					<label
						for="danmaku-bold"
						class="flex cursor-pointer items-center gap-2 text-xs"
						data-glossary-ignore="true"
					>
						<span class="text-muted-foreground" data-glossary-ignore="true">加粗字体</span>
						<Switch id="danmaku-bold" bind:checked={store.danmakuBold} />
					</label>
				</div>

				<div class="grid grid-cols-2 gap-2.5 sm:grid-cols-4">
					<div class="space-y-1">
						<Label
							for="danmaku-font"
							class="text-muted-foreground text-xs"
							data-glossary-ignore="true"
						>
							字体
						</Label>
						<Input
							id="danmaku-font"
							class="h-9"
							bind:value={store.danmakuFont}
							placeholder="黑体"
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="danmaku-font-size"
							class="text-muted-foreground text-xs"
							data-glossary-ignore="true"
						>
							字体大小
						</Label>
						<Input
							id="danmaku-font-size"
							type="number"
							class="h-9 tabular-nums"
							bind:value={store.danmakuFontSize}
							min="10"
							max="200"
							placeholder="25"
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="danmaku-opacity"
							class="text-muted-foreground text-xs"
							title="ASS Alpha 透明度（0 不透明 – 255 全透明）"
							data-glossary-ignore="true"
						>
							透明度 (0–255)
						</Label>
						<Input
							id="danmaku-opacity"
							type="number"
							class="h-9 tabular-nums"
							bind:value={store.danmakuOpacity}
							min="0"
							max="255"
							placeholder="76"
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="danmaku-outline"
							class="text-muted-foreground text-xs"
							data-glossary-ignore="true"
						>
							描边宽度
						</Label>
						<Input
							id="danmaku-outline"
							type="number"
							class="h-9 tabular-nums"
							bind:value={store.danmakuOutline}
							min="0"
							max="5"
							step="0.1"
							placeholder="0.8"
						/>
					</div>
				</div>
			</section>

			<!-- 2. 轨道与时间排布 -->
			<section class="bg-muted/20 space-y-3 rounded-xl border p-4">
				<div class="flex items-center gap-1.5 text-sm font-medium" data-glossary-ignore="true">
					<SlidersHorizontalIcon class="text-muted-foreground h-4 w-4" />
					<span>轨道与排布</span>
				</div>

				<div class="grid grid-cols-2 gap-2.5 sm:grid-cols-4">
					<div class="space-y-1">
						<Label
							for="danmaku-duration"
							class="text-muted-foreground text-xs"
							data-glossary-ignore="true"
						>
							持续时间 (秒)
						</Label>
						<Input
							id="danmaku-duration"
							type="number"
							class="h-9 tabular-nums"
							bind:value={store.danmakuDuration}
							min="1"
							max="60"
							step="0.1"
							placeholder="15.0"
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="danmaku-time-offset"
							class="text-muted-foreground text-xs"
							data-glossary-ignore="true"
						>
							时间偏移 (秒)
						</Label>
						<Input
							id="danmaku-time-offset"
							type="number"
							class="h-9 tabular-nums"
							bind:value={store.danmakuTimeOffset}
							step="0.1"
							placeholder="0.0"
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="danmaku-lane-size"
							class="text-muted-foreground text-xs"
							data-glossary-ignore="true"
						>
							轨道高度
						</Label>
						<Input
							id="danmaku-lane-size"
							type="number"
							class="h-9 tabular-nums"
							bind:value={store.danmakuLaneSize}
							min="10"
							max="200"
							placeholder="32"
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="danmaku-width-ratio"
							class="text-muted-foreground text-xs"
							data-glossary-ignore="true"
						>
							宽度比例
						</Label>
						<Input
							id="danmaku-width-ratio"
							type="number"
							class="h-9 tabular-nums"
							bind:value={store.danmakuWidthRatio}
							min="0.1"
							max="3.0"
							step="0.1"
							placeholder="1.2"
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="danmaku-horizontal-gap"
							class="text-muted-foreground text-xs"
							data-glossary-ignore="true"
						>
							水平间距
						</Label>
						<Input
							id="danmaku-horizontal-gap"
							type="number"
							class="h-9 tabular-nums"
							bind:value={store.danmakuHorizontalGap}
							min="0"
							max="500"
							step="1"
							placeholder="20"
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="danmaku-float-percentage"
							class="text-muted-foreground text-xs"
							title="滚动弹幕可占用的屏幕高度比例（0–1）"
							data-glossary-ignore="true"
						>
							滚动占比 (0–1)
						</Label>
						<Input
							id="danmaku-float-percentage"
							type="number"
							class="h-9 tabular-nums"
							bind:value={store.danmakuFloatPercentage}
							min="0"
							max="1"
							step="0.1"
							placeholder="0.5"
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="danmaku-bottom-percentage"
							class="text-muted-foreground text-xs"
							title="底部弹幕可占用的屏幕高度比例（0–1）"
							data-glossary-ignore="true"
						>
							底部占比 (0–1)
						</Label>
						<Input
							id="danmaku-bottom-percentage"
							type="number"
							class="h-9 tabular-nums"
							bind:value={store.danmakuBottomPercentage}
							min="0"
							max="1"
							step="0.1"
							placeholder="0.3"
						/>
					</div>
				</div>
			</section>

			<!-- 3. 弹幕增量更新（按阶段配对） -->
			<section class="bg-muted/20 space-y-3 rounded-xl border p-4">
				<div class="flex items-center justify-between gap-3">
					<div
						class="flex cursor-help items-center gap-1.5 text-sm font-medium"
						title={updateHelp.section}
						data-glossary-ignore="true"
					>
						<RefreshCwIcon class="text-muted-foreground h-4 w-4" />
						<span>弹幕增量更新</span>
					</div>
					<label
						for="danmaku-update-enabled"
						class="flex cursor-pointer items-center gap-2 text-xs"
						data-glossary-ignore="true"
					>
						<span class="text-muted-foreground" data-glossary-ignore="true">自动刷新</span>
						<Switch id="danmaku-update-enabled" bind:checked={store.danmakuUpdateEnabled} />
					</label>
				</div>

				<div
					class="grid grid-cols-1 gap-2.5 transition-opacity md:grid-cols-3 {store.danmakuUpdateEnabled
						? ''
						: 'opacity-50'}"
				>
					<!-- 新鲜期 -->
					<div class="bg-card space-y-2 rounded-lg border p-3">
						<div
							class="flex items-center justify-between text-xs font-medium"
							data-glossary-ignore="true"
						>
							<span>新鲜期</span>
							<span class="text-muted-foreground font-normal">高频刷新</span>
						</div>
						<div class="grid grid-cols-2 gap-2">
							<div class="space-y-1">
								<Label
									for="danmaku-update-fresh-days"
									class="text-muted-foreground text-[11px]"
									title={updateHelp.freshDays}
									data-glossary-ignore="true"
								>
									范围 (天)
								</Label>
								<Input
									id="danmaku-update-fresh-days"
									type="number"
									class="h-8 text-xs tabular-nums"
									bind:value={store.danmakuUpdateFreshDays}
									min="0"
									placeholder="3"
									disabled={!store.danmakuUpdateEnabled}
								/>
							</div>
							<div class="space-y-1">
								<Label
									for="danmaku-update-fresh-hours"
									class="text-muted-foreground text-[11px]"
									title={updateHelp.freshIntervalHours}
									data-glossary-ignore="true"
								>
									间隔 (小时)
								</Label>
								<Input
									id="danmaku-update-fresh-hours"
									type="number"
									class="h-8 text-xs tabular-nums"
									bind:value={store.danmakuUpdateFreshIntervalHours}
									min="1"
									placeholder="6"
									disabled={!store.danmakuUpdateEnabled}
								/>
							</div>
						</div>
					</div>

					<!-- 成熟期 -->
					<div class="bg-card space-y-2 rounded-lg border p-3">
						<div
							class="flex items-center justify-between text-xs font-medium"
							data-glossary-ignore="true"
						>
							<span>成熟期</span>
							<span class="text-muted-foreground font-normal">中频刷新</span>
						</div>
						<div class="grid grid-cols-2 gap-2">
							<div class="space-y-1">
								<Label
									for="danmaku-update-mature-days"
									class="text-muted-foreground text-[11px]"
									title={updateHelp.matureDays}
									data-glossary-ignore="true"
								>
									截至 (天)
								</Label>
								<Input
									id="danmaku-update-mature-days"
									type="number"
									class="h-8 text-xs tabular-nums"
									bind:value={store.danmakuUpdateMatureDays}
									min="0"
									placeholder="30"
									disabled={!store.danmakuUpdateEnabled}
								/>
							</div>
							<div class="space-y-1">
								<Label
									for="danmaku-update-mature-interval"
									class="text-muted-foreground text-[11px]"
									title={updateHelp.matureIntervalDays}
									data-glossary-ignore="true"
								>
									间隔 (天)
								</Label>
								<Input
									id="danmaku-update-mature-interval"
									type="number"
									class="h-8 text-xs tabular-nums"
									bind:value={store.danmakuUpdateMatureIntervalDays}
									min="1"
									placeholder="3"
									disabled={!store.danmakuUpdateEnabled}
								/>
							</div>
						</div>
					</div>

					<!-- 老化期 -->
					<div class="bg-card space-y-2 rounded-lg border p-3">
						<div
							class="flex items-center justify-between text-xs font-medium"
							data-glossary-ignore="true"
						>
							<span>老化期</span>
							<span class="text-muted-foreground font-normal">超期自动冷冻</span>
						</div>
						<div class="grid grid-cols-2 gap-2">
							<div class="space-y-1">
								<Label
									for="danmaku-update-cold-days"
									class="text-muted-foreground text-[11px]"
									title={updateHelp.coldDays}
									data-glossary-ignore="true"
								>
									截至 (天)
								</Label>
								<Input
									id="danmaku-update-cold-days"
									type="number"
									class="h-8 text-xs tabular-nums"
									bind:value={store.danmakuUpdateColdDays}
									min="0"
									placeholder="180"
									disabled={!store.danmakuUpdateEnabled}
								/>
							</div>
							<div class="space-y-1">
								<Label
									for="danmaku-update-cold-interval"
									class="text-muted-foreground text-[11px]"
									title={updateHelp.coldIntervalDays}
									data-glossary-ignore="true"
								>
									间隔 (天)
								</Label>
								<Input
									id="danmaku-update-cold-interval"
									type="number"
									class="h-8 text-xs tabular-nums"
									bind:value={store.danmakuUpdateColdIntervalDays}
									min="1"
									placeholder="30"
									disabled={!store.danmakuUpdateEnabled}
								/>
							</div>
						</div>
					</div>
				</div>
			</section>
		</div>
	</form>
</ResponsiveSheet>
