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
  const createSocket = () => {
    console.log('[WebSocket] createSocket...');
    const wsAddr = useUserStore.config?.wsAddr;
    if (!useUserStore.token || !wsAddr) return;
    try {
      // 站内地址继承浏览器看到的协议和端口，不受代理到 Go 的内部 HTTP 连接影响。
      const url = new URL(wsAddr, window.location.origin);
      if (url.protocol === 'https:') url.protocol = 'wss:';
      if (url.protocol === 'http:') url.protocol = 'ws:';
      url.searchParams.delete('authorization');
      // 浏览器不支持自定义 Authorization 头；凭据放在握手头中，服务端只回显 hotgo。
      socket = new WebSocket(url.href, ['hotgo', `hotgo-auth.${useUserStore.token}`]);
      init();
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
    if (!useUserStore.token || !useUserStore.config?.wsAddr || lockReconnect) return;
    lockReconnect = true;
    clearTimeout(timer);
    timer = setTimeout(() => {
      createSocket();
    }, 1000 * 10);
  };

  const init = () => {
    const current = socket;
    if (!current) return;
    current.onopen = function (_) {
      if (current !== socket) return;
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
      reconnect();
      isActive = false;
    };

    current.onclose = function (_) {
      if (current !== socket) return;
      console.log('[WebSocket] 已关闭');
      heartCheck.reset();
      reconnect();
      isActive = false;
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
      lockReconnect = false;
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
