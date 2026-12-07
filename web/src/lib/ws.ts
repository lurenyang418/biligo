import { toast } from 'svelte-sonner';
import type { DownloadProgressItem, SysInfo, TaskStatus } from './types';

// 支持的事件类型
export enum EventType {
	Tasks = 'tasks',
	SysInfo = 'sysInfo',
	Downloads = 'downloads'
}

// 服务器事件响应格式
interface ServerEvent {
	tasks?: TaskStatus;
	sysInfo?: SysInfo;
	downloads?: DownloadProgressItem[];
}

// 客户端事件请求格式
type ClientEvent = { subscribe: EventType } | { unsubscribe: EventType };

// 回调函数类型定义
type TasksCallback = (data: TaskStatus) => void;
type SysInfoCallback = (data: SysInfo) => void;
type DownloadsCallback = (data: DownloadProgressItem[]) => void;
type ErrorCallback = (error: Event) => void;

export class WebSocketManager {
	private static instance: WebSocketManager;
	private socket: WebSocket | null = null;
	private connected = false;
	private connecting = false;
	private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
	private reconnectAttempts = 0;
	private maxReconnectAttempts = 5;
	private baseReconnectDelay = 1000;

	private tasksSubscribers: Set<TasksCallback> = new Set();
	private sysInfoSubscribers: Set<SysInfoCallback> = new Set();
	private downloadsSubscribers: Set<DownloadsCallback> = new Set();
	private errorSubscribers: Set<ErrorCallback> = new Set();

	private subscribedEvents: Set<EventType> = new Set();
	private connectionPromise: Promise<void> | null = null;

	private constructor() {}

	public static getInstance(): WebSocketManager {
		if (!WebSocketManager.instance) {
			WebSocketManager.instance = new WebSocketManager();
		}
		return WebSocketManager.instance;
	}

