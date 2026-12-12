<script lang="ts">
	import { onMount, onDestroy } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { Button } from '$lib/components/ui/button';
	import { Card, CardContent } from '$lib/components/ui/card';
	import { Skeleton } from '$lib/components/ui/skeleton';
	import { Badge } from '$lib/components/ui/badge';
	import CircleHelpIcon from '@lucide/svelte/icons/circle-help';
	import QRCode from 'qrcode';
	import api from '$lib/api';
	import type { UserInfo } from '$lib/types';

	export let onLoginSuccess: (userInfo: UserInfo) => void = () => {};
	export let onLoginError: (error: string) => void = () => {};
	export let onLogout: () => void = () => {};

	// 目前未使用onLogout，但保留以便将来扩展
	// eslint-disable-next-line @typescript-eslint/no-unused-expressions
	$: onLogout;

	let qrCodeDataUrl = '';
	let status: 'idle' | 'loading' | 'waiting' | 'scanned' | 'expired' | 'error' | 'success' = 'idle';
	let statusMessage = '';
	let sessionId = '';
	let pollInterval: number | null = null;
	let isGenerating = false;
	let autoRegenerate = false; // 默认不自动重新生成二维码

	let isPolling = false;

	async function generateQRCode() {
		if (isGenerating) {
			console.log('正在生成中，跳过重复请求');
			return;
		}

		try {
			isGenerating = true;
			status = 'loading';
			statusMessage = '正在生成二维码...';

			const { data } = await api.generateLoginQR();
			sessionId = data.session_id;

			// 使用qrcode库生成二维码
			try {
				qrCodeDataUrl = await QRCode.toDataURL(data.qr_url, {
					width: 256,
					margin: 2,
					color: {
						dark: '#000000',
						light: '#FFFFFF'
					}
				});
				console.log('二维码生成成功');
			} catch (err) {
				console.error('生成二维码图片失败:', err);
				throw new Error('生成二维码图片失败');
			}

			status = 'waiting';
			statusMessage = '请使用哔哩哔哩手机客户端扫描二维码';

			// 开始轮询状态
			startPolling();
		} catch (error: unknown) {
			console.error('生成二维码异常:', error);
			status = 'error';
			const errorMessage = error instanceof Error ? error.message : '生成二维码失败';
			statusMessage = `生成二维码失败: ${errorMessage}`;
			toast.error(errorMessage);
			onLoginError(errorMessage);
		} finally {
			isGenerating = false;
		}
	}

	function startPolling() {
		stopPolling();
		pollInterval = window.setInterval(async () => {
			if (isPolling || !sessionId) return;
			const requestedSession = sessionId;
			isPolling = true;
			try {
				const { data } = await api.pollLoginQR(requestedSession);
				if (sessionId !== requestedSession) return;

				switch (data.status) {
					case 'pending':
						status = 'waiting';
						statusMessage = '等待扫码...';
						break;

					case 'scanned':
						status = 'scanned';
						statusMessage = '扫码成功，请在手机上确认登录';
						break;

					case 'confirmed':
						status = 'success';
						statusMessage = '登录成功！';
						stopPolling();
						toast.success('登录成功！');
						if (data.user_info) {
							onLoginSuccess(data.user_info);
						} else {
							console.error('登录成功但缺少用户信息');
							onLoginError('登录成功但缺少用户信息');
						}
						// 只在明确需要自动重新生成的场景下才重置
						// 初始设置和普通登录场景都不需要自动重新生成
						if (autoRegenerate) {
							setTimeout(() => {
								if (status === 'success') {
									resetQRCode();
								}
							}, 3000);
						}
						break;

					case 'expired':
						status = 'expired';
						statusMessage = '二维码已过期，请重新生成';
						stopPolling();
						break;

					default:
						status = 'error';
						statusMessage = data.message || '未知错误';
						stopPolling();
						onLoginError(data.message);
				}
			} catch (error: unknown) {
				console.error('轮询失败:', error);
				// 轮询失败不停止，继续尝试
			} finally {
				isPolling = false;
			}
		}, 3000); // 每3秒轮询一次
	}

	function stopPolling() {
		if (pollInterval) {
			clearInterval(pollInterval);
			pollInterval = null;
		}
	}

	async function resetQRCode() {
		stopPolling();
		qrCodeDataUrl = '';
		sessionId = '';
		status = 'idle';
		statusMessage = '';

		// 重新生成二维码
		generateQRCode();
	}

	// 新增：切换账号函数，这个才需要清除凭证
	async function switchAccount() {
		stopPolling();
		qrCodeDataUrl = '';
		sessionId = '';
		status = 'idle';
		statusMessage = '';

		// 清除现有凭证
		try {
			await api.clearCredential();
		} catch (error) {
			console.error('清除凭证时出错:', error);
		}

		// 重新生成二维码
		generateQRCode();
	}

	onMount(async () => {
		// 所有页面都默认不自动重新生成二维码
		// 只在idle状态下自动生成初始二维码
		if (status === 'idle') {
			// 在设置页面，让用户手动点击生成
			if (typeof window !== 'undefined' && window.location.pathname === '/settings') {
				// 设置页面不自动生成，让用户手动触发
				return;
			}
			// 其他页面（如初始设置）自动生成初始二维码
			generateQRCode();
		}
	});

	onDestroy(() => {
		stopPolling();
	});
