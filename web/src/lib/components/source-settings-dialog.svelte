<script lang="ts">
	import * as Dialog from '$lib/components/ui/dialog/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import { CustomSelect } from '$lib/components/ui/select';
	import { Switch } from '$lib/components/ui/switch/index.js';
	import type { VideoSource } from '$lib/types';
	import BatteryChargingIcon from '@lucide/svelte/icons/battery-charging';
	import FilterIcon from '@lucide/svelte/icons/filter';
	import FolderOpenIcon from '@lucide/svelte/icons/folder-open';
	import ListVideoIcon from '@lucide/svelte/icons/list-video';
	import SlidersHorizontalIcon from '@lucide/svelte/icons/sliders-horizontal';

	interface Props {
		open: boolean;
		sourceType: string;
		source: VideoSource | null;
		aiSubtitleLanguageOptions: { value: string; label: string }[];
		normalizeAiSubtitleLanguage: (value?: string | null) => string;
		retryingCharge: boolean;
		onToggleAudioOnly: () => void;
		onToggleAudioOnlyM4aOnly: () => void;
		onToggleDownloadCover: () => void;
		onToggleDownloadNfo: () => void;
		onToggleDownloadDanmaku: () => void;
		onToggleDownloadSubtitle: () => void;
		onToggleDownloadAiSubtitle: () => void;
		onChangeAiSubtitleLanguage: (language: string) => void;
		onToggleFlatFolder: () => void;
		onToggleDownloadChargeVideos: () => void;
		onToggleDynamicApi: () => void;
		onToggleScanDeleted: () => void;
		onToggleScanDeletedOnce: () => void;
		onOpenFilterOption: () => void;
		onOpenKeywordFilter: () => void;
		onOpenResetPath: () => void;
		onOpenSubmissionSelection: () => void;
		onRetryChargeVideos: () => void;
	}

	let {
		open = $bindable(false),
		sourceType,
		source,
		aiSubtitleLanguageOptions,
		normalizeAiSubtitleLanguage,
		retryingCharge,
		onToggleAudioOnly,
		onToggleAudioOnlyM4aOnly,
		onToggleDownloadCover,
		onToggleDownloadNfo,
		onToggleDownloadDanmaku,
		onToggleDownloadSubtitle,
		onToggleDownloadAiSubtitle,
		onChangeAiSubtitleLanguage,
		onToggleFlatFolder,
		onToggleDownloadChargeVideos,
		onToggleDynamicApi,
		onToggleScanDeleted,
		onToggleScanDeletedOnce,
		onOpenFilterOption,
		onOpenKeywordFilter,
		onOpenResetPath,
		onOpenSubmissionSelection,
		onRetryChargeVideos
	}: Props = $props();

	function openSubDialog(action: () => void) {
		open = false;
		action();
	}
</script>

