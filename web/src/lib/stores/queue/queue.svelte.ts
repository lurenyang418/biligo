import { toast } from 'svelte-sonner';
import api from '$lib/api';
import { runRequest } from '$lib/utils/request.js';
import { buildAuthenticatedStreamUrl } from '$lib/utils/live-stream';
import { createManagedEventSource } from '$lib/utils/live-event-source';
import type { QueueStatusResponse, QueueTaskCounts, QueueTaskEntry } from '$lib/types';

const EMPTY_COUNTS: QueueTaskCounts = {
	processing: 0,
	pending: 0,
	failed: 0,
	completed: 0,
	cancelled: 0
};

/**
 * 任务队列页的数据域：状态拉取、SSE 实时更新、手动刷新与取消任务。
 */
export class QueueStore {
	status = $state<QueueStatusResponse | null>(null);
	tasks = $state<QueueTaskEntry[]>([]);
	counts = $state<QueueTaskCounts>({ ...EMPTY_COUNTS });
	loading = $state(true);
	error = $state<string | null>(null);
	cancellingTaskIds = $state<Record<string, boolean>>({});

	#stream = createManagedEventSource();

	#apply(data: QueueStatusResponse): void {
		this.status = data;
		this.tasks = Array.isArray(data.tasks) ? data.tasks : [];
		this.counts = data.counts ?? { ...EMPTY_COUNTS };
	}

	async fetch(): Promise<void> {
		const response = await runRequest(() => api.getQueueStatus(), {
			context: '获取队列状态失败',
			onError: (err) => {
				this.error =
					err && typeof err === 'object' && 'message' in err
						? String(err.message)
						: '获取队列状态失败';
			}
		});
		if (!response) return;

		this.#apply(response.data);
		this.error = null;
	}

	buildStreamUrl(): string | null {
		return buildAuthenticatedStreamUrl('/api/queue/live');
	}

	async refresh(): Promise<void> {
		this.loading = true;
		await this.fetch();
		this.loading = false;
	}

	startStream(): void {
		this.#stream.start({
			url: this.buildStreamUrl(),
			handlers: {
				queue: (event) => {
					try {
						this.#apply(JSON.parse(event.data) as QueueStatusResponse);
						this.error = null;
						this.loading = false;
					} catch (err) {
						console.error('解析任务队列实时更新失败:', err);
					}
				}
			}
		});
	}

	stopStream(): void {
		this.#stream.stop();
	}

	isCancelling(taskId: string): boolean {
		return !!this.cancellingTaskIds[taskId];
	}

	async cancelTask(taskId: string): Promise<void> {
		if (!taskId || this.isCancelling(taskId)) return;

		this.cancellingTaskIds = { ...this.cancellingTaskIds, [taskId]: true };
		try {
			const response = await runRequest(() => api.cancelQueueTask(taskId), {
				context: '取消任务失败'
			});
			if (!response) return;

			toast.success('任务已取消', {
				description: response.data.message
			});
			await this.fetch();
		} finally {
			const rest = { ...this.cancellingTaskIds };
			delete rest[taskId];
			this.cancellingTaskIds = rest;
		}
	}
}
