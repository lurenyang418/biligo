<script lang="ts">
	export interface RangeOption {
		value: string;
		label: string;
		shortLabel?: string;
	}

	interface Props {
		options: RangeOption[];
		minValue: string;
		maxValue: string;
		disabled?: boolean;
		onChange: (minValue: string, maxValue: string) => void;
	}

	let { options, minValue, maxValue, disabled = false, onChange }: Props = $props();

	let trackEl = $state<HTMLDivElement | null>(null);
	let dragging = $state<'min' | 'max' | null>(null);

	const lastIndex = $derived(Math.max(0, options.length - 1));

	const rawMinIndex = $derived.by(() => {
		const idx = options.findIndex((o) => o.value === minValue);
		return idx >= 0 ? idx : 0;
	});

	const rawMaxIndex = $derived.by(() => {
		const idx = options.findIndex((o) => o.value === maxValue);
		return idx >= 0 ? idx : lastIndex;
	});

	const minIndex = $derived(Math.min(rawMinIndex, rawMaxIndex));
	const maxIndex = $derived(Math.max(rawMinIndex, rawMaxIndex));

	const minPercent = $derived(lastIndex > 0 ? (minIndex / lastIndex) * 100 : 0);
	const maxPercent = $derived(lastIndex > 0 ? (maxIndex / lastIndex) * 100 : 100);

	const minOption = $derived(options[minIndex]);
	const maxOption = $derived(options[maxIndex]);

	function emitRange(nextMin: number, nextMax: number) {
		if (options.length === 0) return;
		const clampedMin = Math.max(0, Math.min(lastIndex, nextMin));
		const clampedMax = Math.max(clampedMin, Math.min(lastIndex, nextMax));
		const nextMinVal = options[clampedMin]?.value;
		const nextMaxVal = options[clampedMax]?.value;
		if (!nextMinVal || !nextMaxVal) return;
		if (nextMinVal !== minValue || nextMaxVal !== maxValue) {
			onChange(nextMinVal, nextMaxVal);
		}
	}

	function indexFromClientX(clientX: number): number {
		if (!trackEl || lastIndex <= 0) return 0;
		const rect = trackEl.getBoundingClientRect();
		if (rect.width <= 0) return 0;
		const ratio = Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
		return Math.round(ratio * lastIndex);
	}

	function handleTrackPointerDown(event: PointerEvent) {
		if (disabled || !trackEl || options.length === 0) return;
		const idx = indexFromClientX(event.clientX);
		const distMin = Math.abs(idx - minIndex);
		const distMax = Math.abs(idx - maxIndex);
		let handle: 'min' | 'max';
		if (distMin < distMax) {
			handle = 'min';
		} else if (distMax < distMin) {
			handle = 'max';
		} else {
			handle = idx <= minIndex ? 'min' : 'max';
		}
		dragging = handle;
		trackEl.setPointerCapture(event.pointerId);
		if (handle === 'min') {
			emitRange(Math.min(idx, maxIndex), maxIndex);
		} else {
			emitRange(minIndex, Math.max(idx, minIndex));
		}
	}

	function handleThumbPointerDown(handle: 'min' | 'max', event: PointerEvent) {
		if (disabled || !trackEl) return;
		event.stopPropagation();
		dragging = handle;
		trackEl.setPointerCapture(event.pointerId);
	}

	function handlePointerMove(event: PointerEvent) {
		if (!dragging || disabled) return;
		const idx = indexFromClientX(event.clientX);
		if (dragging === 'min') {
			emitRange(Math.min(idx, maxIndex), maxIndex);
		} else {
			emitRange(minIndex, Math.max(idx, minIndex));
		}
	}

	function handlePointerUp(event: PointerEvent) {
		if (!dragging) return;
		dragging = null;
		if (trackEl?.hasPointerCapture(event.pointerId)) {
			trackEl.releasePointerCapture(event.pointerId);
		}
	}

	function handleThumbKeydown(handle: 'min' | 'max', event: KeyboardEvent) {
		if (disabled) return;
		let delta = 0;
		if (event.key === 'ArrowLeft' || event.key === 'ArrowDown') delta = -1;
		else if (event.key === 'ArrowRight' || event.key === 'ArrowUp') delta = 1;
		else if (event.key === 'Home') delta = -lastIndex;
		else if (event.key === 'End') delta = lastIndex;
		else return;

		event.preventDefault();
		if (handle === 'min') {
			emitRange(Math.min(minIndex + delta, maxIndex), maxIndex);
		} else {
			emitRange(minIndex, Math.max(maxIndex + delta, minIndex));
		}
	}
