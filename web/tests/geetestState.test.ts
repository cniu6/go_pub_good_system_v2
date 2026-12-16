import assert from 'node:assert/strict';
import test from 'node:test';
import { effectScope } from 'vue';
import { useGeetestState, type CaptchaAdapter } from '../src/components/Geetest/useGeetestState';

function makeCaptcha() {
  const handlers: Record<string, Array<(...args: any[]) => void>> = {};
  let validate: Record<string, any> | null = {
    lot_number: 'lot-1',
    captcha_output: 'out',
    pass_token: 'pass',
    gen_time: '1700000000',
  };
  const shown: number[] = [];
  let destroyed = 0;
  let resets = 0;
  const adapter: CaptchaAdapter = {
    onReady(cb) {
      (handlers.ready ||= []).push(cb);
      return adapter;
    },
    onSuccess(cb) {
      (handlers.success ||= []).push(cb);
      return adapter;
    },
    onError(cb) {
      (handlers.error ||= []).push(cb);
      return adapter;
    },
    showCaptcha() {
      shown.push(1);
    },
    getValidate: () => validate,
    reset() {
      resets += 1;
    },
    destroy() {
      destroyed += 1;
    },
  };
  return {
    adapter,
    shown,
    fireReady: () => (handlers.ready || []).forEach((f) => f()),
    fireSuccess: () => (handlers.success || []).forEach((f) => f()),
    fireError: (e: unknown) => (handlers.error || []).forEach((f) => f(e)),
    setValidate: (v: Record<string, any> | null) => {
      validate = v;
    },
    counts: () => ({ destroyed, resets }),
  };
}

interface Harness {
  state: ReturnType<typeof useGeetestState>;
  captchaId: { value: string };
  successes: Record<string, any>[];
  errors: unknown[];
  readies: number[];
  timers: { queue: Array<{ fn: () => void; ms: number }>; fire: () => void };
  setCreated: (factory: () => ReturnType<typeof makeCaptcha>) => void;
  created: () => ReturnType<typeof makeCaptcha> | null;
}

function harness(scope: ReturnType<typeof effectScope>, overrides: { timeoutMs?: number } = {}): Harness {
  const successes: Record<string, any>[] = [];
  const errors: unknown[] = [];
  const readies: number[] = [];
  const captchaId = { value: 'id-1' };
  const timerQueue: Array<{ fn: () => void; ms: number; cancelled: boolean }> = [];
  const timers = {
    setTimeout: (fn: () => void, ms: number) => {
      const entry = { fn, ms, cancelled: false };
      timerQueue.push(entry);
      return entry;
    },
    clearTimeout: (id: any) => {
      id.cancelled = true;
    },
  };
  let created: ReturnType<typeof makeCaptcha> | null = null;
  let factory = makeCaptcha;
  const state = scope.run(() =>
    useGeetestState({
      captchaId: () => captchaId.value,
      loadScript: () => Promise.resolve(),
      createCaptcha: (_id, ready) => {
        created = factory();
        ready(created.adapter);
      },
      onSuccess: (result) => successes.push(result),
      onError: (error) => errors.push(error),
      onReady: () => readies.push(1),
      timeoutMs: overrides.timeoutMs ?? 10000,
      timers,
    })
  )!;
  return {
    state,
    captchaId,
    successes,
    errors,
    readies,
    timers: {
      queue: timerQueue as any,
      fire: () => {
        const pending = timerQueue.filter((t) => !t.cancelled);
        pending.forEach((t) => t.fn());
      },
    },
    setCreated: (f) => {
      factory = f;
    },
    created: () => created,
  };
}

test('bind mode gates showCaptcha until onReady; complete credentials only', async () => {
  const scope = effectScope();
  const h = harness(scope);
  await h.state.init();
  const captcha = h.created()!;
  h.state.open();
  assert.deepEqual(captcha.shown, [], 'must not show before onReady');
  captcha.fireReady();
  assert.equal(h.state.ready.value, true);
  assert.equal(h.readies.length, 1);
  h.state.open();
  assert.deepEqual(captcha.shown, [1]);
  captcha.fireSuccess();
  assert.equal(h.successes.length, 1);
  assert.equal(h.successes[0].captcha_id, 'id-1');
  scope.stop();
});