</script>

<Card class="relative mx-auto w-full max-w-sm">
	<!-- 右上角使用帮助悬浮提示 -->
	<div class="group absolute top-2.5 right-2.5 z-20">
		<button
			type="button"
			class="text-muted-foreground hover:bg-accent hover:text-foreground inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-md transition-colors"
			aria-label="使用帮助"
		>
			<CircleHelpIcon class="h-4 w-4" />
		</button>
		<div
			class="pointer-events-none absolute top-full right-0 z-30 w-56 pt-1.5 opacity-0 transition-opacity duration-150 group-focus-within:pointer-events-auto group-focus-within:opacity-100 group-hover:pointer-events-auto group-hover:opacity-100"
		>
			<div
				class="bg-popover text-popover-foreground rounded-lg border p-3 text-xs leading-relaxed shadow-md"
			>
				<div class="mb-1.5 font-medium">扫码步骤</div>
				<ol class="text-muted-foreground list-inside list-decimal space-y-1">
					<li>打开手机哔哩哔哩客户端</li>
					<li>进入右下角「我的」</li>
					<li>点击右上角扫一扫图标</li>
					<li>扫描二维码并确认登录</li>
				</ol>
			</div>
		</div>
	</div>

	<CardContent class="flex flex-col items-center space-y-3 px-6 py-6">
		{#if status === 'idle' && !autoRegenerate}
			<div class="flex flex-col items-center justify-center space-y-3 py-2">
				<p class="text-muted-foreground text-center text-xs">使用哔哩哔哩 App 扫码快速登录</p>
				<Button onclick={generateQRCode} variant="default" size="sm" class="cursor-pointer">
					生成二维码
				</Button>
			</div>
		{:else if status === 'loading'}
			<div class="flex h-48 w-48 items-center justify-center">
				<Skeleton class="h-full w-full" />
			</div>
			<p class="text-muted-foreground text-xs">{statusMessage}</p>
		{:else if status === 'error'}
			<div class="flex flex-col items-center justify-center space-y-3 py-2">
				<p class="text-center text-xs text-red-500">{statusMessage}</p>
				<Button onclick={resetQRCode} variant="default" size="sm" class="cursor-pointer">
					重新生成
				</Button>
			</div>
		{:else if status === 'expired'}
			<div class="flex flex-col items-center justify-center space-y-3 py-2">
				<p class="text-center text-xs text-amber-500">{statusMessage}</p>
				<Button onclick={resetQRCode} variant="default" size="sm" class="cursor-pointer">
					重新生成
				</Button>
			</div>
		{:else if status === 'success'}
			<div class="flex flex-col items-center justify-center space-y-3 py-2">
				<p class="text-center text-sm font-medium text-green-500">✓ {statusMessage}</p>
				{#if !autoRegenerate}
					<Button onclick={switchAccount} variant="default" size="sm" class="cursor-pointer">
						切换账号
					</Button>
				{/if}
			</div>
		{:else if qrCodeDataUrl}
			<div class="relative">
				<img
					src={qrCodeDataUrl}
					alt="登录二维码"
					class="h-48 w-48 rounded border {status === 'scanned' ? 'opacity-75' : ''}"
				/>

				{#if status === 'scanned'}
					<div
						class="absolute inset-0 flex flex-col items-center justify-center rounded bg-white/90"
					>
						<div class="mb-1 text-3xl text-green-500">✓</div>
						<p class="text-sm font-medium text-green-600">已扫描</p>
					</div>
				{/if}
			</div>

			<div class="flex items-center space-x-2">
				{#if status === 'waiting'}
					<Badge variant="secondary" class="animate-pulse text-xs">等待扫码</Badge>
				{:else if status === 'scanned'}
					<Badge variant="default" class="bg-green-500 text-xs">已扫描</Badge>
				{/if}

				<span class="text-muted-foreground text-xs">{statusMessage}</span>
			</div>
		{/if}
	</CardContent>
</Card>
