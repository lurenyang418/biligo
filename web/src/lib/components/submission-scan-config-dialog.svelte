<script lang="ts">
	import * as AlertDialog from '$lib/components/ui/alert-dialog';
	import { Button } from '$lib/components/ui/button';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import { Switch } from '$lib/components/ui/switch';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import SaveIcon from '@lucide/svelte/icons/save';
	import XIcon from '@lucide/svelte/icons/x';

	export let open = false;
	export let batchSize = '0';
	export let adaptiveScan = false;
	export let adaptiveMaxHours = '24';
	export let loading = false;
	export let saving = false;
	export let onReload: () => void = () => {};
	export let onSave: () => void = () => {};
</script>

<!-- 扫描策略设置弹窗 -->
<AlertDialog.Root bind:open>
	<AlertDialog.Content class="max-w-md">
		<AlertDialog.Header>
			<AlertDialog.Title>扫描策略设置</AlertDialog.Title>
			<AlertDialog.Description class="text-xs">
				覆盖合集、收藏夹与 UP 主投稿源，合理分批与降频可降低风控概率。
			</AlertDialog.Description>
		</AlertDialog.Header>

		<div class="mt-2 space-y-4">
			<!-- 每轮扫描数量 -->
			<div class="space-y-1.5">
				<Label for="scan-batch-size" class="text-xs font-medium">每轮扫描数量</Label>
				<Input
					id="scan-batch-size"
					type="number"
					min="0"
					step="1"
					class="h-9 tabular-nums"
					disabled={loading || saving}
					bind:value={batchSize}
				/>
				<p class="text-muted-foreground text-xs">0 表示不限制；订阅源较多时建议设置为 20 ~ 40。</p>
			</div>

			<!-- 自适应扫描频率 -->
			<div class="bg-muted/20 space-y-3 rounded-xl border p-3.5">
				<label for="scan-adaptive" class="flex cursor-pointer items-center justify-between gap-3">
					<div class="space-y-0.5">
						<div class="text-sm font-medium">自适应扫描频率</div>
						<p class="text-muted-foreground text-xs">连续无更新的源自动逐步延长扫描间隔</p>
					</div>
					<Switch id="scan-adaptive" disabled={loading || saving} bind:checked={adaptiveScan} />
				</label>

				{#if adaptiveScan}
					<div class="space-y-1.5 border-t pt-3">
						<div class="flex items-center justify-between gap-3">
							<Label for="scan-max-hours" class="text-muted-foreground text-xs">
								最大间隔（小时）
							</Label>
							<Input
								id="scan-max-hours"
								type="number"
								min="1"
								max="168"
								step="1"
								class="h-8 w-24 text-center tabular-nums"
								disabled={loading || saving}
								bind:value={adaptiveMaxHours}
							/>
						</div>
						<p class="text-muted-foreground text-[11px]">范围 1 ~ 168 小时（最长 7 天）。</p>
					</div>
				{/if}
			</div>
		</div>

		<AlertDialog.Footer class="mt-4 flex-row justify-end gap-1.5">
			<Button
				size="icon"
				variant="outline"
				class="h-9 w-9 cursor-pointer"
				disabled={loading || saving}
				title="重新读取当前配置"
				aria-label="刷新"
				onclick={onReload}
			>
				<RefreshCwIcon class="h-4 w-4 {loading ? 'animate-spin' : ''}" />
			</Button>
			<Button
				size="icon"
				variant="outline"
				class="h-9 w-9 cursor-pointer"
				disabled={saving}
				title="关闭"
				aria-label="关闭"
				onclick={() => (open = false)}
			>
				<XIcon class="h-4 w-4" />
			</Button>
			<Button
				size="icon"
				class="h-9 w-9 cursor-pointer"
				disabled={loading || saving}
				title={saving ? '保存中…' : '保存扫描策略'}
				aria-label="保存"
				onclick={onSave}
			>
				{#if saving}
					<LoaderCircleIcon class="h-4 w-4 animate-spin" />
				{:else}
					<SaveIcon class="h-4 w-4" />
				{/if}
			</Button>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>
