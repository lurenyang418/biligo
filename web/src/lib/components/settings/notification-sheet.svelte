<script lang="ts">
	import { Badge } from '$lib/components/ui/badge';
	import { Button } from '$lib/components/ui/button';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import { CustomSelect } from '$lib/components/ui/select';
	import { Switch } from '$lib/components/ui/switch';
	import { Textarea } from '$lib/components/ui/textarea';
	import ResponsiveSheet from '$lib/components/responsive-sheet.svelte';
	import BellIcon from '@lucide/svelte/icons/bell';
	import BookOpenIcon from '@lucide/svelte/icons/book-open';
	import SendIcon from '@lucide/svelte/icons/send';
	import type {
		NotificationChannel,
		NotificationSettingsStore,
		WebhookFormat
	} from '$lib/stores/settings/notification.svelte';

	interface Props {
		store: NotificationSettingsStore;
		open?: boolean;
		onOpenChange?: (open: boolean) => void;
		isMobile?: boolean;
	}

	let { store, open = false, onOpenChange = () => {}, isMobile = false }: Props = $props();

	let showGuide = $state(false);

	const channelOptions = [
		{ value: 'none', label: '无（关闭渠道）' },
		{ value: 'telegram', label: 'Telegram' },
		{ value: 'webhook', label: 'Webhook' }
	];

	const webhookFormatOptions = [
		{ value: 'auto', label: '自动识别（推荐）' },
		{ value: 'generic', label: '通用 JSON' },
		{ value: 'opensend', label: 'openSend' },
		{ value: 'custom', label: '自定义请求' },
		{ value: 'synology_chat', label: 'Synology Chat（群晖）' }
	];
</script>

