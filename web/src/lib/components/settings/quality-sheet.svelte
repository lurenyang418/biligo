<script lang="ts">
	import { Button } from '$lib/components/ui/button';
	import RangeSlider, { type RangeOption } from '$lib/components/ui/range-slider.svelte';
	import { Switch } from '$lib/components/ui/switch';
	import ResponsiveSheet from '$lib/components/responsive-sheet.svelte';
	import ArrowLeftIcon from '@lucide/svelte/icons/arrow-left';
	import ArrowRightIcon from '@lucide/svelte/icons/arrow-right';
	import GripVerticalIcon from '@lucide/svelte/icons/grip-vertical';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import SaveIcon from '@lucide/svelte/icons/save';
	import VideoIcon from '@lucide/svelte/icons/video';
	import Volume2Icon from '@lucide/svelte/icons/volume-2';
	import type { MainConfigStore } from '$lib/stores/settings/config.svelte';

	type CodecMeta = { value: string; label: string; tag: string; tooltip: string };

	interface Props {
		store: MainConfigStore;
		open?: boolean;
		onOpenChange?: (open: boolean) => void;
		isMobile?: boolean;
	}

	let { store, open = false, onOpenChange = () => {}, isMobile = false }: Props = $props();

	const videoQualityOptions: RangeOption[] = [
		{ value: 'Quality360p', label: '360P 流畅', shortLabel: '360P' },
		{ value: 'Quality480p', label: '480P 清晰', shortLabel: '480P' },
		{ value: 'Quality720p', label: '720P 高清', shortLabel: '720P' },
		{ value: 'Quality1080p', label: '1080P 高清', shortLabel: '1080P' },
		{ value: 'Quality1080pPLUS', label: '1080P+ 高码率', shortLabel: '1080P+' },
		{ value: 'Quality1080p60', label: '1080P 60fps', shortLabel: '1080P60' },
		{ value: 'Quality4k', label: '4K 超高清', shortLabel: '4K' },
		{ value: 'QualityHdr', label: 'HDR 真彩', shortLabel: 'HDR' },
		{ value: 'QualityDolby', label: '杜比视界', shortLabel: '杜比视界' },
		{ value: 'Quality8k', label: '8K 超高清', shortLabel: '8K' }
	];

	const audioQualityOptions: RangeOption[] = [
		{ value: 'Quality64k', label: '64K 省流', shortLabel: '64K' },
		{ value: 'Quality132k', label: '132K 标准', shortLabel: '132K' },
		{ value: 'QualityDolby', label: '杜比全景声', shortLabel: '杜比' },
		{ value: 'Quality192k', label: '192K 高品质', shortLabel: '192K' },
		{ value: 'QualityHiRES', label: 'Hi-Res 无损', shortLabel: 'Hi-Res' }
	];

	const codecCatalog: CodecMeta[] = [
		{
			value: 'AVC',
			label: 'AVC / H.264',
			tag: '兼容最好',
			tooltip: '几乎所有设备均支持硬解，播放流畅，文件体积较大'
		},
		{
			value: 'HEV',
			label: 'HEVC / H.265',
			tag: '画质体积均衡',
			tooltip: '体积更小、画质均衡，需较新设备支持硬解'
		},
		{
			value: 'AV1',
			label: 'AV1',
			tag: '高压缩',
			tooltip: '压缩率最高，老旧设备软解可能卡顿'
		}
	];

	const codecPresets: Array<{ label: string; order: string[] }> = [
		{ label: '兼容优先', order: ['AVC', 'HEV', 'AV1'] },
		{ label: '体积优先', order: ['HEV', 'AV1', 'AVC'] }
	];

	let draggedIndex = $state<number | null>(null);
	let dragOverIndex = $state<number | null>(null);

	function getCodecMeta(value: string): CodecMeta {
		return (
			codecCatalog.find((item) => item.value === value) ?? {
				value,
				label: value,
				tag: '',
				tooltip: ''
			}
		);
	}

	function isPresetActive(order: string[]): boolean {
		return (
			store.codecs.length === order.length &&
			order.every((codec, idx) => store.codecs[idx] === codec)
		);
	}

	function applyCodecPreset(order: string[]) {
		store.codecs = [...order];
	}

	function moveCodec(index: number, delta: -1 | 1) {
		const target = index + delta;
		if (target < 0 || target >= store.codecs.length) return;
		const next = [...store.codecs];
		[next[index], next[target]] = [next[target], next[index]];
		store.codecs = next;
	}

	function toggleCodec(value: string, enabled: boolean) {
		if (enabled) {
			if (!store.codecs.includes(value)) {
				store.codecs = [...store.codecs, value];
			}
			return;
		}
		if (store.codecs.length <= 1) return;
		store.codecs = store.codecs.filter((item) => item !== value);
	}

	function handleDragStart(event: DragEvent, index: number) {
		if (event.dataTransfer) {
			draggedIndex = index;
			event.dataTransfer.effectAllowed = 'move';
			event.dataTransfer.setData('text/plain', String(index));
		}
	}

	function handleDragOver(event: DragEvent, index: number) {
		event.preventDefault();
		dragOverIndex = index;
	}

	function handleDragEnd() {
		draggedIndex = null;
		dragOverIndex = null;
	}

	function handleDrop(event: DragEvent, dropIndex: number) {
		event.preventDefault();
		if (draggedIndex !== null && draggedIndex !== dropIndex) {
			const next = [...store.codecs];
			const [draggedItem] = next.splice(draggedIndex, 1);
			next.splice(dropIndex, 0, draggedItem);
			store.codecs = next;
		}
		draggedIndex = null;
		dragOverIndex = null;
	}