	// 连接 WebSocket
	public connect(): Promise<void> {
		if (this.connected) return Promise.resolve();
		if (this.connectionPromise) return this.connectionPromise;
		const token = localStorage.getItem('auth_token');
		if (!token) return Promise.reject(new Error('缺少认证令牌'));

		const encodedToken = btoa(String.fromCharCode(...new TextEncoder().encode(token)))
			.replace(/\+/g, '-')
			.replace(/\//g, '_')
			.replace(/=+$/, '');

		const protocol = window.location.protocol === 'https:' ? 'wss://' : 'ws://';
		let socket: WebSocket;
		try {
			socket = new WebSocket(`${protocol}${window.location.host}/api/ws`, encodedToken);
		} catch (error) {
			return Promise.reject(error);
		}
		this.socket = socket;
		this.connectionPromise = new Promise((resolve, reject) => {
			this.connecting = true;

			socket.onopen = () => {
				this.connected = true;
				this.connecting = false;
				this.reconnectAttempts = 0;
				this.connectionPromise = null;
				void this.resubscribeEvents();
				resolve();
			};

			socket.onmessage = this.handleMessage.bind(this);

			socket.onclose = () => {
				this.socket = null;
				this.connected = false;
				this.connecting = false;
				this.connectionPromise = null;
				reject(new Error('WebSocket 已断开'));
				this.scheduleReconnect();
			};

			socket.onerror = (error) => {
				console.error('WebSocket error:', error);
				reject(error);
				toast.error('WebSocket 连接发生错误，请检查网络或稍后重试');
			};
		});

		return this.connectionPromise;
	}

	private handleMessage(event: MessageEvent): void {
		try {
			const data = JSON.parse(event.data) as ServerEvent;

			if (data.tasks !== undefined) {
				this.notifyTasksSubscribers(data.tasks);
			} else if (data.sysInfo !== undefined) {
				this.notifySysInfoSubscribers(data.sysInfo);
			} else if (data.downloads !== undefined) {
				this.notifyDownloadsSubscribers(data.downloads);
			}
		} catch (error) {
			console.error('Failed to parse WebSocket message:', error, event.data);
			toast.error('解析 WebSocket 消息失败', {
				description: `消息内容: ${event.data}
错误信息: ${error instanceof Error ? error.message : String(error)}`
			});
		}
	}

	private async sendMessage(message: ClientEvent): Promise<void> {
		if (!this.connected) {
			await this.connect();
		}

		try {
			this.socket!.send(JSON.stringify(message));
		} catch (error) {
			console.error('Failed to send message:', error);
			toast.error('发送 WebSocket 消息失败', {
				description: `消息内容: ${JSON.stringify(message)}
错误信息: ${error instanceof Error ? error.message : String(error)}`
			});
		}
	}

	private async subscribe(eventType: EventType): Promise<void> {
		if (this.subscribedEvents.has(eventType)) return;
		this.subscribedEvents.add(eventType);
		if (this.connected) {
			await this.sendMessage({ subscribe: eventType });
		} else if (localStorage.getItem('auth_token')) {
			await this.connect().catch(() => {});
		}
	}

	// 取消订阅事件
	private async unsubscribe(eventType: EventType): Promise<void> {
		if (!this.subscribedEvents.delete(eventType)) return;
		if (this.connected) await this.sendMessage({ unsubscribe: eventType });
		if (this.subscribedEvents.size === 0) this.socket?.close();
	}

	private async resubscribeEvents(): Promise<void> {
		await Promise.all(
			Array.from(this.subscribedEvents).map(async (eventType) => {
				await this.sendMessage({ subscribe: eventType });
			})
		);
	}

	private scheduleReconnect(): void {
		if (this.reconnectTimer !== null) {
			clearTimeout(this.reconnectTimer);
		}

		if (this.subscribedEvents.size === 0 || !localStorage.getItem('auth_token')) return;
		if (this.reconnectAttempts >= this.maxReconnectAttempts) {
			console.log('Max reconnect attempts reached');
			return;
		}

		const delay = this.baseReconnectDelay * Math.pow(2, this.reconnectAttempts);
		console.log(`Scheduling reconnect in ${delay}ms`);

		this.reconnectTimer = setTimeout(() => {
			this.reconnectTimer = null;
			if (this.subscribedEvents.size === 0 || this.connected || this.connecting) return;
			this.reconnectAttempts++;
			void this.connect().catch(() => {});
		}, delay);
	}

	// 订阅任务状态
	public subscribeToTasks(callback: TasksCallback): () => void {
		this.tasksSubscribers.add(callback);

		if (this.tasksSubscribers.size === 1) {
			this.subscribe(EventType.Tasks);
		}

		return () => {
			this.tasksSubscribers.delete(callback);
			if (this.tasksSubscribers.size === 0) {
				this.unsubscribe(EventType.Tasks);
			}
		};
	}

	public subscribeToSysInfo(callback: SysInfoCallback): () => void {
		this.sysInfoSubscribers.add(callback);

		if (this.sysInfoSubscribers.size === 1) {
			this.subscribe(EventType.SysInfo);
		}

		return () => {
			this.sysInfoSubscribers.delete(callback);
			if (this.sysInfoSubscribers.size === 0) {
				this.unsubscribe(EventType.SysInfo);
			}
		};
	}

	public subscribeToDownloads(callback: DownloadsCallback): () => void {
		this.downloadsSubscribers.add(callback);

		if (this.downloadsSubscribers.size === 1) {
			this.subscribe(EventType.Downloads);
		}

		return () => {
			this.downloadsSubscribers.delete(callback);
			if (this.downloadsSubscribers.size === 0) {
				this.unsubscribe(EventType.Downloads);
			}
		};
	}

	private notifyTasksSubscribers(data: TaskStatus): void {
		this.tasksSubscribers.forEach((callback) => {
			try {
				callback(data);
			} catch (error) {
				console.error('Error in tasks subscriber callback:', error);
			}
		});
	}

	private notifySysInfoSubscribers(data: SysInfo): void {
		this.sysInfoSubscribers.forEach((callback) => {
			try {
				callback(data);
			} catch (error) {
				console.error('Error in sysInfo subscriber callback:', error);
			}
		});
	}

	private notifyDownloadsSubscribers(data: DownloadProgressItem[]): void {
		this.downloadsSubscribers.forEach((callback) => {
			try {
				callback(data);
			} catch (error) {
				console.error('Error in downloads subscriber callback:', error);
			}
		});
	}

	public disconnect(): void {
		if (this.socket) {
			this.socket.close();
			this.socket = null;
		}

		if (this.reconnectTimer !== null) {
			clearTimeout(this.reconnectTimer);
			this.reconnectTimer = null;
		}

		this.connected = false;
		this.connecting = false;
		this.connectionPromise = null;
		this.subscribedEvents.clear();
	}
}

export const wsManager = WebSocketManager.getInstance();
