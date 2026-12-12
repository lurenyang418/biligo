<script lang="ts">
	import * as AlertDialog from '$lib/components/ui/alert-dialog';
	import { Badge } from '$lib/components/ui/badge';
	import { Button } from '$lib/components/ui/button';
	import ResponsiveSheet from '$lib/components/responsive-sheet.svelte';
	import Loading from '$lib/components/ui/Loading.svelte';
	import ArchiveIcon from '@lucide/svelte/icons/archive';
	import CheckIcon from '@lucide/svelte/icons/check';
	import CopyIcon from '@lucide/svelte/icons/copy';
	import DatabaseIcon from '@lucide/svelte/icons/database';
	import EraserIcon from '@lucide/svelte/icons/eraser';
	import HardDriveIcon from '@lucide/svelte/icons/hard-drive';
	import ImageOffIcon from '@lucide/svelte/icons/image-off';
	import ListXIcon from '@lucide/svelte/icons/list-x';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import RotateCcwIcon from '@lucide/svelte/icons/rotate-ccw';
	import UploadIcon from '@lucide/svelte/icons/upload';
	import { toast } from 'svelte-sonner';
	import type { DatabaseSettingsStore } from '$lib/stores/settings/database.svelte';
	import { formatBytes } from '$lib/stores/settings/database.svelte';

	interface Props {
		store: DatabaseSettingsStore;
		open?: boolean;
		onOpenChange?: (open: boolean) => void;
		isMobile?: boolean;
	}

	let { store, open = false, onOpenChange = () => {}, isMobile = false }: Props = $props();

	let importFileInput = $state<HTMLInputElement | undefined>(undefined);
	let showEmptyTables = $state(false);
	let copiedPath = $state(false);
	let copiedPathTimer: ReturnType<typeof setTimeout> | undefined;

	const nonEmptyTables = $derived(
		store.status ? store.status.tables.filter((t) => t.rows > 0) : []
	);
	const emptyTableCount = $derived(
		store.status ? store.status.tables.filter((t) => t.rows === 0).length : 0
	);
	const visibleTables = $derived(showEmptyTables ? (store.status?.tables ?? []) : nonEmptyTables);

	async function copyDbPath(path: string) {
		try {
			await navigator.clipboard.writeText(path);
			copiedPath = true;
			if (copiedPathTimer) clearTimeout(copiedPathTimer);
			copiedPathTimer = setTimeout(() => {
				copiedPath = false;
			}, 1800);
			toast.success('已复制数据库路径');
		} catch {
			toast.error('复制失败');
		}
	}

	function selectImportFile() {
		importFileInput?.click();
	}

	function handleImportPicked(event: Event) {
		const input = event.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		input.value = '';
		if (!file) return;
		store.requestImportRestore(file);
	}
</script>

<!-- 数据库管理抽屉 / 内联面板 -->
<ResponsiveSheet
	{open}
	{onOpenChange}
	title="数据库管理"
	titleTooltip="查看数据库文件信息与各表数据量；可清理缓存、压缩或备份数据库。"
	{isMobile}
