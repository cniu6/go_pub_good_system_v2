import { computed, onScopeDispose } from 'vue';
import useLoading from './useLoading';
import useCountDown from './useCountDown';

/** 中国大陆手机号：单号码、11 位、1 开头且第二位 3-9。 */
export function isValidMobile(value: unknown): boolean {
  return typeof value === 'string' && /^1[3-9]\d{9}$/.test(value.trim());
}

/** 邮箱：与后端 validate.IsEmail 保持一致。 */
export function isValidEmail(value: unknown): boolean {
  return (
    typeof value === 'string' &&
    /^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}$/.test(value.trim())
  );
}

export interface SendCodeResult {
  ok: boolean;
  stale?: boolean;
  message?: string;
}

export interface ActivateSendOptions {
  /** false: 不弹全局消息，错误由调用方就地展示 */
  notify?: boolean;
  /** 请求失效（目标变化/关窗/卸载）时调用，用于清空旧验证码等 */
  onStale?: () => void;
}

export default function useSmsCode() {
  const { loading, startLoading, endLoading } = useLoading();
  const { counts, start, stop, isCounting } = useCountDown(60);
  const initLabel = '获取验证码';
  const countingLabel = (second: number) => `重新获取(${second})`;
  const sendLabel = computed(() => {
    if (isCounting.value) return countingLabel(counts.value);
    return loading.value ? '' : initLabel;
  });

  // 每次调用 invalidate 或 activateSend 递增；迟到的响应不再启动倒计时或弹消息。
  let token = 0;
  let staleHandler: (() => void) | null = null;

  /** 目标变化 / 关闭弹窗 / 卸载时调用：作废旧请求、停止倒计时、清空旧验证码。 */
  function invalidate() {
    token += 1;
    stop();
    endLoading();
    const handler = staleHandler;
    staleHandler = null;
    handler?.();
  }

  /**
   * 只有服务端受理成功、且请求仍为当前目标时才启动倒计时。
   * 失效检查放在 hook 内部，外层无需（也无法）在 await 之后补救。
   */
  async function activateSend(
    request: Promise<any>,
    options: ActivateSendOptions = {}
  ): Promise<SendCodeResult> {
    const { notify = true, onStale } = options;
    const current = ++token;
    staleHandler = onStale ?? null;
    startLoading();
    try {
      await request;
      if (current !== token) return { ok: false, stale: true };
      staleHandler = null;
      start();
      if (notify && typeof window !== 'undefined')
        (window as any).$message?.success('验证码发送成功！');
      return { ok: true };
    } catch (error) {
      if (current !== token) return { ok: false, stale: true };
      staleHandler = null;
      const messageText =
        error instanceof Error && error.message ? error.message : '验证码发送失败，请稍后重试';
      if (notify && typeof window !== 'undefined') (window as any).$message?.error(messageText);
      return { ok: false, message: messageText };
    } finally {
      if (current === token) endLoading();
    }
  }

  // 组件卸载时自动作废在途请求；测试中用 effectScope 托管，不产生 Vue 警告。
  onScopeDispose(invalidate);

  return { sendLabel, counts, start, stop, invalidate, isCounting, activateSend, loading };
}