</script>

<!-- 视频质量设置抽屉 / 内联面板 -->
<ResponsiveSheet
	{open}
	{onOpenChange}
	title="视频质量设置"
	titleTooltip="限制视频与音频清晰度、编码格式和优先选择范围。"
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
			<!-- 1. 清晰度与音质范围 -->
			<section class="space-y-2">
				<h3 class="text-sm font-medium" data-glossary-ignore="true">清晰度与音质范围</h3>
				<div class="grid grid-cols-1 gap-3 lg:grid-cols-2">
					<!-- 视频范围 -->
					<div class="bg-muted/20 space-y-2.5 rounded-xl border p-3.5">
						<div class="flex items-center gap-1.5 text-xs font-medium" data-glossary-ignore="true">
							<VideoIcon class="text-muted-foreground h-3.5 w-3.5" />
							<span>视频清晰度</span>
						</div>
						<RangeSlider
							options={videoQualityOptions}
							minValue={store.videoMinQuality}
							maxValue={store.videoMaxQuality}
							onChange={(nextMin, nextMax) => {
								store.videoMinQuality = nextMin;
								store.videoMaxQuality = nextMax;
							}}
						/>
					</div>

					<!-- 音频范围 -->
					<div class="bg-muted/20 space-y-2.5 rounded-xl border p-3.5">
						<div class="flex items-center gap-1.5 text-xs font-medium" data-glossary-ignore="true">
							<Volume2Icon class="text-muted-foreground h-3.5 w-3.5" />
							<span>音频质量</span>
						</div>
						<RangeSlider
							options={audioQualityOptions}
							minValue={store.audioMinQuality}
							maxValue={store.audioMaxQuality}
							onChange={(nextMin, nextMax) => {
								store.audioMinQuality = nextMin;
								store.audioMaxQuality = nextMax;
							}}
						/>
					</div>
				</div>
			</section>

			<!-- 2. 编解码器优先级 -->
			<section class="space-y-2">
				<div class="flex flex-wrap items-center justify-between gap-2">
					<h3
						class="text-sm font-medium"
						title="越靠前优先级越高，支持拖拽或点击右侧箭头调整顺序"
						data-glossary-ignore="true"
					>
						编解码器优先级
					</h3>
					<div class="flex items-center gap-1.5">
						{#each codecPresets as preset (preset.label)}
							<Button
								type="button"
								size="sm"
								variant={isPresetActive(preset.order) ? 'secondary' : 'outline'}
								class="h-7 cursor-pointer px-2.5 text-xs"
								onclick={() => applyCodecPreset(preset.order)}
							>
								{preset.label}
							</Button>
						{/each}
					</div>
				</div>

				<div class="grid grid-cols-1 gap-2 sm:grid-cols-3" role="list">
					{#each store.codecs as codec, index (codec)}
						{@const meta = getCodecMeta(codec)}
						<div
							class="bg-muted/20 flex items-center justify-between gap-1.5 rounded-xl border px-2.5 py-2 transition-colors {dragOverIndex ===
								index && draggedIndex !== index
								? 'bg-accent/60 border-primary/50'
								: 'hover:bg-muted/35'}"
							draggable="true"
							ondragstart={(e) => handleDragStart(e, index)}
							ondragover={(e) => handleDragOver(e, index)}
							ondragend={handleDragEnd}
							ondrop={(e) => handleDrop(e, index)}
							title={meta.tooltip ? `${meta.tag}：${meta.tooltip}` : meta.tag || undefined}
							role="listitem"
						>
							<div class="flex min-w-0 items-center gap-1.5">
								<GripVerticalIcon
									class="text-muted-foreground/50 h-3.5 w-3.5 shrink-0 cursor-grab active:cursor-grabbing"
								/>
								<span
									class="bg-primary text-primary-foreground flex h-4.5 w-4.5 shrink-0 items-center justify-center rounded-full text-[11px] font-medium tabular-nums"
								>
									{index + 1}
								</span>
								<span class="truncate text-xs font-medium" data-glossary-ignore="true">
									{meta.label}
								</span>
							</div>
							<div class="flex shrink-0 items-center gap-0.5">
								<Button
									type="button"
									size="icon"
									variant="ghost"
									class="h-6 w-6 cursor-pointer"
									disabled={index === 0}
									onclick={() => moveCodec(index, -1)}
									title="提高优先级"
									aria-label="提高优先级"
								>
									<ArrowLeftIcon class="h-3 w-3" />
								</Button>
								<Button
									type="button"
									size="icon"
									variant="ghost"
									class="h-6 w-6 cursor-pointer"
									disabled={index === store.codecs.length - 1}
									onclick={() => moveCodec(index, 1)}
									title="降低优先级"
									aria-label="降低优先级"
								>
									<ArrowRightIcon class="h-3 w-3" />
								</Button>
								<div class="ml-1 flex items-center">
									<Switch
										checked={true}
										disabled={store.codecs.length <= 1}
										onCheckedChange={(checked) => toggleCodec(codec, checked)}
										aria-label="启用 {meta.label}"
									/>
								</div>
							</div>
						</div>
					{/each}

					{#each codecCatalog.filter((item) => !store.codecs.includes(item.value)) as meta (meta.value)}
						<div
							class="bg-muted/15 flex items-center justify-between gap-1.5 rounded-xl border border-dashed px-2.5 py-2 opacity-60"
							title={meta.tooltip ? `${meta.tag}：${meta.tooltip}` : meta.tag || undefined}
						>
							<div class="flex min-w-0 items-center gap-1.5">
								<GripVerticalIcon class="text-muted-foreground/30 h-3.5 w-3.5 shrink-0" />
								<span
									class="bg-muted text-muted-foreground flex h-4.5 w-4.5 shrink-0 items-center justify-center rounded-full text-[11px] font-medium"
								>
									–
								</span>
								<span class="truncate text-xs font-medium" data-glossary-ignore="true">
									{meta.label}
								</span>
							</div>
							<div class="flex shrink-0 items-center">
								<Switch
									checked={false}
									onCheckedChange={(checked) => toggleCodec(meta.value, checked)}
									aria-label="启用 {meta.label}"
								/>
							</div>
						</div>
					{/each}
				</div>
			</section>

			<!-- 3. 特殊格式支持 -->
			<section class="space-y-2">
				<h3 class="text-sm font-medium" data-glossary-ignore="true">特殊格式支持</h3>
				<div class="grid grid-cols-2 gap-2 lg:grid-cols-4">
					<label
						for="allow-dolby-video"
						class="bg-muted/20 hover:bg-muted/35 flex cursor-pointer items-center justify-between gap-2 rounded-xl border px-3 py-2 transition-colors {store.noDolbyVideo
							? 'opacity-65'
							: ''}"
						title="允许下载杜比视界流；无兼容显示设备建议关闭，避免画面偏色"
						data-glossary-ignore="true"
					>
						<span class="truncate text-xs font-medium" data-glossary-ignore="true">杜比视界</span>
						<Switch
							id="allow-dolby-video"
							checked={!store.noDolbyVideo}
							onCheckedChange={(checked) => (store.noDolbyVideo = !checked)}
						/>
					</label>

					<label
						for="allow-dolby-audio"
						class="bg-muted/20 hover:bg-muted/35 flex cursor-pointer items-center justify-between gap-2 rounded-xl border px-3 py-2 transition-colors {store.noDolbyAudio
							? 'opacity-65'
							: ''}"
						title="允许下载杜比全景声；需要播放器支持 EAC-3 / Atmos 解码"
						data-glossary-ignore="true"
					>
						<span class="truncate text-xs font-medium" data-glossary-ignore="true">杜比全景声</span>
						<Switch
							id="allow-dolby-audio"
							checked={!store.noDolbyAudio}
							onCheckedChange={(checked) => (store.noDolbyAudio = !checked)}
						/>
					</label>

					<label
						for="allow-hdr"
						class="bg-muted/20 hover:bg-muted/35 flex cursor-pointer items-center justify-between gap-2 rounded-xl border px-3 py-2 transition-colors {store.noHdr
							? 'opacity-65'
							: ''}"
						title="允许下载高动态范围视频流；SDR 屏可按需关闭"
						data-glossary-ignore="true"
					>
						<span class="truncate text-xs font-medium" data-glossary-ignore="true">HDR 真彩</span>
						<Switch
							id="allow-hdr"
							checked={!store.noHdr}
							onCheckedChange={(checked) => (store.noHdr = !checked)}
						/>
					</label>

					<label
						for="allow-hires"
						class="bg-muted/20 hover:bg-muted/35 flex cursor-pointer items-center justify-between gap-2 rounded-xl border px-3 py-2 transition-colors {store.noHires
							? 'opacity-65'
							: ''}"
						title="允许下载 FLAC 无损音轨，音质最佳但文件体积较大"
						data-glossary-ignore="true"
					>
						<span class="truncate text-xs font-medium" data-glossary-ignore="true">Hi-Res 无损</span
						>
						<Switch
							id="allow-hires"
							checked={!store.noHires}
							onCheckedChange={(checked) => (store.noHires = !checked)}
						/>
					</label>
				</div>
			</section>
		</div>
	</form>
</ResponsiveSheet>
