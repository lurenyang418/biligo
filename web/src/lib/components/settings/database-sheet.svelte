<script lang="ts">
	import * as AlertDialog from '$lib/components/ui/alert-dialog';
	import { Badge } from '$lib/components/ui/badge';
	import { Button } from '$lib/components/ui/button';
	import ResponsiveSheet from '$lib/components/responsive-sheet.svelte';
	import Loading from '$lib/components/ui/Loading.svelte';
	import ArchiveIcon from '@lucide/svelte/icons/archive';
	import DatabaseIcon from '@lucide/svelte/icons/database';
	import HardDriveIcon from '@lucide/svelte/icons/hard-drive';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import TrashIcon from '@lucide/svelte/icons/trash-2';
	import UploadIcon from '@lucide/svelte/icons/upload';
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
	description="数据库占用统计、清理维护与快照备份恢复"
	titleTooltip="查看数据库文件信息与各表数据量；可清理缓存、压缩或备份数据库。"
	{isMobile}
>
	<div class="flex flex-col">
		<div class="space-y-4 {isMobile ? 'px-4 py-4' : 'px-6 py-5'}">
			{#if store.loading && !store.status}
				<div class="flex justify-center py-12">
					<Loading />
				</div>
			{:else if store.status}
				<!-- 1. 数据库概览与数据量 -->
				<section class="bg-muted/20 space-y-3 rounded-xl border p-4">
					<div class="flex items-center justify-between gap-2">
						<div class="flex items-center gap-1.5 text-sm font-medium" data-glossary-ignore="true">
							<DatabaseIcon class="text-muted-foreground h-4 w-4" />
							<span>数据库状态</span>
						</div>
						<Button
							type="button"
							size="sm"
							variant="ghost"
							class="h-7 cursor-pointer px-2 text-xs"
							onclick={() => store.loadStatus()}
							disabled={store.loading}
						>
							<RefreshCwIcon class="mr-1.5 h-3.5 w-3.5 {store.loading ? 'animate-spin' : ''}" />
							{store.loading ? '刷新中...' : '刷新'}
						</Button>
					</div>

					<div class="grid grid-cols-3 gap-2.5">
						<div class="bg-card rounded-lg border px-3 py-2">
							<div class="text-muted-foreground text-[11px]" data-glossary-ignore="true">
								主库大小
							</div>
							<div class="mt-0.5 text-sm font-semibold tabular-nums">
								{formatBytes(store.status.db_size_bytes)}
							</div>
						</div>
						<div class="bg-card rounded-lg border px-3 py-2">
							<div class="text-muted-foreground text-[11px]" data-glossary-ignore="true">
								WAL 日志
							</div>
							<div class="mt-0.5 text-sm font-semibold tabular-nums">
								{formatBytes(store.status.wal_size_bytes)}
							</div>
						</div>
						<div class="bg-card rounded-lg border px-3 py-2">
							<div class="text-muted-foreground text-[11px]" data-glossary-ignore="true">
								可回收空间
							</div>
							<div
								class="mt-0.5 text-sm font-semibold tabular-nums {store.status.reclaimable_bytes >
								1024 * 1024
									? 'text-amber-500'
									: ''}"
							>
								{formatBytes(store.status.reclaimable_bytes)}
							</div>
						</div>
					</div>

					<code
						class="bg-background/70 text-muted-foreground block truncate rounded-md border px-2.5 py-1.5 font-mono text-xs"
						title={store.status.path}
					>
						{store.status.path}
					</code>

					{#if store.status.reclaimable_bytes > 1024 * 1024}
						<div
							class="rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-1.5 text-xs text-amber-600 dark:text-amber-300"
						>
							可回收空间较大，可执行下方「压缩数据库」释放磁盘空间。
						</div>
					{/if}

					<!-- 各表行数紧凑矩阵 -->
					<div class="grid grid-cols-2 gap-1.5 pt-1 sm:grid-cols-3 lg:grid-cols-4">
						{#each store.status.tables as stat (stat.table)}
							<div
								class="bg-card flex items-center justify-between gap-2 rounded-md border px-2.5 py-1.5 {stat.rows ===
								0
									? 'opacity-65'
									: ''}"
							>
								<span
									class="text-muted-foreground truncate text-xs"
									title={stat.table}
									data-glossary-ignore="true"
								>
									{stat.label}
								</span>
								<span class="text-xs font-semibold tabular-nums">{stat.rows}</span>
							</div>
						{/each}
					</div>
				</section>

				<!-- 2. 维护清理（4 项正好满行） -->
				<section class="space-y-2">
					<h3 class="text-sm font-medium" data-glossary-ignore="true">清理与维护</h3>
					<div class="grid grid-cols-2 gap-2 md:grid-cols-4">
						<button
							type="button"
							class="bg-card hover:bg-accent/60 flex cursor-pointer flex-col items-start gap-1 rounded-xl border p-3 text-left transition-colors"
							title="清空 image_proxy_cache 表，图片将按需重新拉取"
							data-glossary-ignore="true"
							onclick={() =>
								store.requestAction(
									'clear_image_cache',
									'清理图片代理缓存',
									'清空网页图片代理缓存，图片将按需重新拉取。'
								)}
						>
							<TrashIcon class="text-muted-foreground h-4 w-4" />
							<span class="mt-0.5 text-xs font-medium" data-glossary-ignore="true">
								清理图片缓存
							</span>
						</button>

						<button
							type="button"
							class="bg-card hover:bg-accent/60 flex cursor-pointer flex-col items-start gap-1 rounded-xl border p-3 text-left transition-colors"
							title="删除已完成或失败的历史任务队列记录"
							data-glossary-ignore="true"
							onclick={() =>
								store.requestAction(
									'clear_queue_history',
									'清理任务队列历史',
									'删除已经完成或失败的任务队列记录（删除来源/添加来源等历史任务）。'
								)}
						>
							<TrashIcon class="text-muted-foreground h-4 w-4" />
							<span class="mt-0.5 text-xs font-medium" data-glossary-ignore="true">
								清理队列历史
							</span>
						</button>

						<button
							type="button"
							class="bg-card hover:bg-accent/60 flex cursor-pointer flex-col items-start gap-1 rounded-xl border p-3 text-left transition-colors"
							title="删除无主分 P 等孤立数据库记录"
							data-glossary-ignore="true"
							onclick={() =>
								store.requestAction('clean_orphans', '清理孤立记录', '删除无主分P记录。', true)}
						>
							<TrashIcon class="text-muted-foreground h-4 w-4" />
							<span class="mt-0.5 text-xs font-medium" data-glossary-ignore="true">
								清理孤立记录
							</span>
						</button>

						<button
							type="button"
							class="bg-card hover:bg-accent/60 flex cursor-pointer flex-col items-start gap-1 rounded-xl border p-3 text-left transition-colors"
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
							<HardDriveIcon class="text-muted-foreground h-4 w-4" />
							<span class="mt-0.5 text-xs font-medium" data-glossary-ignore="true">压缩数据库</span>
						</button>
					</div>
				</section>

				<!-- 3. 备份与恢复（备份 / 导入 / 列表一体化） -->
				<section class="bg-muted/20 space-y-3 rounded-xl border p-4">
					<div class="flex flex-wrap items-center justify-between gap-2">
						<div class="flex items-center gap-1.5 text-sm font-medium" data-glossary-ignore="true">
							<ArchiveIcon class="text-muted-foreground h-4 w-4" />
							<span>备份与恢复</span>
						</div>
						<div class="flex flex-wrap items-center gap-1.5">
							<input
								bind:this={importFileInput}
								type="file"
								accept=".sqlite,.db"
								class="hidden"
								onchange={handleImportPicked}
							/>
							<Button
								type="button"
								size="sm"
								variant="default"
								class="h-7 cursor-pointer px-2.5 text-xs"
								title="使用 VACUUM INTO 生成完整快照，不锁库"
								onclick={() =>
									store.requestAction(
										'backup',
										'备份数据库',
										'生成一份完整数据库快照到配置目录（data-backup-时间戳.sqlite），不影响当前运行。'
									)}
							>
								<ArchiveIcon class="mr-1.5 h-3.5 w-3.5" />
								立即备份
							</Button>
							<Button
								type="button"
								size="sm"
								variant="outline"
								class="h-7 cursor-pointer px-2.5 text-xs"
								title="导入其他设备导出的 .sqlite / .db 备份文件并恢复"
								onclick={selectImportFile}
							>
								<UploadIcon class="mr-1.5 h-3.5 w-3.5" />
								导入备份
							</Button>
							<Button
								type="button"
								size="sm"
								variant="ghost"
								class="h-7 w-7 cursor-pointer p-0"
								title="刷新备份列表"
								onclick={() => store.loadBackups()}
								disabled={store.backupsLoading}
							>
								<RefreshCwIcon class="h-3.5 w-3.5 {store.backupsLoading ? 'animate-spin' : ''}" />
							</Button>
						</div>
					</div>

					{#if store.backups.length === 0}
						<div
							class="text-muted-foreground rounded-lg border border-dashed py-5 text-center text-xs"
						>
							暂无备份，点击「立即备份」生成快照或「导入备份」上传 .sqlite 文件。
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
										size="sm"
										variant="outline"
										class="text-destructive border-destructive/40 hover:bg-destructive/10 h-7 shrink-0 cursor-pointer px-2.5 text-xs"
										onclick={() => store.confirmRestore(backup)}
									>
										恢复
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