>
	<Button
		slot="header-actions"
		type="button"
		size="icon"
		variant="outline"
		class="h-8 w-8 cursor-pointer"
		title="刷新数据库状态与备份"
		aria-label="刷新数据库状态"
		onclick={() => store.loadAll()}
		disabled={store.loading || store.backupsLoading}
	>
		<RefreshCwIcon class="h-4 w-4 {store.loading || store.backupsLoading ? 'animate-spin' : ''}" />
	</Button>

	<div class="flex flex-col">
		<div class="space-y-4 {isMobile ? 'px-4 py-4' : 'px-6 py-5'}">
			{#if store.loading && !store.status}
				<div class="flex justify-center py-12">
					<Loading />
				</div>
			{:else if store.status}
				<!-- 1. 数据库概览与数据量 -->
				<section class="space-y-3">
					<div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
						<div
							class="bg-muted/20 flex items-center justify-between gap-2 rounded-xl border px-3.5 py-2.5"
						>
							<span class="text-muted-foreground text-xs" data-glossary-ignore="true">
								主库大小
							</span>
							<span class="text-sm font-semibold tabular-nums">
								{formatBytes(store.status.db_size_bytes)}
							</span>
						</div>
						<div
							class="bg-muted/20 flex items-center justify-between gap-2 rounded-xl border px-3.5 py-2.5"
						>
							<span class="text-muted-foreground text-xs" data-glossary-ignore="true">
								WAL 日志
							</span>
							<span class="text-sm font-semibold tabular-nums">
								{formatBytes(store.status.wal_size_bytes)}
							</span>
						</div>
						<div
							class="bg-muted/20 flex items-center justify-between gap-2 rounded-xl border px-3.5 py-2.5"
						>
							<span class="text-muted-foreground text-xs" data-glossary-ignore="true">
								可回收空间
							</span>
							<span
								class="text-sm font-semibold tabular-nums {store.status.reclaimable_bytes >
								1024 * 1024
									? 'text-amber-500'
									: ''}"
							>
								{formatBytes(store.status.reclaimable_bytes)}
							</span>
						</div>
					</div>

					<!-- 文件路径（可一键复制） -->
					<div
						class="bg-muted/25 flex items-center justify-between gap-2 rounded-lg border px-3 py-1.5"
					>
						<div class="flex min-w-0 items-center gap-2 text-xs">
							<DatabaseIcon class="text-muted-foreground h-3.5 w-3.5 shrink-0" />
							<code class="text-muted-foreground truncate font-mono" title={store.status.path}>
								{store.status.path}
							</code>
						</div>
						<Button
							type="button"
							size="icon"
							variant="ghost"
							class="h-6 w-6 shrink-0 cursor-pointer"
							title="复制路径"
							aria-label="复制路径"
							onclick={() => copyDbPath(store.status!.path)}
						>
							{#if copiedPath}
								<CheckIcon class="h-3.5 w-3.5 text-emerald-500" />
							{:else}
								<CopyIcon class="h-3.5 w-3.5" />
							{/if}
						</Button>
					</div>

					{#if store.status.reclaimable_bytes > 1024 * 1024}
						<div
							class="rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-1.5 text-xs text-amber-600 dark:text-amber-300"
						>
							可回收空间较大，可执行下方「压缩数据库」释放磁盘空间。
						</div>
					{/if}

					<!-- 各表数据量胶囊（默认只展示有数据的表） -->
					<div class="flex flex-wrap items-center gap-1.5">
						{#each visibleTables as stat (stat.table)}
							<span
								class="bg-card inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1 text-xs {stat.rows ===
								0
									? 'opacity-55'
									: ''}"
								title={stat.table}
							>
								<span class="text-muted-foreground" data-glossary-ignore="true">{stat.label}</span>
								<span class="font-semibold tabular-nums">{stat.rows}</span>
							</span>
						{/each}
						{#if emptyTableCount > 0}
							<button
								type="button"
								class="text-muted-foreground hover:text-foreground cursor-pointer rounded-md border border-dashed px-2.5 py-1 text-xs transition-colors"
								onclick={() => (showEmptyTables = !showEmptyTables)}
							>
								{showEmptyTables ? '收起空表' : `+${emptyTableCount} 个空表`}
							</button>
						{/if}
					</div>
				</section>

				<!-- 2. 清理与维护（4 项紧凑横向胶囊） -->
				<section class="space-y-2 border-t pt-4">
					<h3 class="text-muted-foreground text-xs font-medium" data-glossary-ignore="true">
						清理与维护
					</h3>
					<div class="grid grid-cols-2 gap-2 lg:grid-cols-4">
						<button
							type="button"
							class="bg-muted/20 hover:bg-accent/60 flex cursor-pointer items-center gap-2 rounded-xl border px-3 py-2.5 text-left transition-colors"
							title="清空 image_proxy_cache 表，图片将按需重新拉取"
							data-glossary-ignore="true"
							onclick={() =>
								store.requestAction(
									'clear_image_cache',
									'清理图片代理缓存',
									'清空网页图片代理缓存，图片将按需重新拉取。'
								)}
						>
							<ImageOffIcon class="text-muted-foreground h-4 w-4 shrink-0" />
							<span class="truncate text-xs font-medium" data-glossary-ignore="true">
								清理图片缓存
							</span>
						</button>

						<button
							type="button"
							class="bg-muted/20 hover:bg-accent/60 flex cursor-pointer items-center gap-2 rounded-xl border px-3 py-2.5 text-left transition-colors"
							title="删除已完成或失败的历史任务队列记录"
							data-glossary-ignore="true"
							onclick={() =>
								store.requestAction(
									'clear_queue_history',
									'清理任务队列历史',
									'删除已经完成或失败的任务队列记录（删除来源/添加来源等历史任务）。'
								)}
						>
							<ListXIcon class="text-muted-foreground h-4 w-4 shrink-0" />
							<span class="truncate text-xs font-medium" data-glossary-ignore="true">
								清理队列历史
							</span>
						</button>

						<button
							type="button"
							class="bg-muted/20 hover:bg-accent/60 flex cursor-pointer items-center gap-2 rounded-xl border px-3 py-2.5 text-left transition-colors"
							title="删除无主分 P 等孤立数据库记录"
							data-glossary-ignore="true"
							onclick={() =>
								store.requestAction('clean_orphans', '清理孤立记录', '删除无主分P记录。', true)}
						>
							<EraserIcon class="text-muted-foreground h-4 w-4 shrink-0" />
							<span class="truncate text-xs font-medium" data-glossary-ignore="true">
								清理孤立记录
							</span>
						</button>

						<button
							type="button"
							class="bg-muted/20 hover:bg-accent/60 flex cursor-pointer items-center gap-2 rounded-xl border px-3 py-2.5 text-left transition-colors"
							title="执行 VACUUM 回收磁盘空间（当前约 {formatBytes(
								store.status.reclaimable_bytes
							)}）"
							data-glossary-ignore="true"
							onclick={() =>
								store.requestAction(
									'vacuum',
									'压缩数据库',
									'执行 VACUUM 回收删除数据后留下的磁盘空间，可能需要几秒到几十秒。'
								)}
						>
							<HardDriveIcon class="text-muted-foreground h-4 w-4 shrink-0" />
							<span class="truncate text-xs font-medium" data-glossary-ignore="true">
								压缩数据库
							</span>
						</button>
					</div>
				</section>

				<!-- 3. 备份与恢复 -->
				<section class="space-y-2.5 border-t pt-4">
					<div class="flex items-center justify-between gap-2">
						<div class="text-muted-foreground text-xs font-medium" data-glossary-ignore="true">
							备份与恢复
						</div>
						<div class="flex items-center gap-1.5">
							<input
								bind:this={importFileInput}
								type="file"
								accept=".sqlite,.db"
								class="hidden"
								onchange={handleImportPicked}
							/>
							<Button
								type="button"
								size="icon"
								variant="default"
								class="h-8 w-8 cursor-pointer"
								title="立即备份（使用 VACUUM INTO 生成完整快照，不锁库）"
								aria-label="立即备份"
								onclick={() =>
									store.requestAction(
										'backup',
										'备份数据库',
										'生成一份完整数据库快照到配置目录（data-backup-时间戳.sqlite），不影响当前运行。'
									)}
							>
								<ArchiveIcon class="h-4 w-4" />
							</Button>
							<Button
								type="button"
								size="icon"
								variant="outline"
								class="h-8 w-8 cursor-pointer"
								title="导入备份（.sqlite / .db）"
								aria-label="导入备份"
								onclick={selectImportFile}
							>
								<UploadIcon class="h-4 w-4" />
							</Button>
						</div>
					</div>

					{#if store.backups.length === 0}
						<div
							class="text-muted-foreground rounded-lg border border-dashed py-4 text-center text-xs"
						>
							暂无备份快照
						</div>
					{:else}
						<div class="bg-card divide-y overflow-hidden rounded-lg border">
							{#each store.backups as backup (backup.name)}
								<div
									class="hover:bg-muted/30 flex items-center justify-between gap-3 px-3 py-2 transition-colors"
								>
									<div class="min-w-0">
										<div class="flex items-center gap-1.5">
											<span class="truncate font-mono text-xs font-medium">{backup.name}</span>
											{#if backup.is_import}
												<Badge variant="secondary" class="h-4 px-1.5 text-[10px]">外部导入</Badge>
											{/if}
										</div>
										<div class="text-muted-foreground mt-0.5 text-[11px] tabular-nums">
											{formatBytes(backup.size_bytes)} · {backup.created_at}
										</div>
									</div>
									<Button
										type="button"
										size="icon"
										variant="outline"
										class="text-destructive border-destructive/40 hover:bg-destructive/10 h-7 w-7 shrink-0 cursor-pointer"
										title="从此备份恢复"
										aria-label="从此备份恢复"
										onclick={() => store.confirmRestore(backup)}
									>
										<RotateCcwIcon class="h-3.5 w-3.5" />
									</Button>
								</div>
							{/each}
						</div>
						<p class="text-muted-foreground text-[11px]" data-glossary-ignore="true">
							恢复前会自动备份当前库（data.sqlite.pre-restore-*），重启服务后生效。
						</p>
					{/if}
				</section>
			{/if}
		</div>
	</div>
</ResponsiveSheet>

<!-- 数据库维护确认对话框 -->
<AlertDialog.Root
	open={!!store.action}
	onOpenChange={(next) => {
		if (!next) store.action = null;
	}}
>
	<AlertDialog.Content class="max-w-md">
		<AlertDialog.Header>
			<AlertDialog.Title class={store.action?.danger ? 'text-destructive' : ''}>
				{store.action?.label}
			</AlertDialog.Title>
			<AlertDialog.Description>{store.action?.description}</AlertDialog.Description>
		</AlertDialog.Header>
		<AlertDialog.Footer class="flex justify-end gap-2 pt-4">
			<Button
				type="button"
				variant="outline"
				disabled={store.actionRunning}
				onclick={() => (store.action = null)}
			>
				取消
			</Button>
			<Button
				type="button"
				variant={store.action?.danger ? 'destructive' : 'default'}
				disabled={store.actionRunning}
				onclick={() => store.runAction()}
			>
				{store.actionRunning ? '执行中...' : '确认执行'}
			</Button>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>

<!-- 数据库恢复确认对话框 -->
<AlertDialog.Root
	open={!!store.restoreTarget}
	onOpenChange={(next) => {
		if (!next) store.restoreTarget = null;
	}}
>
	<AlertDialog.Content class="max-w-md">
		<AlertDialog.Header>
			<AlertDialog.Title class="text-destructive">恢复数据库</AlertDialog.Title>
			<AlertDialog.Description>
				<p class="mb-2">确定要用以下备份替换当前数据库吗？</p>
				<div class="bg-muted/50 rounded-md border p-3 font-mono text-xs">
					<p class="break-all">{store.restoreTarget?.name}</p>
					<p class="text-muted-foreground mt-1">
						{formatBytes(store.restoreTarget?.size_bytes ?? 0)} · {store.restoreTarget?.created_at}
					</p>
				</div>
				<div
					class="mt-3 rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300"
				>
					恢复将在重启后生效，当前数据库会先自动保留一份快照。
				</div>
			</AlertDialog.Description>
		</AlertDialog.Header>
		<AlertDialog.Footer class="flex justify-end gap-2 pt-4">
			<Button
				type="button"
				variant="outline"
				disabled={store.restoreRunning}
				onclick={() => (store.restoreTarget = null)}
			>
				取消
			</Button>
			<Button
				type="button"
				variant="destructive"
				disabled={store.restoreRunning}
				onclick={() => store.runRestore()}
			>
				{store.restoreRunning ? '安排中...' : '确认恢复'}
			</Button>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>

<!-- 数据库导入备份确认对话框 -->
<AlertDialog.Root
	open={!!store.importRestoreTarget}
	onOpenChange={(next) => {
		if (!next) store.importRestoreTarget = null;
	}}
>
	<AlertDialog.Content class="max-w-md">
		<AlertDialog.Header>
			<AlertDialog.Title class="text-destructive">导入备份包并恢复</AlertDialog.Title>
			<AlertDialog.Description>
				<p class="mb-2">确定要导入以下备份包并替换当前数据库吗？</p>
				<div class="bg-muted/50 rounded-md border p-3 font-mono text-xs">
					<p class="break-all">{store.importRestoreTarget?.name}</p>
					<p class="text-muted-foreground mt-1">
						{formatBytes(store.importRestoreTarget?.size_bytes ?? 0)}
					</p>
				</div>
				<div
					class="mt-3 rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300"
				>
					导入后会校验备份包有效性，恢复将在重启后生效，当前库会自动保留一份快照。
				</div>
			</AlertDialog.Description>
		</AlertDialog.Header>
		<AlertDialog.Footer class="flex justify-end gap-2 pt-4">
			<Button
				type="button"
				variant="outline"
				disabled={store.importRestoreRunning}
				onclick={() => (store.importRestoreTarget = null)}
			>
				取消
			</Button>
			<Button
				type="button"
				variant="destructive"
				disabled={store.importRestoreRunning}
				onclick={() => store.runImportRestore()}
			>
				{store.importRestoreRunning ? '导入中...' : '确认导入并恢复'}
			</Button>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>
