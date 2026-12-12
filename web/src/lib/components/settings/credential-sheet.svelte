<script lang="ts">
	import { Badge } from '$lib/components/ui/badge';
	import { Button } from '$lib/components/ui/button';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import * as Tabs from '$lib/components/ui/tabs';
	import ResponsiveSheet from '$lib/components/responsive-sheet.svelte';
	import QrLogin from '$lib/components/qr-login.svelte';
	import BookOpenIcon from '@lucide/svelte/icons/book-open';
	import CheckIcon from '@lucide/svelte/icons/check';
	import CopyIcon from '@lucide/svelte/icons/copy';
	import KeyRoundIcon from '@lucide/svelte/icons/key-round';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import RotateCcwIcon from '@lucide/svelte/icons/rotate-ccw';
	import SaveIcon from '@lucide/svelte/icons/save';
	import { toast } from 'svelte-sonner';
	import type { CredentialSettingsStore } from '$lib/stores/settings/credential.svelte';

	interface Props {
		store: CredentialSettingsStore;
		open?: boolean;
		onOpenChange?: (open: boolean) => void;
		isMobile?: boolean;
		getProxiedImageUrl?: (url: string) => string;
	}

	let {
		store,
		open = false,
		onOpenChange = () => {},
		isMobile = false,
		getProxiedImageUrl = () => ''
	}: Props = $props();

	let activeTab = $state('qr');
	let showCookieHelp = $state(false);
	let uidOpen = $state(false);
	let uidCloseTimer: ReturnType<typeof setTimeout> | undefined;
	let copiedUid = $state(false);
	let copiedUidTimer: ReturnType<typeof setTimeout> | undefined;

	const requiredComplete = $derived(
		Boolean(store.sessdata && store.biliJct && store.buvid3 && store.dedeUserId)
	);

	function openUidPopover() {
		if (uidCloseTimer) clearTimeout(uidCloseTimer);
		uidOpen = true;
	}

	function scheduleCloseUidPopover() {
		if (uidCloseTimer) clearTimeout(uidCloseTimer);
		uidCloseTimer = setTimeout(() => {
			uidOpen = false;
		}, 160);
	}

	async function copyUid(uid: string | number) {
		try {
			await navigator.clipboard.writeText(String(uid));
			copiedUid = true;
			if (copiedUidTimer) clearTimeout(copiedUidTimer);
			copiedUidTimer = setTimeout(() => {
				copiedUid = false;
			}, 1800);
			toast.success('已复制 UID');
		} catch {
			toast.error('复制失败');
		}
	}
</script>

<!-- 账号凭证设置面板 -->
<ResponsiveSheet
	{open}
	{onOpenChange}
	title="B站凭证"
	titleTooltip="填写登录凭证，影响会员画质、互动内容和受限接口访问。"
	{isMobile}