<Dialog.Root bind:open>
	<Dialog.Content class="max-h-[85vh] overflow-y-auto sm:max-w-xl">
		{#if source}
			<Dialog.Header>
				<Dialog.Title>源设置 · {source.name}</Dialog.Title>
				<Dialog.Description class="truncate font-mono text-xs">{source.path}</Dialog.Description>
			</Dialog.Header>

			<div class="space-y-5 py-2">
				<!-- 1. 下载内容与格式 -->
				<section class="space-y-2.5">
					<h3 class="text-muted-foreground text-xs font-medium tracking-wide uppercase">
						下载内容与格式
					</h3>
					<div class="divide-y rounded-lg border">
						<div class="flex items-center justify-between gap-3 px-3 py-2.5">
							<div>
								<div class="text-sm font-medium">仅下载音频</div>
								<p class="text-muted-foreground text-xs">仅提取音频并保存为 M4A</p>
							</div>
							<Switch checked={source.audio_only ?? false} onCheckedChange={onToggleAudioOnly} />
						</div>

						{#if source.audio_only}
							<div class="flex items-center justify-between gap-3 px-3 py-2.5">
								<div>
									<div class="text-sm font-medium">仅保留 M4A</div>
									<p class="text-muted-foreground text-xs">
										不生成独立封面 / NFO / 弹幕 / 字幕，仅保留带封面的 M4A
									</p>
								</div>
								<Switch
									checked={source.audio_only_m4a_only ?? false}
									onCheckedChange={onToggleAudioOnlyM4aOnly}
								/>
							</div>
						{/if}

						<div class="flex items-center justify-between gap-3 px-3 py-2.5">
							<div>
								<div class="text-sm font-medium">下载本地封面</div>
								<p class="text-muted-foreground text-xs">生成 thumb / poster 封面图</p>
							</div>
							<Switch
								checked={source.download_cover !== false}
								onCheckedChange={onToggleDownloadCover}
							/>
						</div>

						<div class="flex items-center justify-between gap-3 px-3 py-2.5">
							<div>
								<div class="text-sm font-medium">生成 NFO 元数据</div>
								<p class="text-muted-foreground text-xs">生成 Emby / Jellyfin 媒体库 .nfo 文件</p>
							</div>
							<Switch
								checked={source.download_nfo !== false}
								onCheckedChange={onToggleDownloadNfo}
							/>
						</div>

						<div class="flex items-center justify-between gap-3 px-3 py-2.5">
							<div>
								<div class="text-sm font-medium">下载弹幕</div>
								<p class="text-muted-foreground text-xs">下载并生成 ASS 弹幕文件</p>
							</div>
							<Switch
								checked={source.download_danmaku !== false}
								onCheckedChange={onToggleDownloadDanmaku}
							/>
						</div>

						<div class="flex items-center justify-between gap-3 px-3 py-2.5">
							<div>
								<div class="text-sm font-medium">下载字幕</div>
								<p class="text-muted-foreground text-xs">下载 CC 字幕并生成 SRT 文件</p>
							</div>
							<Switch
								checked={source.download_subtitle !== false}
								onCheckedChange={onToggleDownloadSubtitle}
							/>
						</div>

						{#if source.download_subtitle !== false}
							<div class="flex items-center justify-between gap-3 px-3 py-2.5">
								<div>
									<div class="text-sm font-medium">下载 AI 字幕</div>
									<p class="text-muted-foreground text-xs">无人工字幕时拉取 B 站 AI 字幕</p>
								</div>
								<div class="flex items-center gap-2">
									<CustomSelect
										value={normalizeAiSubtitleLanguage(source.ai_subtitle_language)}
										options={aiSubtitleLanguageOptions}
										disabled={source.download_ai_subtitle === false}
										class="h-8 w-[88px] text-xs"
										size="sm"
										onChange={(nextValue) =>
											onChangeAiSubtitleLanguage(String(nextValue ?? 'zh-CN'))}
									/>
									<Switch
										checked={source.download_ai_subtitle !== false}
										onCheckedChange={onToggleDownloadAiSubtitle}
									/>
								</div>
							</div>
						{/if}

						<div class="flex items-center justify-between gap-3 px-3 py-2.5">
							<div>
								<div class="text-sm font-medium">平铺目录</div>
								<p class="text-muted-foreground text-xs">不为每个视频单独创建子文件夹</p>
							</div>
							<Switch checked={source.flat_folder ?? false} onCheckedChange={onToggleFlatFolder} />
						</div>

						<div class="flex items-center justify-between gap-3 px-3 py-2.5">
							<div>
								<div class="text-sm font-medium">下载充电视频</div>
								<p class="text-muted-foreground text-xs">关闭后跳过充电专属视频</p>
							</div>
							<Switch
								checked={source.download_charge_videos !== false}
								onCheckedChange={onToggleDownloadChargeVideos}
							/>
						</div>
					</div>
				</section>

				<!-- 2. 扫描策略 -->
				<section class="space-y-2.5">
					<h3 class="text-muted-foreground text-xs font-medium tracking-wide uppercase">
						扫描策略
					</h3>
					<div class="divide-y rounded-lg border">
						{#if sourceType === 'submission'}
							<div class="flex items-center justify-between gap-3 px-3 py-2.5">
								<div>
									<div class="text-sm font-medium">使用动态 API</div>
									<p class="text-muted-foreground text-xs">
										可拉取动态视频，但每次仅返回 12 条，会增加请求次数
									</p>
								</div>
								<Switch
									checked={source.use_dynamic_api ?? false}
									onCheckedChange={onToggleDynamicApi}
								/>
							</div>
						{/if}

						<div class="flex items-center justify-between gap-3 px-3 py-2.5">
							<div>
								<div class="text-sm font-medium">持续扫描已删除视频</div>
								<p class="text-muted-foreground text-xs">每次扫描时重新纳入曾被删除的记录</p>
							</div>
							<Switch
								checked={source.scan_deleted_videos ?? false}
								onCheckedChange={onToggleScanDeleted}
							/>
						</div>

						<div class="flex items-center justify-between gap-3 px-3 py-2.5">
							<div>
								<div class="text-sm font-medium">本轮扫描已删除一次</div>
								<p class="text-muted-foreground text-xs">仅下次扫描生效，完成后自动关闭</p>
							</div>
							<Switch
								checked={source.scan_deleted_videos_once ?? false}
								onCheckedChange={onToggleScanDeletedOnce}
							/>
						</div>
					</div>
				</section>

				<!-- 3. 更多配置 -->
				<section class="space-y-2.5">
					<h3 class="text-muted-foreground text-xs font-medium tracking-wide uppercase">
						高级操作
					</h3>
					<div class="flex flex-wrap gap-2">
						<Button variant="outline" size="sm" onclick={() => openSubDialog(onOpenFilterOption)}>
							<SlidersHorizontalIcon class="mr-1.5 h-3.5 w-3.5" />
							码率 / 流过滤
						</Button>
						<Button variant="outline" size="sm" onclick={() => openSubDialog(onOpenKeywordFilter)}>
							<FilterIcon class="mr-1.5 h-3.5 w-3.5" />
							关键词过滤
						</Button>
						<Button variant="outline" size="sm" onclick={() => openSubDialog(onOpenResetPath)}>
							<FolderOpenIcon class="mr-1.5 h-3.5 w-3.5" />
							重设路径
						</Button>
						{#if sourceType === 'submission'}
							<Button
								variant="outline"
								size="sm"
								onclick={() => openSubDialog(onOpenSubmissionSelection)}
							>
								<ListVideoIcon class="mr-1.5 h-3.5 w-3.5" />
								选择历史投稿
							</Button>
						{/if}
						{#if sourceType !== 'bangumi' && sourceType !== 'pugv'}
							<Button
								variant="outline"
								size="sm"
								disabled={retryingCharge}
								onclick={onRetryChargeVideos}
							>
								<BatteryChargingIcon class="mr-1.5 h-3.5 w-3.5" />
								{retryingCharge ? '重试中...' : '重试充电视频'}
							</Button>
						{/if}
					</div>
				</section>
			</div>

			<Dialog.Footer>
				<Button variant="outline" size="sm" onclick={() => (open = false)}>关闭</Button>
			</Dialog.Footer>
		{/if}
	</Dialog.Content>
</Dialog.Root>
