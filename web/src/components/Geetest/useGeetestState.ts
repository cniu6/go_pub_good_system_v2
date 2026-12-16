import { ref, type Ref } from 'vue';

export interface CaptchaAdapter {
  onReady(cb: () => void): CaptchaAdapter;
  onSuccess(cb: () => void): CaptchaAdapter;
  onError(cb: (error: unknown) => void): CaptchaAdapter;
  showCaptcha(): void;
  getValidate?(): Record<string, any> | null;
  reset?(): void;
  destroy?(): void;
}

export interface GeetestStateOptions {
  captchaId: () => string;
  loadScript: () => Promise<void>;
  createCaptcha: (captchaId: string, ready: (captcha: CaptchaAdapter) => void) => void;
  onSuccess: (result: Record<string, any>) => void;
  onError: (error: unknown) => void;
  onReady?: () => void;
  /** 等待脚本/onReady 的超时毫秒数，默认 10000 */
  timeoutMs?: number;
  /** 可注入定时器，便于离线测试 */
  timers?: {
    setTimeout: (fn: () => void, ms: number) => any;
    clearTimeout: (id: any) => void;
  };
}

/**
 * 极验 bind 模式状态机：
 * - onReady 到达前绝不 showCaptcha；脚本/就绪均有超时；
 * - 重试或超时会销毁旧实例，迟到回调一律丢弃并销毁其所属实例；
 * - 错误态不再接受 success，必须重新初始化；
 * - 卸载时清理实例与定时器，杜绝泄漏。
 */
export function useGeetestState(options: GeetestStateOptions) {
  const initializing: Ref<boolean> = ref(false);
  const ready: Ref<boolean> = ref(false);
  const errorMessage: Ref<string> = ref('');
  const timers = options.timers ?? { setTimeout, clearTimeout };
  const timeoutMs = options.timeoutMs ?? 10000;

  let captcha: CaptchaAdapter | null = null;
  let token = 0;
  let disposed = false;
  let timeoutId: any = null;
  // 错误态标记：只有重新 init 成功后才清除，阻止错误后的 success 回调。
  let failed = false;

  function messageOf(error: unknown): string {
    return error instanceof Error && error.message ? error.message : '极验验证不可用，请重试';
  }

  function clearTimeoutSafe() {
    if (timeoutId !== null) {
      timers.clearTimeout(timeoutId);
      timeoutId = null;
    }
  }

  function destroyInstance(instance: CaptchaAdapter | null) {
    try {
      instance?.destroy?.();
    } catch {
      // 忽略本地清理异常
    }
  }

  /** 失败时记录错误态、清理超时；旧实例可能仍存活，由调用方决定是否销毁。 */
  function setError(error: unknown, currentToken: number) {
    if (disposed || currentToken !== token || failed) return;
    fail(error);
  }

  function fail(error: unknown) {
    failed = true;
    initializing.value = false;
    ready.value = false;
    errorMessage.value = messageOf(error);
    clearTimeoutSafe();
    options.onError(error);
  }

  /** 主动销毁：递增 token 使旧实例所有回调失效，销毁实例并清理定时器。 */
  function destroy() {
    token += 1;
    clearTimeoutSafe();
    const old = captcha;
    captcha = null;
    ready.value = false;
    initializing.value = false;
    failed = false;
    destroyInstance(old);
  }

  function dispose() {
    if (disposed) return;
    disposed = true;
    destroy();
  }

  async function init() {
    const id = options.captchaId();
    if (disposed || !id) return;
    // 重试前销毁旧实例：旧实例的迟到回调不得影响新实例。
    if (captcha) {
      const old = captcha;
      captcha = null;
      token += 1;
      clearTimeoutSafe();
      destroyInstance(old);
    }
    const currentToken = ++token;
    initializing.value = true;
    ready.value = false;
    failed = false;
    errorMessage.value = '';

    const onTimeout = () => {
      if (disposed || currentToken !== token || !initializing.value) return;
      const instance = captcha;
      captcha = null;
      // 超时后旧实例若迟到回调，token 已失效且实例被销毁。
      token += 1;
      fail(new Error('极验验证加载超时，请重试'));
      destroyInstance(instance);
    };
    timeoutId = timers.setTimeout(onTimeout, timeoutMs);

    try {
      await options.loadScript();
      if (disposed || currentToken !== token) return;
      options.createCaptcha(id, (obj) => {
        if (disposed || currentToken !== token) {
          // 旧实例的迟到回调：直接销毁它，不触发任何业务事件。
          destroyInstance(obj);
          return;
        }
        captcha = obj;
        if (typeof obj.showCaptcha !== 'function') {
          setError(new Error('极验组件初始化失败'), currentToken);
          destroyInstance(obj);
          captcha = null;
          return;
        }
        obj
          .onReady(() => {
            if (disposed || currentToken !== token || failed) {
              destroyInstance(obj);
              return;
            }
            clearTimeoutSafe();
            captcha = obj;
            ready.value = true;
            initializing.value = false;
            options.onReady?.();
          })
          .onSuccess(() => {
            if (disposed || currentToken !== token || failed || !ready.value) {
              destroyInstance(obj);
              return;
            }
            const v = obj.getValidate?.();
            if (!v?.lot_number || !v?.pass_token || !v?.captcha_output || !v?.gen_time) {
              setError(new Error('极验验证结果为空，请重试'), currentToken);
              return;
            }
            options.onSuccess({ ...v, captcha_id: id });
          })
          .onError((error) => {
            if (disposed || currentToken !== token || failed) {
              destroyInstance(obj);
              return;
            }
            setError(error, currentToken);
          });
      });
    } catch (error) {
      if (disposed || currentToken !== token) return;
      setError(error, currentToken);
    }
  }

  function open() {
    if (disposed || initializing.value || failed || !ready.value || !captcha) return;
    try {
      captcha.showCaptcha();
    } catch (error) {
      setError(error, token);
    }
  }

  function reset() {
    if (disposed || !captcha || failed) return;
    try {
      captcha.reset?.();
    } catch {
      // 重置失败保留现有错误提示
    }
  }

  return { initializing, ready, errorMessage, init, open, reset, destroy, dispose };
}