<!-- 推送通知设置抽屉 / 内联面板 -->
<ResponsiveSheet
	{open}
	{onOpenChange}
	title="推送通知设置"
	description="配置扫描完成后的 Telegram 或 Webhook 推送"
	titleTooltip="配置扫描完成后的推送渠道、测试发送和通知内容。"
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
			<!-- 1. 总开关与渠道选择 -->
			<section class="bg-muted/20 space-y-3.5 rounded-xl border p-4">
				<div class="flex flex-wrap items-center justify-between gap-2">
					<div class="flex items-center gap-2">
						<BellIcon class="text-muted-foreground h-4 w-4" />
						<span class="text-sm font-medium" data-glossary-ignore="true">推送渠道</span>
						{#if store.status}
							{#if store.activeChannel !== 'none'}
								<Badge variant="default" class="h-5 bg-green-600 px-2 text-[11px] text-white">
									已配置 · {store.activeChannel === 'telegram' ? 'Telegram' : 'Webhook'}
								</Badge>
							{:else}
								<Badge variant="secondary" class="h-5 px-2 text-[11px]">未配置</Badge>
							{/if}
						{/if}
					</div>
					<div class="flex items-center gap-3">
						<Button
							type="button"
							size="sm"
							variant={showGuide ? 'secondary' : 'outline'}
							class="h-7 cursor-pointer px-2.5 text-xs"
							onclick={() => (showGuide = !showGuide)}
						>
							<BookOpenIcon class="mr-1.5 h-3.5 w-3.5" />
							{showGuide ? '收起说明' : '配置说明'}
						</Button>
						<label
							for="notification-enabled"
							class="flex cursor-pointer items-center gap-2 text-xs"
							title="当扫描完成且有新增视频时发送推送通知"
							data-glossary-ignore="true"
						>
							<span class="text-muted-foreground" data-glossary-ignore="true">启用推送</span>
							<Switch id="notification-enabled" bind:checked={store.enabled} />
						</label>
					</div>
				</div>

				<div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
					<div class="space-y-1">
						<Label
							for="notification-channel"
							class="text-muted-foreground text-xs"
							data-glossary-ignore="true"
						>
							通知渠道
						</Label>
						<CustomSelect
							id="notification-channel"
							value={store.activeChannel}
							options={channelOptions}
							onChange={(nextValue) =>
								(store.activeChannel = String(nextValue ?? 'none') as NotificationChannel)}
							class="border-input bg-background ring-offset-background focus-visible:ring-ring flex h-9 w-full rounded-md border px-2.5 py-1.5 text-sm focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:outline-none"
						/>
					</div>

					<div
						class="space-y-1 transition-opacity {store.activeChannel === 'none'
							? 'opacity-50'
							: ''}"
					>
						<Label
							for="min-videos"
							class="text-muted-foreground text-xs"
							title="仅当本次扫描新增视频数量达到该阈值时才触发推送"
							data-glossary-ignore="true"
						>
							最小新增视频数阈值
						</Label>
						<Input
							id="min-videos"
							type="number"
							class="h-9 tabular-nums"
							bind:value={store.minVideos}
							disabled={store.activeChannel === 'none'}
							min="1"
							max="100"
							placeholder="1"
						/>
					</div>
				</div>
			</section>

			<!-- 可折叠的配置说明与推送示例 -->
			{#if showGuide}
				<section
					class="bg-muted/25 grid grid-cols-1 gap-3 rounded-xl border p-3.5 text-xs md:grid-cols-2"
				>
					<div class="space-y-2">
						<div class="text-foreground font-medium" data-glossary-ignore="true">Telegram 配置</div>
						<ol class="text-muted-foreground list-inside list-decimal space-y-1">
							<li>
								通过 <a
									href="https://t.me/BotFather"
									target="_blank"
									class="text-primary hover:underline">@BotFather</a
								> 创建机器人并获取 Bot Token
							</li>
							<li>将机器人拉入群组/频道或先私聊触发对话</li>
							<li>填入 Chat ID（群组/频道通常以 -100 开头）</li>
							<li>如需代理可自定义 API 地址，保存前即可直接点「测试推送」</li>
						</ol>
						<div class="text-foreground pt-1 font-medium" data-glossary-ignore="true">
							Webhook 配置
						</div>
						<ol class="text-muted-foreground list-inside list-decimal space-y-1">
							<li>填入可接收 HTTP POST 的 Webhook URL</li>
							<li>需要鉴权时填写 Bearer Token 或自定义 JSON Headers</li>
							<li>支持自动识别、openSend、Synology Chat 及自定义 Body 模板</li>
						</ol>
					</div>
					<div class="space-y-1.5">
						<div class="text-foreground font-medium" data-glossary-ignore="true">推送内容示例</div>
						<pre
							class="bg-card text-muted-foreground overflow-x-auto rounded-lg border p-2.5 font-mono text-[11px] leading-relaxed">{`标题：扫描完成

扫描摘要
- 扫描视频源: 5 个
- 新增视频: 12 个
- 扫描耗时: 3.5 分钟

新增视频详情
收藏夹 - 我的收藏 (3 个新视频)
- 视频标题 1 (BV1xx...)
- 视频标题 2 (BV1yy...)`}</pre>
					</div>
				</section>
			{/if}

			<!-- 2. Telegram 配置 -->
			{#if store.activeChannel === 'telegram'}
				<section class="bg-muted/20 space-y-3 rounded-xl border p-4">
					<h3 class="text-sm font-medium" data-glossary-ignore="true">Telegram 参数</h3>
					<div class="grid grid-cols-1 gap-3 md:grid-cols-2">
						<div class="space-y-1">
							<Label
								for="telegram-bot-token"
								class="text-muted-foreground text-xs"
								title="通过 @BotFather 创建机器人后获取"
								data-glossary-ignore="true"
							>
								Bot Token
							</Label>
							<Input
								id="telegram-bot-token"
								type="password"
								class="h-9"
								bind:value={store.telegramBotToken}
								placeholder={store.status?.configured
									? '已配置（留空保持不变）'
									: '请输入 Bot Token'}
							/>
						</div>

						<div class="space-y-1">
							<Label
								for="telegram-chat-id"
								class="text-muted-foreground text-xs"
								title="私聊、群组或频道的 Chat ID；群组/频道通常以 -100 开头"
								data-glossary-ignore="true"
							>
								Chat ID
							</Label>
							<Input
								id="telegram-chat-id"
								type="text"
								class="h-9 font-mono text-xs"
								bind:value={store.telegramChatId}
								placeholder="123456789 或 -1001234567890"
							/>
						</div>

						<div class="space-y-1 md:col-span-2">
							<Label
								for="telegram-api-base"
								class="text-muted-foreground text-xs"
								title="默认 https://api.telegram.org；使用反代或自建 Bot API 时可填写"
								data-glossary-ignore="true"
							>
								自定义 API 地址（可选）
							</Label>
							<Input
								id="telegram-api-base"
								type="text"
								class="h-9 font-mono text-xs"
								bind:value={store.telegramApiBase}
								placeholder="https://api.telegram.org"
							/>
						</div>
					</div>
				</section>
			{/if}

			<!-- 2. Webhook 配置 -->
			{#if store.activeChannel === 'webhook'}
				<section class="bg-muted/20 space-y-3 rounded-xl border p-4">
					<h3 class="text-sm font-medium" data-glossary-ignore="true">Webhook 参数</h3>
					<div class="grid grid-cols-1 gap-3 md:grid-cols-2">
						<div class="space-y-1">
							<Label
								for="generic-webhook-format"
								class="text-muted-foreground text-xs"
								title="自动识别、openSend 与 Synology Chat 为预设模板；自定义请求可发送任意 POST Body"
								data-glossary-ignore="true"
							>
								请求格式
							</Label>
							<CustomSelect
								id="generic-webhook-format"
								value={store.webhookFormat}
								options={webhookFormatOptions}
								onChange={(nextValue) =>
									(store.webhookFormat = String(nextValue ?? 'auto') as WebhookFormat)}
								class="bg-background border-input ring-offset-background focus-visible:ring-ring flex h-9 w-full rounded-md border px-2.5 py-1.5 text-sm focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:outline-none"
							/>
						</div>

						<div class="space-y-1">
							<Label
								for="generic-webhook-token"
								class="text-muted-foreground text-xs"
								title="留空不附带认证头；openSend 模式下同时作为 apikey 发送"
								data-glossary-ignore="true"
							>
								Bearer Token（可选）
							</Label>
							<Input
								id="generic-webhook-token"
								type="password"
								class="h-9"
								bind:value={store.webhookBearerToken}
								placeholder="留空则不附带 Authorization 头"
							/>
						</div>

						<div class="space-y-1 md:col-span-2">
							<Label
								for="generic-webhook-url"
								class="text-muted-foreground text-xs"
								data-glossary-ignore="true"
							>
								Webhook URL
							</Label>
							<Input
								id="generic-webhook-url"
								type="password"
								class="h-9 font-mono text-xs"
								bind:value={store.webhookUrl}
								placeholder="https://example.com/notify/webhook"
							/>
						</div>

						<div class="space-y-1 md:col-span-2">
							<Label
								for="generic-webhook-custom-headers"
								class="text-muted-foreground text-xs"
								title="JSON 对象格式，键值均为字符串；同名头会覆盖自动附带的 Bearer Token"
								data-glossary-ignore="true"
							>
								自定义 Headers（可选 JSON）
							</Label>
							<Textarea
								id="generic-webhook-custom-headers"
								bind:value={store.webhookCustomHeaders}
								rows={3}
								placeholder={`{"Authorization": "Bearer your-token"}`}
								class="font-mono text-xs"
							/>
						</div>

						{#if store.webhookFormat === 'custom'}
							<div class="space-y-1.5 md:col-span-2">
								<div class="flex items-center justify-between gap-2">
									<Label
										for="generic-webhook-custom-body"
										class="text-muted-foreground text-xs"
										title={'支持占位符：{{source}}、{{title}}、{{content}}、{{channel}}、{{event}}、{{sent_at}}，以及 *_json / *_urlencoded 后缀'}
										data-glossary-ignore="true"
									>
										自定义 POST Body
									</Label>
									<div class="flex gap-1.5">
										<Button
											type="button"
											variant="outline"
											size="sm"
											class="h-7 cursor-pointer px-2 text-xs"
											onclick={() => {
												store.webhookCustomBody = store.defaultWebhookCustomBody;
											}}
										>
											JSON 模板
										</Button>
										<Button
											type="button"
											variant="outline"
											size="sm"
											class="h-7 cursor-pointer px-2 text-xs"
											onclick={() => {
												store.webhookCustomBody = store.defaultWebhookFormBody;
												store.webhookCustomHeaders =
													'{"Content-Type":"application/x-www-form-urlencoded"}';
											}}
										>
											表单模板
										</Button>
									</div>
								</div>
								<Textarea
									id="generic-webhook-custom-body"
									bind:value={store.webhookCustomBody}
									rows={7}
									placeholder={store.defaultWebhookCustomBody}
									class="font-mono text-xs"
								/>
							</div>
						{/if}

						{#if store.webhookFormat === 'synology_chat'}
							<div class="space-y-1.5 md:col-span-2">
								<div class="flex items-center justify-between gap-2">
									<Label
										for="synology-chat-template"
										class="text-muted-foreground text-xs"
										title={'纯文本模板，支持群晖表情短码及 {{title}}、{{content}}、{{source}}、{{channel}}、{{event}}、{{sent_at}}'}
										data-glossary-ignore="true"
									>
										群晖 Chat 消息模板
									</Label>
									<Button
										type="button"
										variant="outline"
										size="sm"
										class="h-7 cursor-pointer px-2 text-xs"
										onclick={() => {
											store.webhookSynologyChatTemplate = store.defaultSynologyChatTemplate;
										}}
									>
										填入默认模板
									</Button>
								</div>
								<Textarea
									id="synology-chat-template"
									bind:value={store.webhookSynologyChatTemplate}
									rows={5}
									placeholder={store.defaultSynologyChatTemplate}
									class="font-mono text-xs"
								/>
							</div>
						{/if}
					</div>
				</section>
			{/if}
		</div>

		<div
			class="bg-muted/20 flex flex-wrap items-center justify-end gap-2 border-t {isMobile
				? 'px-4 py-3'
				: 'px-6 py-3.5'}"
		>
			{#if store.activeChannel !== 'none'}
				<Button
					type="button"
					variant="outline"
					onclick={() => store.test()}
					class="cursor-pointer {isMobile ? 'w-full' : ''}"
					title="使用当前表单内容发送一条测试消息（未保存也可测试）"
				>
					<SendIcon class="mr-1.5 h-3.5 w-3.5" />
					测试推送
				</Button>
			{/if}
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
