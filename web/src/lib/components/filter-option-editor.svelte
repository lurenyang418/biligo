<script lang="ts">
	import { Button } from '$lib/components/ui/button';
	import { Label } from '$lib/components/ui/label';
	import RangeSlider, { type RangeOption } from '$lib/components/ui/range-slider.svelte';
	import { CustomSelect } from '$lib/components/ui/select';
	import { createEventDispatcher } from 'svelte';
	import type { AudioQuality, FilterOption, VideoCodec, VideoQuality } from '$lib/types';

	export let value: FilterOption;
	export let disabled = false;

	const dispatch = createEventDispatcher<{ change: FilterOption }>();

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
		{ value: 'QualityDolbyBangumi', label: '杜比全景声（番剧）', shortLabel: '番剧杜比' },
		{ value: 'QualityDolby', label: '杜比全景声', shortLabel: '杜比' },
		{ value: 'Quality192k', label: '192K 高品质', shortLabel: '192K' },
		{ value: 'QualityHiRES', label: 'Hi-Res 无损', shortLabel: 'Hi-Res' }
	];

	const codecOptions: { value: VideoCodec; label: string }[] = [
		{ value: 'AVC', label: 'AVC/H.264' },
		{ value: 'HEV', label: 'HEVC/H.265' },
		{ value: 'AV1', label: 'AV1' }
	];

	function updateField<K extends keyof FilterOption>(key: K, nextValue: FilterOption[K]) {
		dispatch('change', { ...value, [key]: nextValue });
	}

	function updateBoolean(
		key: 'no_dolby_video' | 'no_dolby_audio' | 'no_hdr' | 'no_hires',
		checked: boolean
	) {
		updateField(key, checked);
	}

	function moveCodec(index: number, delta: number) {
		const nextIndex = index + delta;
		if (nextIndex < 0 || nextIndex >= value.codecs.length) return;

		const nextCodecs = [...value.codecs];
		const [codec] = nextCodecs.splice(index, 1);
		nextCodecs.splice(nextIndex, 0, codec);
		updateField('codecs', nextCodecs);
	}

	function removeCodec(index: number) {
		updateField(
			'codecs',
			value.codecs.filter((_, currentIndex) => currentIndex !== index)
		);
	}
</script>

<div class="space-y-5">
	<div class="grid grid-cols-1 gap-4 md:grid-cols-2">
		<div class="bg-muted/20 space-y-2.5 rounded-xl border p-3.5">
			<Label class="text-xs font-medium">视频清晰度范围</Label>
			<RangeSlider
				options={videoQualityOptions}
				minValue={value.video_min_quality}
				maxValue={value.video_max_quality}
				{disabled}
				onChange={(nextMin, nextMax) =>
					dispatch('change', {
						...value,
						video_min_quality: nextMin as VideoQuality,
						video_max_quality: nextMax as VideoQuality
					})}
			/>
		</div>

		<div class="bg-muted/20 space-y-2.5 rounded-xl border p-3.5">
			<Label class="text-xs font-medium">音频质量范围</Label>
			<RangeSlider
				options={audioQualityOptions}
				minValue={value.audio_min_quality}
				maxValue={value.audio_max_quality}
				{disabled}
				onChange={(nextMin, nextMax) =>
					dispatch('change', {
						...value,
						audio_min_quality: nextMin as AudioQuality,
						audio_max_quality: nextMax as AudioQuality
					})}
			/>
		</div>
	</div>

	<div class="space-y-2">
		<Label>编解码器优先级</Label>
		<p class="text-muted-foreground text-xs">
			越靠前优先级越高；至少保留一个编码，避免没有可用视频流。
		</p>
		<div class="space-y-2">
			{#each value.codecs as codec, index (codec)}
				<div class="flex items-center gap-2 rounded-lg border bg-gray-50 p-2 dark:bg-gray-900">
					<span
						class="bg-primary text-primary-foreground flex h-6 w-6 items-center justify-center rounded-full text-xs font-medium"
					>
						{index + 1}
					</span>
					<span class="flex-1 text-sm font-medium">
						{codecOptions.find((option) => option.value === codec)?.label ?? codec}
					</span>
					<Button
						type="button"
						size="sm"
						variant="outline"
						disabled={disabled || index === 0}
						onclick={() => moveCodec(index, -1)}
					>
						上移
					</Button>
					<Button
						type="button"
						size="sm"
						variant="outline"
						disabled={disabled || index === value.codecs.length - 1}
						onclick={() => moveCodec(index, 1)}
					>
						下移
					</Button>
					<Button
						type="button"
						size="sm"
						variant="ghost"
						disabled={disabled || value.codecs.length <= 1}
						onclick={() => removeCodec(index)}
					>
						移除
					</Button>
				</div>
			{/each}

			{#if value.codecs.length < codecOptions.length}
				<CustomSelect
					value={null}
					options={codecOptions
						.filter((option) => !value.codecs.includes(option.value))
						.map((option) => ({ value: option.value, label: option.label }))}
					placeholder="添加编解码器..."
					{disabled}
					clearAfterSelect
					onChange={(nextValue) => {
						if (nextValue) {
							updateField('codecs', [...value.codecs, nextValue as VideoCodec]);
						}
					}}
					class="border-input bg-background h-9 w-full rounded-md border px-3 py-2 text-sm disabled:cursor-not-allowed disabled:opacity-50"
				/>
			{/if}
		</div>
	</div>

	<div class="grid grid-cols-1 gap-3 md:grid-cols-2">
		<label class="flex items-center gap-2 text-sm">
			<input
				type="checkbox"
				checked={value.no_dolby_video}
				{disabled}
				onchange={(event) =>
					updateBoolean('no_dolby_video', (event.currentTarget as HTMLInputElement).checked)}
				class="text-primary focus:ring-primary h-4 w-4 rounded border-gray-300"
			/>
			禁用杜比视界
		</label>
		<label class="flex items-center gap-2 text-sm">
			<input
				type="checkbox"
				checked={value.no_dolby_audio}
				{disabled}
				onchange={(event) =>
					updateBoolean('no_dolby_audio', (event.currentTarget as HTMLInputElement).checked)}
				class="text-primary focus:ring-primary h-4 w-4 rounded border-gray-300"
			/>
			禁用杜比全景声
		</label>
		<label class="flex items-center gap-2 text-sm">
			<input
				type="checkbox"
				checked={value.no_hdr}
				{disabled}
				onchange={(event) =>
					updateBoolean('no_hdr', (event.currentTarget as HTMLInputElement).checked)}
				class="text-primary focus:ring-primary h-4 w-4 rounded border-gray-300"
			/>
			禁用HDR
		</label>
		<label class="flex items-center gap-2 text-sm">
			<input
				type="checkbox"
				checked={value.no_hires}
				{disabled}
				onchange={(event) =>
					updateBoolean('no_hires', (event.currentTarget as HTMLInputElement).checked)}
				class="text-primary focus:ring-primary h-4 w-4 rounded border-gray-300"
			/>
			禁用Hi-Res音频
		</label>
	</div>
</div>
