<script lang="ts">
	import { Button } from '$lib/components/ui/button';
	import { Label } from '$lib/components/ui/label';
	import { CustomSelect } from '$lib/components/ui/select';
	import { Switch } from '$lib/components/ui/switch';
	import ResponsiveSheet from '$lib/components/responsive-sheet.svelte';
	import ArrowDownIcon from '@lucide/svelte/icons/arrow-down';
	import ArrowUpIcon from '@lucide/svelte/icons/arrow-up';
	import GripVerticalIcon from '@lucide/svelte/icons/grip-vertical';
	import VideoIcon from '@lucide/svelte/icons/video';
	import Volume2Icon from '@lucide/svelte/icons/volume-2';
	import type { MainConfigStore } from '$lib/stores/settings/config.svelte';

	type Option = { value: string; label: string };
	type CodecMeta = { value: string; label: string; tag: string; tooltip: string };

	interface Props {
		store: MainConfigStore;
		open?: boolean;
		onOpenChange?: (open: boolean) => void;
		isMobile?: boolean;
	}

	let { store, open = false, onOpenChange = () => {}, isMobile = false }: Props = $props();

	const videoQualityOptions: Option[] = [
		{ value: 'Quality8k', label: '8K 超高清' },
		{ value: 'QualityDolby', label: '杜比视界' },
		{ value: 'QualityHdr', label: 'HDR 真彩' },
		{ value: 'Quality4k', label: '4K 超高清' },
		{ value: 'Quality1080p60', label: '1080P 60fps' },
		{ value: 'Quality1080pPLUS', label: '1080P+ 高码率' },
		{ value: 'Quality1080p', label: '1080P 高清' },
		{ value: 'Quality720p', label: '720P 高清' },
		{ value: 'Quality480p', label: '480P 清晰' },
		{ value: 'Quality360p', label: '360P 流畅' }
	];

	const audioQualityOptions: Option[] = [
		{ value: 'QualityHiRES', label: 'Hi-Res 无损' },
		{ value: 'Quality192k', label: '192K 高品质' },
		{ value: 'QualityDolby', label: '杜比全景声' },
		{ value: 'Quality132k', label: '132K 标准' },
		{ value: 'Quality64k', label: '64K 省流' }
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

	function isRangeInverted(options: Option[], maxVal: string, minVal: string): boolean {
		const maxIdx = options.findIndex((o) => o.value === maxVal);
		const minIdx = options.findIndex((o) => o.value === minVal);
		return maxIdx !== -1 && minIdx !== -1 && minIdx < maxIdx;
	}
</script>

<!-- 视频质量设置抽屉 / 内联面板 -->
<ResponsiveSheet
	{open}
	{onOpenChange}
	title="视频质量设置"
	description="清晰度范围、编解码器优先级与特殊格式开关"
	titleTooltip="限制视频与音频清晰度、编码格式和优先选择范围。"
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
			<!-- 1. 清晰度与音质范围 -->
			<section class="space-y-2">
				<h3 class="text-sm font-medium" data-glossary-ignore="true">清晰度与音质范围</h3>
				<div class="grid grid-cols-1 gap-3 lg:grid-cols-2">
					<!-- 视频范围 -->
					<div class="bg-muted/20 space-y-2 rounded-xl border p-3">
						<div class="flex items-center gap-1.5 text-xs font-medium" data-glossary-ignore="true">
							<VideoIcon class="text-muted-foreground h-3.5 w-3.5" />
							<span>视频清晰度</span>
						</div>
						<div class="grid grid-cols-2 gap-2.5">
							<div class="space-y-1">
								<Label
									for="video-max-quality"
									class="text-muted-foreground text-xs"
									data-glossary-ignore="true"
								>
									最高
								</Label>
								<CustomSelect
									id="video-max-quality"
									value={store.videoMaxQuality}
									options={videoQualityOptions}
									onChange={(nextValue) =>
										(store.videoMaxQuality = String(nextValue ?? 'Quality8k'))}
									class="border-input bg-background ring-offset-background focus-visible:ring-ring flex h-9 w-full rounded-md border px-2.5 py-1.5 text-sm focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:outline-none"
								/>
							</div>
							<div class="space-y-1">
								<Label
									for="video-min-quality"
									class="text-muted-foreground text-xs"
									data-glossary-ignore="true"
								>
									最低
								</Label>
								<CustomSelect
									id="video-min-quality"
									value={store.videoMinQuality}
									options={videoQualityOptions}
									onChange={(nextValue) =>
										(store.videoMinQuality = String(nextValue ?? 'Quality360p'))}
									class="border-input bg-background ring-offset-background focus-visible:ring-ring flex h-9 w-full rounded-md border px-2.5 py-1.5 text-sm focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:outline-none"
								/>
							</div>
						</div>
						{#if isRangeInverted(videoQualityOptions, store.videoMaxQuality, store.videoMinQuality)}
							<p class="text-xs text-amber-500" data-glossary-ignore="true">
								当前「最低」高于「最高」，请检查清晰度区间。
							</p>
						{/if}
					</div>

					<!-- 音频范围 -->
					<div class="bg-muted/20 space-y-2 rounded-xl border p-3">
						<div class="flex items-center gap-1.5 text-xs font-medium" data-glossary-ignore="true">
							<Volume2Icon class="text-muted-foreground h-3.5 w-3.5" />
							<span>音频质量</span>
						</div>
						<div class="grid grid-cols-2 gap-2.5">
							<div class="space-y-1">
								<Label
									for="audio-max-quality"
									class="text-muted-foreground text-xs"
									data-glossary-ignore="true"
								>
									最高
								</Label>
								<CustomSelect
									id="audio-max-quality"
									value={store.audioMaxQuality}
									options={audioQualityOptions}
									onChange={(nextValue) =>
										(store.audioMaxQuality = String(nextValue ?? 'QualityHiRES'))}
									class="border-input bg-background ring-offset-background focus-visible:ring-ring flex h-9 w-full rounded-md border px-2.5 py-1.5 text-sm focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:outline-none"
								/>
							</div>
							<div class="space-y-1">
								<Label
									for="audio-min-quality"
									class="text-muted-foreground text-xs"
									data-glossary-ignore="true"
								>
									最低
								</Label>
								<CustomSelect
									id="audio-min-quality"
									value={store.audioMinQuality}
									options={audioQualityOptions}
									onChange={(nextValue) =>
										(store.audioMinQuality = String(nextValue ?? 'Quality64k'))}
									class="border-input bg-background ring-offset-background focus-visible:ring-ring flex h-9 w-full rounded-md border px-2.5 py-1.5 text-sm focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:outline-none"
								/>
							</div>
						</div>
						{#if isRangeInverted(audioQualityOptions, store.audioMaxQuality, store.audioMinQuality)}
							<p class="text-xs text-amber-500" data-glossary-ignore="true">
								当前「最低」高于「最高」，请检查音质区间。
							</p>
						{/if}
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

				<div class="bg-card divide-y overflow-hidden rounded-xl border">
					{#each store.codecs as codec, index (codec)}
						{@const meta = getCodecMeta(codec)}
						<div
							class="flex items-center gap-2.5 px-3 py-2 transition-colors {dragOverIndex ===
								index && draggedIndex !== index
								? 'bg-accent/60'
								: 'hover:bg-muted/30'}"
							draggable="true"
							ondragstart={(e) => handleDragStart(e, index)}
							ondragover={(e) => handleDragOver(e, index)}
							ondragend={handleDragEnd}
							ondrop={(e) => handleDrop(e, index)}
							title={meta.tooltip || undefined}
							role="listitem"
						>
							<GripVerticalIcon
								class="text-muted-foreground/60 h-4 w-4 shrink-0 cursor-grab active:cursor-grabbing"
							/>
							<span
								class="bg-primary text-primary-foreground flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-xs font-medium tabular-nums"
							>
								{index + 1}
							</span>
							<div class="flex min-w-0 flex-1 items-center gap-2">
								<span class="text-sm font-medium" data-glossary-ignore="true">{meta.label}</span>
								{#if meta.tag}
									<span
										class="text-muted-foreground hidden truncate text-xs sm:inline"
										data-glossary-ignore="true"
									>
										{meta.tag}
									</span>
								{/if}
							</div>
							<div class="flex shrink-0 items-center gap-0.5">
								<Button
									type="button"
									size="sm"
									variant="ghost"
									class="h-7 w-7 cursor-pointer p-0"
									disabled={index === 0}
									onclick={() => moveCodec(index, -1)}
									title="上移优先级"
									aria-label="上移优先级"
								>
									<ArrowUpIcon class="h-3.5 w-3.5" />
								</Button>
								<Button
									type="button"
									size="sm"
									variant="ghost"
									class="h-7 w-7 cursor-pointer p-0"
									disabled={index === store.codecs.length - 1}
									onclick={() => moveCodec(index, 1)}
									title="下移优先级"
									aria-label="下移优先级"
								>
									<ArrowDownIcon class="h-3.5 w-3.5" />
								</Button>
								<div class="ml-1.5 flex items-center">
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
							class="bg-muted/15 flex items-center gap-2.5 px-3 py-2 opacity-60"
							title={meta.tooltip || undefined}
						>
							<GripVerticalIcon class="text-muted-foreground/30 h-4 w-4 shrink-0" />
							<span
								class="bg-muted text-muted-foreground flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-xs font-medium"
							>
								–
							</span>
							<div class="flex min-w-0 flex-1 items-center gap-2">
								<span class="text-sm font-medium" data-glossary-ignore="true">{meta.label}</span>
								<span
									class="text-muted-foreground hidden truncate text-xs sm:inline"
									data-glossary-ignore="true"
								>
									{meta.tag}
								</span>
							</div>
							<div class="ml-1.5 flex shrink-0 items-center">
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
				<div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
					<label
						for="allow-dolby-video"
						class="bg-muted/20 hover:bg-muted/35 flex cursor-pointer items-center justify-between gap-3 rounded-xl border px-3.5 py-2.5 transition-colors {store.noDolbyVideo
							? 'opacity-65'
							: ''}"
						title="允许下载杜比视界流；无兼容显示设备建议关闭，避免画面偏色"
						data-glossary-ignore="true"
					>
						<span class="text-sm font-medium" data-glossary-ignore="true">杜比视界</span>
						<Switch
							id="allow-dolby-video"
							checked={!store.noDolbyVideo}
							onCheckedChange={(checked) => (store.noDolbyVideo = !checked)}
						/>
					</label>

					<label
						for="allow-dolby-audio"
						class="bg-muted/20 hover:bg-muted/35 flex cursor-pointer items-center justify-between gap-3 rounded-xl border px-3.5 py-2.5 transition-colors {store.noDolbyAudio
							? 'opacity-65'
							: ''}"
						title="允许下载杜比全景声；需要播放器支持 EAC-3 / Atmos 解码"
						data-glossary-ignore="true"
					>
						<span class="text-sm font-medium" data-glossary-ignore="true">杜比全景声</span>
						<Switch
							id="allow-dolby-audio"
							checked={!store.noDolbyAudio}
							onCheckedChange={(checked) => (store.noDolbyAudio = !checked)}
						/>
					</label>

					<label
						for="allow-hdr"
						class="bg-muted/20 hover:bg-muted/35 flex cursor-pointer items-center justify-between gap-3 rounded-xl border px-3.5 py-2.5 transition-colors {store.noHdr
							? 'opacity-65'
							: ''}"
						title="允许下载高动态范围视频流；SDR 屏可按需关闭"
						data-glossary-ignore="true"
					>
						<span class="text-sm font-medium" data-glossary-ignore="true">HDR 真彩</span>
						<Switch
							id="allow-hdr"
							checked={!store.noHdr}
							onCheckedChange={(checked) => (store.noHdr = !checked)}
						/>
					</label>

					<label
						for="allow-hires"
						class="bg-muted/20 hover:bg-muted/35 flex cursor-pointer items-center justify-between gap-3 rounded-xl border px-3.5 py-2.5 transition-colors {store.noHires
							? 'opacity-65'
							: ''}"
						title="允许下载 FLAC 无损音轨，音质最佳但文件体积较大"
						data-glossary-ignore="true"
					>
						<span class="text-sm font-medium" data-glossary-ignore="true">Hi-Res 无损音频</span>
						<Switch
							id="allow-hires"
							checked={!store.noHires}
							onCheckedChange={(checked) => (store.noHires = !checked)}
						/>
					</label>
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
