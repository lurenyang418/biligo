<script lang="ts">
	import { Badge } from '$lib/components/ui/badge';
	import { Button } from '$lib/components/ui/button';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import { CustomSelect } from '$lib/components/ui/select';
	import { Switch } from '$lib/components/ui/switch';
	import ResponsiveSheet from '$lib/components/responsive-sheet.svelte';
	import BookOpenIcon from '@lucide/svelte/icons/book-open';
	import EyeIcon from '@lucide/svelte/icons/eye';
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import FolderTreeIcon from '@lucide/svelte/icons/folder-tree';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import SaveIcon from '@lucide/svelte/icons/save';
	import TriangleAlertIcon from '@lucide/svelte/icons/triangle-alert';
	import type { SettingsNamingStore } from '$lib/stores/settings/naming.svelte';

	interface Props {
		store: SettingsNamingStore;
		open?: boolean;
		onOpenChange?: (open: boolean) => void;
		isMobile?: boolean;
		saving?: boolean;
		onSave?: () => void;
	}

	let {
		store,
		open = false,
		onOpenChange = () => {},
		isMobile = false,
		saving = false,
		onSave = () => {}
	}: Props = $props();

	let showHelp = $state(false);

	const variableHelp = {
		video: [
			{ name: '{{title}}', desc: '视频标题' },
			{ name: '{{show_title}}', desc: '节目标题（同 title）' },
			{ name: '{{bvid}}', desc: 'BV 号' },
			{ name: '{{upper_name}}', desc: 'UP 主名称' },
			{ name: '{{upper_mid}}', desc: 'UP 主 ID' },
			{ name: '{{pubtime}}', desc: '发布时间' },
			{ name: '{{fav_time}}', desc: '收藏时间' },
			{ name: '{{ctime}}', desc: '创建时间' }
		],
		page: [
			{ name: '{{ptitle}}', desc: '分页标题' },
			{ name: '{{long_title}}', desc: '分页长标题（非番剧）' },
			{ name: '{{pid}} / {{pid_pad}}', desc: '分页号 / 补零分页号' },
			{ name: '{{episode}} / {{episode_pad}}', desc: '剧集号 / 补零剧集号' },
			{ name: '{{season}} / {{season_pad}}', desc: '季度号 / 补零季度号' },
			{ name: '{{series_title}}', desc: '番剧系列名' },
			{ name: '{{is_multi_page}}', desc: '是否多 P（合集统一模式）' },
			{ name: '{{year}} / {{studio}} / {{resolution}}', desc: '年份 / 制作方 / 分辨率' }
		],
		common: [
			{ name: '{{truncate title 10}}', desc: '按字符数截取前 10 字' },
			{ name: '{{truncate_bytes title 200}}', desc: '按 UTF-8 字节截取（超过 255 字节自动截断）' },
			{ name: '%Y-%m-%d %H:%M:%S', desc: '时间格式占位符（年-月-日 时:分:秒）' }
		]
	};

	const collectionFolderModeOptions = [
		{ value: 'separate', label: '分离模式（每视频独立目录）' },
		{ value: 'unified', label: '统一模式（同合集单目录）' },
		{ value: 'up_seasonal', label: '投稿源同 UP 分季' }
	];

	const nfoTimeTypeOptions = [
		{ value: 'favtime', label: '收藏时间' },
		{ value: 'pubtime', label: '发布时间' }
	];

	const hasValidationError = $derived(
		!store.pageNameValid || !store.multiPageNameValid || !store.collectionUnifiedNameValid
	);
</script>

<!-- 文件命名设置抽屉 / 内联面板 -->
<ResponsiveSheet
	{open}
	{onOpenChange}
	title="文件命名设置"
	titleTooltip="调整视频、分页、番剧等文件命名规则，以及目录结构和媒体库兼容方式。"
	{isMobile}