</script>

<div class="space-y-2 select-none {disabled ? 'pointer-events-none opacity-50' : ''}">
	<!-- 当前区间展示 -->
	<div class="flex items-center justify-between gap-2 text-xs">
		{#if minIndex === maxIndex}
			<span class="text-muted-foreground">锁定档位</span>
			<span class="text-foreground font-medium">{minOption?.label ?? '-'}</span>
		{:else}
			<span class="text-muted-foreground">
				最低 <strong class="text-foreground font-medium">{minOption?.label ?? '-'}</strong>
			</span>
			<span class="text-muted-foreground">
				最高 <strong class="text-foreground font-medium">{maxOption?.label ?? '-'}</strong>
			</span>
		{/if}
	</div>

	<!-- 双滑块轨道 -->
	<div
		bind:this={trackEl}
		role="group"
		aria-label="区间滑块"
		class="relative flex h-6 cursor-pointer touch-none items-center"
		onpointerdown={handleTrackPointerDown}
		onpointermove={handlePointerMove}
		onpointerup={handlePointerUp}
		onpointercancel={handlePointerUp}
	>
		<!-- 底轨 -->
		<div class="bg-muted relative h-1.5 w-full rounded-full">
			<!-- 选中区间高亮 -->
			<div
				class="bg-primary absolute top-0 h-full rounded-full"
				style="left: {minPercent}%; width: {maxPercent - minPercent}%;"
			></div>

			<!-- 离散刻度点 -->
			{#each options as option, idx (option.value)}
				{@const pct = lastIndex > 0 ? (idx / lastIndex) * 100 : 0}
				{@const inRange = idx >= minIndex && idx <= maxIndex}
				<span
					title={option.label}
					class="pointer-events-none absolute top-1/2 h-1.5 w-1.5 -translate-x-1/2 -translate-y-1/2 rounded-full transition-colors {inRange
						? 'bg-primary-foreground/70'
						: 'bg-muted-foreground/40'}"
					style="left: {pct}%;"
				></span>
			{/each}
		</div>

		<!-- 左滑块（最低） -->
		<button
			type="button"
			role="slider"
			aria-label="最低"
			aria-valuemin={0}
			aria-valuemax={maxIndex}
			aria-valuenow={minIndex}
			aria-valuetext={minOption?.label ?? ''}
			title={`最低：${minOption?.label ?? ''}`}
			{disabled}
			class="border-primary bg-background focus-visible:ring-ring absolute top-1/2 h-4 w-4 -translate-x-1/2 -translate-y-1/2 cursor-grab rounded-full border-2 shadow-sm transition-transform hover:scale-110 focus-visible:ring-2 focus-visible:outline-none active:cursor-grabbing {dragging ===
			'min'
				? 'z-30 scale-110'
				: minIndex === lastIndex
					? 'z-20'
					: 'z-10'}"
			style="left: {minPercent}%;"
			onpointerdown={(e) => handleThumbPointerDown('min', e)}
			onkeydown={(e) => handleThumbKeydown('min', e)}
		></button>

		<!-- 右滑块（最高） -->
		<button
			type="button"
			role="slider"
			aria-label="最高"
			aria-valuemin={minIndex}
			aria-valuemax={lastIndex}
			aria-valuenow={maxIndex}
			aria-valuetext={maxOption?.label ?? ''}
			title={`最高：${maxOption?.label ?? ''}`}
			{disabled}
			class="border-primary bg-background focus-visible:ring-ring absolute top-1/2 h-4 w-4 -translate-x-1/2 -translate-y-1/2 cursor-grab rounded-full border-2 shadow-sm transition-transform hover:scale-110 focus-visible:ring-2 focus-visible:outline-none active:cursor-grabbing {dragging ===
			'max'
				? 'z-30 scale-110'
				: 'z-20'}"
			style="left: {maxPercent}%;"
			onpointerdown={(e) => handleThumbPointerDown('max', e)}
			onkeydown={(e) => handleThumbKeydown('max', e)}
		></button>
	</div>

	<!-- 两端刻度文字 -->
	<div class="text-muted-foreground/80 flex items-center justify-between text-[11px]">
		<span>{options[0]?.shortLabel ?? options[0]?.label ?? ''}</span>
		<span>{options[lastIndex]?.shortLabel ?? options[lastIndex]?.label ?? ''}</span>
	</div>
</div>
