<script lang="ts">
	import * as AlertDialog from '$lib/components/ui/alert-dialog/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import { VIDEO_SOURCES, type VideoSourceType } from '$lib/consts';
	import type { VideoSourcesResponse } from '$lib/types';
	import CheckIcon from '@lucide/svelte/icons/check';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import RotateCcwIcon from '@lucide/svelte/icons/rotate-ccw';
	import XIcon from '@lucide/svelte/icons/x';

	export let open = false;
	export let selectedSourceType: VideoSourceType | '' = '';
	export let selectedSourceId = '';
	export let videoSources: VideoSourcesResponse | null = null;
	export let forceReset = false;
	export let resettingAll = false;
	export let onConfirm: () => void = () => {};
</script>

<!-- 批量重置确认对话框 -->
<AlertDialog.Root bind:open>
	<AlertDialog.Content class="max-w-md">
		<AlertDialog.Header>
			<AlertDialog.Title>批量重置确认</AlertDialog.Title>
			<AlertDialog.Description class="text-xs">
				{#if selectedSourceType && selectedSourceId && videoSources}
					{@const sourceConfig = Object.values(VIDEO_SOURCES).find(
						(config) => config.type === selectedSourceType
					)}
					{@const sources = videoSources[selectedSourceType as VideoSourceType]}
					{@const currentSource = sources?.find((s) => s.id.toString() === selectedSourceId)}
					{#if sourceConfig && currentSource}
						将重置「{currentSource.name}」视频源下的视频任务状态并重新排队下载。
					{:else}
						将重置当前筛选条件下的视频任务状态并重新排队下载。
					{/if}
				{:else}
					将重置全部视频任务状态并重新排队下载。
				{/if}
			</AlertDialog.Description>
		</AlertDialog.Header>

		<!-- 重置模式双选卡片 -->
		<div class="mt-2 space-y-2">
			<button
				type="button"
				disabled={resettingAll}
				onclick={() => (forceReset = false)}
				class="flex w-full cursor-pointer items-start justify-between gap-3 rounded-xl border p-3 text-left transition-colors {!forceReset
					? 'border-primary bg-accent/45'
					: 'bg-muted/20 hover:bg-muted/40'}"
			>
				<div class="space-y-0.5">
					<div class="text-sm font-medium">只重置失败任务（推荐）</div>
					<p class="text-muted-foreground text-xs">仅重试失败项，已完成的任务保持不变。</p>
				</div>
				<span
					class="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-full border {!forceReset
						? 'border-primary bg-primary text-primary-foreground'
						: 'border-muted-foreground/40'}"
				>
					{#if !forceReset}
						<CheckIcon class="h-2.5 w-2.5" />
					{/if}
				</span>
			</button>

			<button
				type="button"
				disabled={resettingAll}
				onclick={() => (forceReset = true)}
				class="flex w-full cursor-pointer items-start justify-between gap-3 rounded-xl border p-3 text-left transition-colors {forceReset
					? 'border-destructive/60 bg-destructive/5'
					: 'bg-muted/20 hover:bg-muted/40'}"
			>
				<div class="space-y-0.5">
					<div class="text-sm font-medium">强制重置全部任务</div>
					<p class="text-muted-foreground text-xs">
						将所有任务重置为未开始并重新下载，可能覆盖本地文件。
					</p>
				</div>
				<span
					class="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-full border {forceReset
						? 'border-destructive bg-destructive text-white'
						: 'border-muted-foreground/40'}"
				>
					{#if forceReset}
						<CheckIcon class="h-2.5 w-2.5" />
					{/if}
				</span>
			</button>
		</div>

		<AlertDialog.Footer class="mt-4 flex-row justify-end gap-1.5">
			<Button
				size="icon"
				variant="outline"
				class="h-9 w-9 cursor-pointer"
				disabled={resettingAll}
				title="取消"
				aria-label="取消"
				onclick={() => (open = false)}
			>
				<XIcon class="h-4 w-4" />
			</Button>
			<Button
				size="icon"
				variant={forceReset ? 'destructive' : 'default'}
				class="h-9 w-9 cursor-pointer"
				disabled={resettingAll}
				title={resettingAll ? '重置中...' : forceReset ? '确认强制重置' : '确认重置失败任务'}
				aria-label="确认重置"
				onclick={onConfirm}
			>
				{#if resettingAll}
					<LoaderCircleIcon class="h-4 w-4 animate-spin" />
				{:else}
					<RotateCcwIcon class="h-4 w-4" />
				{/if}
			</Button>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>
