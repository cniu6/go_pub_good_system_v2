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

let socket: WebSocket;
let isActive: boolean;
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
      this.timeoutObj = setTimeout(function () {
        socket.send(
          JSON.stringify({
            event: SocketEnum.EventPing,
          })
        );
        self.serverTimeoutObj = setTimeout(function () {
          console.log('[WebSocket] 关闭服务');
          socket.close();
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
    if (!useUserStore.token || !wsAddr) {
      console.error('[WebSocket] 登录或连接配置尚未就绪，稍后重试...');
      resetReconnect();
      return;
    }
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
    console.log('[WebSocket] lockReconnect:' + lockReconnect);
    if (lockReconnect) return;
    lockReconnect = true;
    clearTimeout(timer);
    timer = setTimeout(() => {
      createSocket();
    }, 1000 * 10);
  };

  const init = () => {
    socket.onopen = function (_) {
      console.log('[WebSocket] 已连接');
      heartCheck.reset().start();
      isActive = true;
    };

    socket.onmessage = function (event) {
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

    socket.onerror = function (_) {
      console.log('[WebSocket] 发生错误');
      reconnect();
      isActive = false;
    };

    socket.onclose = function (_) {
      console.log('[WebSocket] 已关闭');
      heartCheck.reset();
      reconnect();
      isActive = false;
    };

    window.onbeforeunload = function () {
      socket.close();
      isActive = false;
    };
  };

  createSocket();
  registerGlobalMessage();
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
  if (socket === undefined || !isActive) {
    if (!isRetry) {
      console.log('[WebSocket] 连接异常，发送失败！');
      return;
    }
    console.log('[WebSocket] 连接异常，等待重试..');
    setTimeout(() => {
      sendMsg(event, data);
    }, 200);
    return;
  }

  try {
    socket.send(JSON.stringify({ event, data }));
  } catch (err: any) {
    console.log('[WebSocket] 发送消息失败，err：', err.message);
    if (!isRetry) {
      return;
    }

    console.log('[WebSocket] 等待重试..');
    setTimeout(() => {
      sendMsg(event, data);
    }, 100);
  }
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