>
	<div slot="header" class="flex flex-wrap items-center justify-between gap-2">
		<div class="text-foreground text-base font-semibold">B站凭证</div>
		<div class="flex items-center gap-2">
			{#if store.currentUser}
				<div
					class="relative"
					role="group"
					onmouseenter={openUidPopover}
					onmouseleave={scheduleCloseUidPopover}
					onfocusin={openUidPopover}
					onfocusout={scheduleCloseUidPopover}
				>
					<div
						class="bg-muted/30 hover:bg-muted/50 flex cursor-default items-center gap-2 rounded-lg border px-2.5 py-1 transition-colors"
					>
						<div class="bg-muted relative h-6 w-6 shrink-0 overflow-hidden rounded-full">
							{#if store.currentUser.avatar_url}
								<img
									src={getProxiedImageUrl(store.currentUser.avatar_url)}
									alt={store.currentUser.username}
									class="h-full w-full object-cover"
									loading="lazy"
								/>
							{:else}
								<div
									class="flex h-full w-full items-center justify-center text-[10px] font-semibold"
								>
									{store.currentUser.username.slice(0, 2).toUpperCase()}
								</div>
							{/if}
						</div>
						<span class="max-w-36 truncate text-xs font-medium">{store.currentUser.username}</span>
						<Badge variant="default" class="h-4.5 bg-green-600 px-1.5 text-[10px] text-white"
							>已登录</Badge
						>
					</div>

					{#if uidOpen}
						<div class="absolute top-full right-0 z-40 pt-1.5">
							<div
								class="bg-popover text-popover-foreground flex items-center gap-2 rounded-lg border px-2.5 py-1.5 text-xs whitespace-nowrap shadow-lg"
							>
								<span class="text-muted-foreground font-mono select-all"
									>UID {store.currentUser.user_id}</span
								>
								<button
									type="button"
									class="text-muted-foreground hover:bg-accent hover:text-foreground inline-flex h-5 w-5 cursor-pointer items-center justify-center rounded transition-colors"
									title="复制 UID"
									onclick={() => copyUid(store.currentUser!.user_id)}
								>
									{#if copiedUid}
										<CheckIcon class="h-3 w-3 text-green-500" />
									{:else}
										<CopyIcon class="h-3 w-3" />
									{/if}
								</button>
							</div>
						</div>
					{/if}
				</div>
			{/if}
			{#if activeTab === 'manual'}
				<Button
					type="button"
					size="icon"
					disabled={store.saving}
					title={store.saving ? '保存中...' : '保存凭证'}
					aria-label={store.saving ? '保存中...' : '保存凭证'}
					class="h-8 w-8 cursor-pointer"
					onclick={() => store.save()}
				>
					{#if store.saving}
						<LoaderCircleIcon class="h-4 w-4 animate-spin" />
					{:else}
						<SaveIcon class="h-4 w-4" />
					{/if}
				</Button>
			{/if}
		</div>
	</div>

	<div class="flex flex-col">
		<Tabs.Root bind:value={activeTab} class="flex flex-col">
			<div class="{isMobile ? 'px-4' : 'px-6'} pt-4">
				<Tabs.List class="grid w-full max-w-xs grid-cols-2">
					<Tabs.Trigger value="qr">扫码登录</Tabs.Trigger>
					<Tabs.Trigger value="manual">手动输入</Tabs.Trigger>
				</Tabs.List>
			</div>

			<Tabs.Content value="manual">
				<form
					onsubmit={(e) => {
						e.preventDefault();
						store.save();
					}}
					class="flex flex-col"
				>
					<div class="space-y-4 {isMobile ? 'px-4 py-4' : 'px-6 py-4'}">
						<!-- 凭证表单卡片 -->
						<section class="bg-muted/20 space-y-3 rounded-xl border p-4">
							<div class="flex flex-wrap items-center justify-between gap-2">
								<div class="flex items-center gap-2">
									<KeyRoundIcon class="text-muted-foreground h-4 w-4" />
									<span class="text-sm font-medium" data-glossary-ignore="true">Cookie 凭证</span>
									<Badge
										variant={requiredComplete ? 'default' : 'secondary'}
										class="h-5 px-2 text-[11px] {requiredComplete ? 'bg-green-600 text-white' : ''}"
									>
										{requiredComplete ? '必填项完整' : '缺少必填项'}
									</Badge>
								</div>
								<Button
									type="button"
									size="icon"
									variant={showCookieHelp ? 'secondary' : 'outline'}
									class="h-7 w-7 cursor-pointer"
									title={showCookieHelp ? '收起获取步骤' : '获取方式'}
									aria-label={showCookieHelp ? '收起获取步骤' : '获取方式'}
									onclick={() => (showCookieHelp = !showCookieHelp)}
								>
									<BookOpenIcon class="h-3.5 w-3.5" />
								</Button>
							</div>

							{#if showCookieHelp}
								<div class="bg-card text-muted-foreground rounded-lg border p-3 text-xs">
									<ol class="list-inside list-decimal space-y-1">
										<li>在浏览器登录 B 站并按 F12 打开开发者工具，切换到 Network（网络）面板</li>
										<li>刷新页面，任选一个请求，在请求头 Cookie 中复制对应字段值</li>
										<li>
											<strong class="text-foreground">必填</strong
											>：SESSDATA、bili_jct、buvid3、DedeUserID；
											<strong class="text-foreground">可选</strong
											>：ac_time_value、buvid4、DedeUserID__ckMd5
										</li>
									</ol>
								</div>
							{/if}

							<div class="grid grid-cols-1 gap-3 md:grid-cols-2">
								<div class="space-y-1">
									<Label
										for="credential-sessdata"
										class="text-muted-foreground text-xs"
										data-glossary-ignore="true"
									>
										SESSDATA *
									</Label>
									<Input
										id="credential-sessdata"
										type="password"
										class="h-9 font-mono text-xs"
										bind:value={store.sessdata}
										placeholder="必填"
									/>
								</div>

								<div class="space-y-1">
									<Label
										for="credential-bili-jct"
										class="text-muted-foreground text-xs"
										data-glossary-ignore="true"
									>
										bili_jct *
									</Label>
									<Input
										id="credential-bili-jct"
										type="password"
										class="h-9 font-mono text-xs"
										bind:value={store.biliJct}
										placeholder="必填"
									/>
								</div>

								<div class="space-y-1">
									<Label
										for="credential-buvid3"
										class="text-muted-foreground text-xs"
										data-glossary-ignore="true"
									>
										buvid3 *
									</Label>
									<Input
										id="credential-buvid3"
										class="h-9 font-mono text-xs"
										bind:value={store.buvid3}
										placeholder="必填"
									/>
								</div>

								<div class="space-y-1">
									<Label
										for="credential-dedeuserid"
										class="text-muted-foreground text-xs"
										data-glossary-ignore="true"
									>
										DedeUserID *
									</Label>
									<Input
										id="credential-dedeuserid"
										class="h-9 font-mono text-xs"
										bind:value={store.dedeUserId}
										placeholder="必填"
									/>
								</div>

								<div class="space-y-1 md:col-span-2">
									<Label
										for="credential-ac-time-value"
										class="text-muted-foreground text-xs"
										title="用于 Cookie 自动续期，推荐扫码登录自动写入"
										data-glossary-ignore="true"
									>
										ac_time_value（可选，自动刷新用）
									</Label>
									<Input
										id="credential-ac-time-value"
										class="h-9 font-mono text-xs"
										bind:value={store.acTimeValue}
										placeholder="可选"
									/>
								</div>

								<div class="space-y-1">
									<Label
										for="credential-buvid4"
										class="text-muted-foreground text-xs"
										data-glossary-ignore="true"
									>
										buvid4（可选）
									</Label>
									<Input
										id="credential-buvid4"
										class="h-9 font-mono text-xs"
										bind:value={store.buvid4}
										placeholder="可选"
									/>
								</div>

								<div class="space-y-1">
									<Label
										for="credential-dedeuserid-ckmd5"
										class="text-muted-foreground text-xs"
										data-glossary-ignore="true"
									>
										DedeUserID__ckMd5（可选）
									</Label>
									<Input
										id="credential-dedeuserid-ckmd5"
										class="h-9 font-mono text-xs"
										bind:value={store.dedeUserIdCkMd5}
										placeholder="可选"
									/>
								</div>
							</div>
						</section>

						<!-- 自动刷新诊断 -->
						<section class="bg-muted/20 space-y-3 rounded-xl border p-4">
							<div class="flex flex-wrap items-center justify-between gap-2">
								<span class="text-sm font-medium" data-glossary-ignore="true">自动刷新诊断</span>
								<div class="flex items-center gap-1.5">
									<Button
										type="button"
										variant="outline"
										size="icon"
										class="h-7 w-7 cursor-pointer"
										title={store.refreshTesting ? '测试中...' : '测试刷新'}
										aria-label="测试刷新"
										onclick={() => store.testRefresh(false)}
										disabled={store.refreshTesting || store.refreshForceTesting}
									>
										<RefreshCwIcon
											class="h-3.5 w-3.5 {store.refreshTesting ? 'animate-spin' : ''}"
										/>
									</Button>
									<Button
										type="button"
										variant="outline"
										size="icon"
										class="h-7 w-7 cursor-pointer border-amber-500/50 text-amber-600 hover:bg-amber-500/10 dark:text-amber-300"
										title={store.refreshForceTesting ? '强刷中...' : '强制刷新'}
										aria-label="强制刷新"
										onclick={() => store.testRefresh(true)}
										disabled={store.refreshTesting || store.refreshForceTesting}
									>
										<RotateCcwIcon
											class="h-3.5 w-3.5 {store.refreshForceTesting ? 'animate-spin' : ''}"
										/>
									</Button>
								</div>
							</div>

							{#if store.testResult}
								<div class="bg-card space-y-2.5 rounded-lg border p-3 text-xs">
									<div class="flex flex-wrap items-center gap-2">
										<Badge
											variant={store.testResult.success ? 'default' : 'secondary'}
											class="h-5 px-2 text-[11px] {store.testResult.success
												? 'bg-green-600 text-white'
												: 'bg-amber-500/20 text-amber-700 dark:text-amber-300'}"
										>
											{store.testResult.success ? '通过' : '失败'}
										</Badge>
										<span class="font-medium">{store.testResult.message}</span>
									</div>

									<div class="text-muted-foreground grid grid-cols-2 gap-1.5 sm:grid-cols-4">
										<div>阶段：{store.testResult.stage}</div>
										<div>类型：{store.testResult.error_type ?? '无'}</div>
										<div>建议重试：{store.testResult.should_retry ? '是' : '否'}</div>
										<div>
											凭据：{store.testResult.credential_fields.has_credential
												? '已加载'
												: '未加载'}
										</div>
									</div>

									{#if store.testResult.diagnosis}
										<p class="text-muted-foreground">{store.testResult.diagnosis}</p>
									{/if}

									<div class="grid grid-cols-2 gap-1.5 font-mono text-[11px] sm:grid-cols-4">
										<div class="bg-muted/40 rounded border px-2 py-1">
											SESSDATA: {store.testResult.credential_fields.sessdata_len}
										</div>
										<div class="bg-muted/40 rounded border px-2 py-1">
											bili_jct: {store.testResult.credential_fields.bili_jct_len}
										</div>
										<div class="bg-muted/40 rounded border px-2 py-1">
											buvid3: {store.testResult.credential_fields.buvid3_len}
										</div>
										<div class="bg-muted/40 rounded border px-2 py-1">
											DedeUserID: {store.testResult.credential_fields.dedeuserid_len}
										</div>
										<div class="bg-muted/40 rounded border px-2 py-1">
											ac_time_value: {store.testResult.credential_fields.ac_time_value_len}
										</div>
										<div class="bg-muted/40 rounded border px-2 py-1">
											buvid4: {store.testResult.credential_fields.has_buvid4 ? '有' : '无'}
										</div>
										<div class="bg-muted/40 rounded border px-2 py-1 sm:col-span-2">
											DedeUserID__ckMd5: {store.testResult.credential_fields.has_dedeuserid_ckmd5
												? '有'
												: '无'}
										</div>
									</div>

									{#if store.testResult.details}
										<pre
											class="bg-muted/30 max-h-32 overflow-auto rounded border p-2 font-mono text-[11px] whitespace-pre-wrap">{store
												.testResult.details}</pre>
									{/if}
								</div>
							{/if}
						</section>
					</div>
				</form>
			</Tabs.Content>

			<Tabs.Content value="qr">
				<div class="flex flex-col {isMobile ? 'px-4 py-4' : 'px-6 py-6'}">
					<div class="mx-auto w-full max-w-md">
						<QrLogin
							onLoginSuccess={(userInfo) => store.handleQrLoginSuccess(userInfo)}
							onLoginError={(error) => store.handleQrLoginError(error)}
							onLogout={() => store.handleLogout()}
						/>
					</div>
				</div>
			</Tabs.Content>
		</Tabs.Root>
	</div>
</ResponsiveSheet>