test('incomplete credentials never succeed; error state rejects later success', async () => {
  const scope = effectScope();
  const h = harness(scope);
  await h.state.init();
  const captcha = h.created()!;
  captcha.fireReady();
  captcha.setValidate({ lot_number: 'lot' });
  captcha.fireSuccess();
  assert.equal(h.successes.length, 0);
  assert.ok(h.state.errorMessage.value.includes('结果为空'));
  assert.equal(captcha.counts().destroyed, 0);
  // 错误态下即便再次触发 success，也不能提交。
  captcha.setValidate({ lot_number: 'l', pass_token: 'p', captcha_output: 'o', gen_time: 'g' });
  captcha.fireSuccess();
  assert.equal(h.successes.length, 0, 'success after error must be rejected');
  h.state.open();
  assert.deepEqual(captcha.shown, [], 'error state must not open captcha');
  scope.stop();
});

test('script/network failure enters error; retry clears error and allows success', async () => {
  const scope = effectScope();
  let loadCount = 0;
  const errors: unknown[] = [];
  const successes: Record<string, any>[] = [];
  const captcha = makeCaptcha();
  const state = scope.run(() =>
    useGeetestState({
      captchaId: () => 'id-1',
      loadScript: () => {
        loadCount += 1;
        return loadCount === 1 ? Promise.reject(new Error('网络失败')) : Promise.resolve();
      },
      createCaptcha: (_id, ready) => ready(captcha.adapter),
      onSuccess: (r) => successes.push(r),
      onError: (e) => errors.push(e),
      timers: { setTimeout: () => 1, clearTimeout: () => {} },
    })
  )!;
  await state.init();
  assert.equal(state.errorMessage.value, '网络失败');
  assert.equal(errors.length, 1);
  await state.init();
  assert.equal(state.errorMessage.value, '');
  captcha.fireReady();
  captcha.fireSuccess();
  assert.equal(successes.length, 1);
  assert.equal(loadCount, 2);
  scope.stop();
});

test('onReady timeout destroys pending instance and reports timeout', async () => {
  const scope = effectScope();
  const h = harness(scope);
  const pending = h.state.init();
  await Promise.resolve(); // wait for loadScript microtask so createCaptcha runs
  const captcha = h.created()!;
  h.timers.fire();
  assert.ok(h.state.errorMessage.value.includes('超时'));
  assert.equal(captcha.counts().destroyed, 1, 'pending instance must be destroyed on timeout');
  await pending;
  // 迟到的 onReady / onSuccess 被丢弃，不会再触发任何事件。
  captcha.fireReady();
  captcha.fireSuccess();
  assert.equal(h.successes.length, 0);
  assert.equal(h.readies.length, 0);
  scope.stop();
});

test('retry destroys old instance; late old callbacks are discarded and instance destroyed', async () => {
  const scope = effectScope();
  const h = harness(scope);
  await h.state.init();
  const first = h.created()!;
  first.fireReady();
  const second = makeCaptcha();
  h.setCreated(() => second);
  await h.state.init();
  assert.equal(first.counts().destroyed, 1, 'retry must destroy old captcha');
  assert.equal(h.state.ready.value, false);
  first.fireReady();
  first.fireSuccess();
  assert.equal(h.successes.length, 0, 'old credentials must never be submitted');
  assert.ok(first.counts().destroyed >= 1, 'late callbacks must destroy the old instance');
  second.fireReady();
  second.fireSuccess();
  assert.equal(h.successes.length, 1);
  assert.equal(h.successes[0].captcha_id, 'id-1');
  scope.stop();
});

test('dispose during pending init discards late callbacks; no leaks', async () => {
  const scope = effectScope();
  const h = harness(scope);
  const pending = h.state.init();
  await Promise.resolve();
  const captcha = h.created()!;
  h.state.dispose();
  assert.equal(captcha.counts().destroyed, 1);
  await pending;
  captcha.fireReady();
  captcha.fireSuccess();
  assert.equal(h.successes.length, 0);
  assert.equal(h.readies.length, 0);
  assert.equal(h.timers.queue.filter((t: any) => !t.cancelled).length, 0, 'timeout must be cleared');
  scope.stop();
});

test('onError enters error state and destroys late-success instance', async () => {
  const scope = effectScope();
  const h = harness(scope);
  await h.state.init();
  const captcha = h.created()!;
  captcha.fireReady();
  captcha.fireError(new Error('验证超时'));
  assert.equal(h.state.errorMessage.value, '验证超时');
  captcha.fireSuccess();
  assert.equal(h.successes.length, 0);
  scope.stop();
});
