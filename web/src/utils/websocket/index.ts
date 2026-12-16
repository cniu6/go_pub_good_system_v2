import { watch } from 'vue';
import { SocketEnum } from '@/enums/socketEnum';
import { useUserStoreWidthOut } from '@/store/modules/user';
import { isJsonString } from '@/utils/is';
import { registerGlobalMessage } from '@/utils/websocket/registerMessage';

// WebSocket消息格式
export interface WebSocketMessage {
  event: string;
  data: any;
  code: number;
  timestamp: number;
}

type WebSocketMessageHandler = (message: WebSocketMessage) => void;

let socket: WebSocket | undefined;
let isActive = false;
// 服务端强制下线后不再重连；只有会话凭据变化或页面刷新才允许重新建连。
let kicked = false;
// 握手超时：服务端慢/代理卡住时不能让 socket 永远停留在 CONNECTING。
const handshakeTimeout = 10000;
const messageHandler = new Map<string, WebSocketMessageHandler>();

export default () => {
  const heartCheck = {
    timeout: 5000,
    timeoutObj: setTimeout(() => {}),
    serverTimeoutObj: setInterval(() => {}),
    reset: function () {
      clearTimeout(this.timeoutObj);
      clearTimeout(this.serverTimeoutObj);
      return this;
    },
    start: function () {
      // eslint-disable-next-line @typescript-eslint/no-this-alias
      const self = this;
      clearTimeout(this.timeoutObj);
      clearTimeout(this.serverTimeoutObj);
      const current = socket;
      if (!current || current.readyState !== WebSocket.OPEN) return;
      this.timeoutObj = setTimeout(function () {
        if (current !== socket || current.readyState !== WebSocket.OPEN) return;
        current.send(JSON.stringify({ event: SocketEnum.EventPing }));
        self.serverTimeoutObj = setTimeout(function () {
          current.close();
        }, self.timeout);
      }, this.timeout);
    },
  };

  const useUserStore = useUserStoreWidthOut();
  let lockReconnect = false;
  let timer: ReturnType<typeof setTimeout>;
  let handshakeTimer: ReturnType<typeof setTimeout>;
  const createSocket = () => {
    console.log('[WebSocket] createSocket...');
    const wsAddr = useUserStore.config?.wsAddr;
    if (!useUserStore.token || !wsAddr || kicked) return;
    let current: WebSocket;
    try {
      // 站内地址继承浏览器看到的协议和端口，不受代理到 Go 的内部 HTTP 连接影响。
      const url = new URL(wsAddr, window.location.origin);
      if (url.protocol === 'https:') url.protocol = 'wss:';
      if (url.protocol === 'http:') url.protocol = 'ws:';
      url.searchParams.delete('authorization');
      // 浏览器不支持自定义 Authorization 头；凭据放在握手头中，服务端只回显 hotgo。
      current = new WebSocket(url.href, ['hotgo', `hotgo-auth.${useUserStore.token}`]);
      socket = current;
      init(current);
      // 慢握手必须超时关闭，否则 onclose 永远不会触发，重连链也停摆。
      clearTimeout(handshakeTimer);
      handshakeTimer = setTimeout(() => {
        if (current === socket && current.readyState === WebSocket.CONNECTING) {
          console.warn('[WebSocket] 握手超时，关闭连接后重试');
          current.close();
        }
      }, handshakeTimeout);
      if (lockReconnect) {
        lockReconnect = false;
      }
    } catch {
      console.error('[WebSocket] 创建连接失败，请检查 WebSocket 地址。');
      resetReconnect();
      return;
    }
  };

  const resetReconnect = () => {
    if (lockReconnect) {
      lockReconnect = false;
    }
    reconnect();
  };

  const reconnect = () => {
    // 有效登录断开后允许重连；强制下线（kick）不再重连，避免旧凭据复活会话。
    if (kicked || !useUserStore.token || !useUserStore.config?.wsAddr || lockReconnect) return;
    lockReconnect = true;
    clearTimeout(timer);
    timer = setTimeout(() => {
      createSocket();
    }, 1000 * 10);
  };

  const init = (current: WebSocket) => {
    current.onopen = function (_) {
      if (current !== socket) return;
      clearTimeout(handshakeTimer);
      console.log('[WebSocket] 已连接');
      heartCheck.reset().start();
      isActive = true;
    };

    current.onmessage = function (event) {
      if (current !== socket) return;
      isActive = true;
      // console.log('WebSocket:收到一条消息', event.data);

      if (!isJsonString(event.data)) {
        console.log('[WebSocket] message incorrect format:' + JSON.stringify(event));
        return;
      }

      heartCheck.reset().start();

      const message = JSON.parse(event.data) as WebSocketMessage;
      onMessage(message);
    };

    current.onerror = function (_) {
      if (current !== socket) return;
      console.log('[WebSocket] 发生错误');
      clearTimeout(handshakeTimer);
      isActive = false;
      // 错误后由 onclose 统一重连，避免同一连接重复触发。
    };

    current.onclose = function (_) {
      if (current !== socket) return;
      console.log('[WebSocket] 已关闭');
      clearTimeout(handshakeTimer);
      heartCheck.reset();
      isActive = false;
      if (kicked) return;
      reconnect();
    };

    window.onbeforeunload = function () {
      current.close();
      isActive = false;
    };
  };

  registerGlobalMessage();
  watch(
    [() => useUserStore.token, () => useUserStore.config?.wsAddr],
    ([token, address]) => {
      clearTimeout(timer);
      clearTimeout(handshakeTimer);
      lockReconnect = false;
      // 凭据变化意味着一次全新登录，撤销之前强制下线的锁定。
      kicked = false;
      heartCheck.reset();
      const previous = socket;
      socket = undefined;
      isActive = false;
      if (previous) {
        previous.onopen = null;
        previous.onmessage = null;
        previous.onerror = null;
        previous.onclose = null;
        previous.close();
      }
      if (token && address) createSocket();
    },
    { immediate: true }
  );
};