>
	<svelte:fragment slot="header-actions">
		{#if hasValidationError}
			<span class="text-xs text-red-500">请先修复模板错误</span>
		{/if}
		<Button
			type="button"
			size="icon"
			variant={showHelp ? 'secondary' : 'outline'}
			class="h-8 w-8 cursor-pointer"
			title={showHelp ? '收起变量速查' : '变量速查'}
			aria-label={showHelp ? '收起变量速查' : '变量速查'}
			onclick={() => (showHelp = !showHelp)}
		>
			<BookOpenIcon class="h-4 w-4" />
		</Button>
		<Button
			type="button"
			size="icon"
			disabled={saving || hasValidationError}
			title={saving ? '保存中...' : '保存设置'}
			aria-label={saving ? '保存中...' : '保存设置'}
			class="h-8 w-8 cursor-pointer"
			onclick={() => onSave()}
		>
			{#if saving}
				<LoaderCircleIcon class="h-4 w-4 animate-spin" />
			{:else}
				<SaveIcon class="h-4 w-4" />
			{/if}
		</Button>
	</svelte:fragment>
	<form
		onsubmit={(e) => {
			e.preventDefault();
			onSave();
		}}
		class="flex flex-col"
	>
		<div class="space-y-5 {isMobile ? 'px-4 py-4' : 'px-6 py-5'}">
			<!-- 1. 命名模板 -->
			<section class="space-y-3">
				<h3 class="text-muted-foreground text-xs font-medium" data-glossary-ignore="true">
					命名模板
				</h3>

				{#if showHelp}
					<div class="bg-muted/25 rounded-xl border p-3.5 text-xs">
						<div class="grid grid-cols-1 gap-3 md:grid-cols-2">
							<div class="space-y-1.5">
								<div class="text-foreground font-medium" data-glossary-ignore="true">视频变量</div>
								<div class="space-y-1">
									{#each variableHelp.video as item (item.name)}
										<div class="flex items-baseline gap-2">
											<code
												class="bg-background shrink-0 rounded border px-1.5 py-0.5 font-mono text-[11px]"
											>
												{item.name}
											</code>
											<span class="text-muted-foreground">{item.desc}</span>
										</div>
									{/each}
								</div>
							</div>
							<div class="space-y-1.5">
								<div class="text-foreground font-medium" data-glossary-ignore="true">
									分页与番剧变量
								</div>
								<div class="space-y-1">
									{#each variableHelp.page as item (item.name)}
										<div class="flex items-baseline gap-2">
											<code
												class="bg-background shrink-0 rounded border px-1.5 py-0.5 font-mono text-[11px]"
											>
												{item.name}
											</code>
											<span class="text-muted-foreground">{item.desc}</span>
										</div>
									{/each}
								</div>
							</div>
							<div class="space-y-1.5 border-t pt-2.5 md:col-span-2">
								<div class="text-foreground font-medium" data-glossary-ignore="true">
									常用函数与时间格式
								</div>
								<div class="flex flex-wrap gap-x-4 gap-y-1.5">
									{#each variableHelp.common as item (item.name)}
										<div class="flex items-baseline gap-1.5">
											<code
												class="bg-background rounded border px-1.5 py-0.5 font-mono text-[11px]"
											>
												{item.name}
											</code>
											<span class="text-muted-foreground">{item.desc}</span>
										</div>
									{/each}
								</div>
							</div>
						</div>
					</div>
				{/if}

				{#if store.videoNameHasPath && store.multiPageNameHasPath}
					<div
						class="flex items-start gap-2 rounded-lg border border-red-500/40 bg-red-500/10 px-3 py-2 text-xs text-red-600 dark:text-red-300"
					>
						<TriangleAlertIcon class="mt-0.5 h-3.5 w-3.5 shrink-0" />
						<span>
							视频目录模板和多 P
							文件名模板同时包含路径分隔符，建议仅在「视频目录模板」中设置子目录。
						</span>
					</div>
				{/if}

				<div class="grid grid-cols-1 gap-3 md:grid-cols-2">
					<div class="space-y-1">
						<Label
							for="video-name"
							class="text-muted-foreground text-xs"
							title="控制视频文件夹名称，支持使用 / 创建子目录"
							data-glossary-ignore="true"
						>
							视频目录模板
						</Label>
						<Input
							id="video-name"
							class="h-9 font-mono text-xs {store.multiPageNameHasPath && store.videoNameHasPath
								? 'border-amber-500'
								: ''}"
							bind:value={store.videoName}
							placeholder={`{{title}}`}
							oninput={(e) =>
								store.handleVideoNameChange((e.target as HTMLInputElement)?.value || '')}
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="page-name"
							class="text-muted-foreground text-xs"
							title="单 P 视频的文件名，不允许包含路径分隔符 / 或 \\"
							data-glossary-ignore="true"
						>
							单 P 文件名
						</Label>
						<Input
							id="page-name"
							class="h-9 font-mono text-xs {store.pageNameValid
								? ''
								: 'border-red-500 focus:border-red-500'}"
							bind:value={store.pageName}
							placeholder={`{{title}}`}
						/>
						{#if store.pageNameError}
							<p class="text-xs text-red-500">{store.pageNameError}</p>
						{/if}
					</div>

					<div class="space-y-1">
						<Label
							for="multi-page-name"
							class="text-muted-foreground text-xs"
							title="多 P 视频的单个分 P 文件名，不允许包含路径分隔符 / 或 \\"
							data-glossary-ignore="true"
						>
							多 P 文件名
						</Label>
						<Input
							id="multi-page-name"
							class="h-9 font-mono text-xs {!store.multiPageNameValid
								? 'border-red-500 focus:border-red-500'
								: store.videoNameHasPath && store.multiPageNameHasPath
									? 'border-amber-500'
									: ''}"
							bind:value={store.multiPageName}
							placeholder={`P{{pid_pad}} - {{ptitle}}`}
							oninput={(e) =>
								store.handleMultiPageNameChange((e.target as HTMLInputElement)?.value || '')}
						/>
						{#if store.multiPageNameError}
							<p class="text-xs text-red-500">{store.multiPageNameError}</p>
						{/if}
					</div>

					<div class="space-y-1">
						<Label
							for="folder-structure"
							class="text-muted-foreground text-xs"
							title="启用 Season 目录结构时使用的季度子目录模板"
							data-glossary-ignore="true"
						>
							季度子目录
						</Label>
						<Input
							id="folder-structure"
							class="h-9 font-mono text-xs"
							bind:value={store.folderStructure}
							placeholder={`Season {{season_pad}}`}
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="bangumi-folder-name"
							class="text-muted-foreground text-xs"
							title="番剧主文件夹名称，包含 tvshow.nfo 等元数据"
							data-glossary-ignore="true"
						>
							番剧主目录
						</Label>
						<Input
							id="bangumi-folder-name"
							class="h-9 font-mono text-xs"
							bind:value={store.bangumiFolderName}
							placeholder={`{{series_title}}`}
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="bangumi-name"
							class="text-muted-foreground text-xs"
							title="番剧每集的媒体文件名模板"
							data-glossary-ignore="true"
						>
							番剧文件名
						</Label>
						<Input
							id="bangumi-name"
							class="h-9 font-mono text-xs"
							bind:value={store.bangumiName}
							placeholder={`{{series_title}} S{{season_pad}}E{{pid_pad}} - {{ptitle}}`}
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="collection-folder-mode"
							class="text-muted-foreground text-xs"
							title="分离模式：每视频独立目录；统一模式：合并到同一合集目录；投稿源同 UP 分季：仅作用于 UP 主投稿源"
							data-glossary-ignore="true"
						>
							合集/投稿目录模式
						</Label>
						<CustomSelect
							id="collection-folder-mode"
							value={store.collectionFolderMode}
							options={collectionFolderModeOptions}
							onChange={(nextValue) =>
								(store.collectionFolderMode = String(nextValue ?? 'unified'))}
							class="border-input bg-background ring-offset-background focus-visible:ring-ring flex h-9 w-full rounded-md border px-2.5 py-1.5 text-sm focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:outline-none"
						/>
					</div>

					<div class="space-y-1">
						<Label
							for="time-format"
							class="text-muted-foreground text-xs"
							title={'控制 {{pubtime}}、{{fav_time}} 等时间变量的格式化样式'}
							data-glossary-ignore="true"
						>
							时间格式
						</Label>
						<Input
							id="time-format"
							class="h-9 font-mono text-xs"
							bind:value={store.timeFormat}
							placeholder="%Y-%m-%d"
						/>
					</div>

					{#if store.collectionFolderMode !== 'separate'}
						<div class="space-y-1 md:col-span-2">
							<Label
								for="collection-unified-name"
								class="text-muted-foreground text-xs"
								title="仅在合集/投稿目录模式为「统一模式」或「投稿源同 UP 分季」时生效，不允许使用路径分隔符"
								data-glossary-ignore="true"
							>
								合集统一文件名
							</Label>
							<Input
								id="collection-unified-name"
								class="h-9 font-mono text-xs {store.collectionUnifiedNameValid
									? ''
									: 'border-red-500 focus:border-red-500'}"
								bind:value={store.collectionUnifiedName}
								placeholder={`S01E{{episode_pad}}{{#if is_multi_page}}P{{pid_pad}}{{/if}} - {{title}}`}
							/>
							{#if store.collectionUnifiedNameError}
								<p class="text-xs text-red-500">{store.collectionUnifiedNameError}</p>
							{/if}
						</div>
					{/if}
				</div>
			</section>

			<!-- 2. 实时命名预览 -->
			<section class="space-y-2.5 border-t pt-4">
				<div class="flex items-center justify-between gap-2">
					<div
						class="text-muted-foreground flex items-center gap-1.5 text-xs font-medium"
						data-glossary-ignore="true"
					>
						<EyeIcon class="h-3.5 w-3.5" />
						<span>命名预览</span>
					</div>
					{#if store.previewLoading}
						<span class="text-muted-foreground text-[11px]">更新中...</span>
					{/if}
				</div>

				{#if store.previewError}
					<div
						class="rounded-lg border border-red-500/40 bg-red-500/10 px-3 py-2 text-xs text-red-600 dark:text-red-300"
					>
						{store.previewError}
					</div>
				{:else if store.preview}
					{#if store.preview.warnings.length > 0}
						<div
							class="space-y-1 rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300"
						>
							{#each store.preview.warnings as warning (warning)}
								<p>{warning}</p>
							{/each}
						</div>
					{/if}

					<div class="bg-muted/20 divide-y overflow-hidden rounded-xl border">
						{#each store.preview.items as item (item.key)}
							{#each item.files as file (`${item.key}-${file.path}`)}
								<div
									class="grid grid-cols-1 gap-1 px-3.5 py-2 {item.active
										? ''
										: 'opacity-55'} {isMobile
										? ''
										: 'md:grid-cols-[10rem_minmax(0,1fr)] md:items-center md:gap-3'}"
								>
									<div class="flex min-w-0 items-center gap-1.5">
										<span class="truncate text-xs font-medium" data-glossary-ignore="true">
											{item.title}
										</span>
										{#if !item.active}
											<Badge variant="outline" class="h-4 shrink-0 px-1 text-[10px]">未生效</Badge>
										{/if}
									</div>
									<code
										class="text-muted-foreground block overflow-x-auto font-mono text-xs whitespace-nowrap"
										title={file.path}
									>
										{file.path}
									</code>
								</div>
							{/each}
						{/each}
					</div>
				{:else}
					<div class="text-muted-foreground rounded-lg border border-dashed px-3 py-2 text-xs">
						打开文件命名设置后会自动生成预览。
					</div>
				{/if}
			</section>

			<!-- 3. 媒体库 Season 结构 & NFO 元数据 -->
			<div class="grid grid-cols-1 gap-4 border-t pt-4 lg:grid-cols-2">
				<!-- 左卡：Season 目录结构 -->
				<section class="space-y-2.5">
					<div
						class="text-muted-foreground flex items-center gap-1.5 text-xs font-medium"
						data-glossary-ignore="true"
					>
						<FolderTreeIcon class="h-3.5 w-3.5" />
						<span>媒体库 Season 目录结构</span>
					</div>
					<div class="bg-muted/20 divide-y overflow-hidden rounded-xl border">
						<label
							for="multi-page-season"
							class="hover:bg-muted/35 flex cursor-pointer items-center justify-between gap-3 px-3.5 py-2.5 transition-colors"
							title="启用后多 P 视频按「视频名/Season 01/分 P 文件」存放，便于 Emby/Jellyfin 识别为剧集"
							data-glossary-ignore="true"
						>
							<span class="text-xs font-medium" data-glossary-ignore="true">多 P 视频分季目录</span>
							<Switch id="multi-page-season" bind:checked={store.multiPageUseSeasonStructure} />
						</label>

						<label
							for="collection-season"
							class="hover:bg-muted/35 flex cursor-pointer items-center justify-between gap-3 px-3.5 py-2.5 transition-colors"
							title="启用后合集按「Season 01」子目录组织，与多 P 视频保持一致的媒体库结构"
							data-glossary-ignore="true"
						>
							<span class="text-xs font-medium" data-glossary-ignore="true">合集分季目录</span>
							<Switch id="collection-season" bind:checked={store.collectionUseSeasonStructure} />
						</label>

						<label
							for="bangumi-season"
							class="hover:bg-muted/35 flex cursor-pointer items-center justify-between gap-3 px-3.5 py-2.5 transition-colors"
							title="启用后多季番剧自动合并至统一系列根目录，下分 Season 01 / Season 02 存放"
							data-glossary-ignore="true"
						>
							<span class="text-xs font-medium" data-glossary-ignore="true">番剧统一分季目录</span>
							<Switch id="bangumi-season" bind:checked={store.bangumiUseSeasonStructure} />
						</label>
					</div>
				</section>

				<!-- 右卡：NFO 元数据 -->
				<section class="flex flex-col justify-between gap-3">
					<div class="space-y-2.5">
						<div
							class="text-muted-foreground flex items-center gap-1.5 text-xs font-medium"
							data-glossary-ignore="true"
						>
							<FileTextIcon class="h-3.5 w-3.5" />
							<span>NFO 元数据</span>
						</div>

						<div class="space-y-1">
							<Label
								for="nfo-time-type"
								class="text-muted-foreground text-xs"
								title="保存后会在后台更新已下载视频旁现有 NFO 的日期；收藏时间缺失时回退为发布时间"
								data-glossary-ignore="true"
							>
								NFO 时间来源
							</Label>
							<CustomSelect
								id="nfo-time-type"
								value={store.nfoTimeType}
								options={nfoTimeTypeOptions}
								onChange={(nextValue) => (store.nfoTimeType = String(nextValue ?? 'favtime'))}
								class="border-input bg-background ring-offset-background focus-visible:ring-ring flex h-9 w-full rounded-md border px-2.5 py-1.5 text-sm focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:outline-none"
							/>
						</div>
					</div>

					<label
						for="nfo-include-genre"
						class="bg-muted/20 hover:bg-muted/35 flex cursor-pointer items-center justify-between gap-3 rounded-xl border px-3.5 py-2.5 transition-colors"
						title="关闭后新生成的 NFO 不再写入 <genre> 标签（不影响已有 NFO 文件）"
						data-glossary-ignore="true"
					>
						<span class="text-xs font-medium" data-glossary-ignore="true">
							写入 &lt;genre&gt; 标签
						</span>
						<Switch id="nfo-include-genre" bind:checked={store.nfoIncludeGenre} />
					</label>
				</section>
			</div>
		</div>
	</form>
</ResponsiveSheet>