function onMessage(message: WebSocketMessage) {
  let handled = false;
  messageHandler.forEach((value, key) => {
    if (message.event === key || key === '*') {
      handled = true;
      value.call(null, message);
    }
  });

  if (!handled) {
    console.log('[WebSocket] messageHandler not registered. message:' + JSON.stringify(message));
  }
}

// 服务端强制下线时锁定自动重连；只有凭据变化才会解除。
export function markKicked(): void {
  kicked = true;
  isActive = false;
}

// 发送消息
export function sendMsg(event: string, data: any = null, isRetry = true) {
  const userStore = useUserStoreWidthOut();
  const sessionToken = userStore.token;
  if (!sessionToken) return;
  let payload: string;
  try {
    payload = JSON.stringify({ event, data });
  } catch {
    console.warn('[WebSocket] 消息无法序列化，已取消发送');
    return;
  }
  let attempts = 0;
  const send = () => {
    // 旧会话的待发消息不能在重新登录后交给另一个账号的连接。
    if (userStore.token !== sessionToken) return;
    if (socket?.readyState === WebSocket.OPEN && isActive) {
      try {
        socket.send(payload);
        return;
      } catch {
        // 连接可能刚好关闭，按相同会话进行有界重试。
      }
    }
    if (isRetry && attempts++ < 60) {
      setTimeout(send, 200);
    } else {
      console.warn('[WebSocket] 连接不可用，已停止重试');
    }
  };
  send();
}

// 添加消息处理
export function addOnMessage(key: string, value: WebSocketMessageHandler): void {
  messageHandler.set(key, value);
}

// 移除消息处理
export function removeOnMessage(key: string): boolean {
  return messageHandler.delete(key);
}

// 查看所有消息处理
export function getAllOnMessage(): Map<string, WebSocketMessageHandler> {
  return messageHandler;
}
