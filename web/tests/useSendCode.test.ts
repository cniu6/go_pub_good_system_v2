import assert from 'node:assert/strict';
import test from 'node:test';
import { effectScope } from 'vue';
import useSendCode, { isValidEmail, isValidMobile } from '../src/hooks/common/useSendCode';

test('mainland mobile accepts only one 11-digit mainland number', () => {
  assert.equal(isValidMobile('13800138000'), true);
  assert.equal(isValidMobile('19912345678'), true);
  assert.equal(isValidMobile(' 13800138000 '), true);
  assert.equal(isValidMobile('12800138000'), false);
  assert.equal(isValidMobile('1380013800'), false);
  assert.equal(isValidMobile('138001380000'), false);
  assert.equal(isValidMobile('13800138000,13900139000'), false);
  assert.equal(isValidMobile('+8613800138000'), false);
  assert.equal(isValidMobile(''), false);
});

test('email matches the backend validator', () => {
  assert.equal(isValidEmail('user@example.com'), true);
  assert.equal(isValidEmail('a.b+c-d@example.co.cn'), true);
  assert.equal(isValidEmail('user@localhost'), false);
  assert.equal(isValidEmail('user@example'), false);
  assert.equal(isValidEmail('not-an-email'), false);
});

test('countdown starts only after server accepts, failures are reported locally', async () => {
  const scope = effectScope();
  const hook = scope.run(() => useSendCode())!;

  const ok = await hook.activateSend(Promise.resolve({ code: 0 }), { notify: false });
  assert.equal(ok.ok, true);
  assert.equal(hook.isCounting.value, true);
  assert.equal(hook.loading.value, false);
  hook.invalidate();

  const failed = await hook.activateSend(Promise.reject(new Error('发送失败测试')), { notify: false });
  assert.equal(failed.ok, false);
  assert.equal(failed.message, '发送失败测试');
  assert.equal(hook.isCounting.value, false);
  assert.equal(hook.loading.value, false);

  const retry = await hook.activateSend(Promise.resolve({ code: 0 }), { notify: false });
  assert.equal(retry.ok, true);
  assert.equal(hook.isCounting.value, true);
  scope.stop();
});

test('stale response after target change does NOT start countdown or show toast', async () => {
  const seen: string[] = [];
  (globalThis as any).window = {
    $message: {
      success: (text: string) => seen.push('success:' + text),
      error: (text: string) => seen.push('error:' + text),
    },
  };
  const scope = effectScope();
  const hook = scope.run(() => useSendCode())!;
  let resolveRequest: ((v: any) => void) | null = null;
  const request = new Promise((resolve) => {
    resolveRequest = resolve;
  });
  let cleared = 0;
  const pending = hook.activateSend(request, {
    onStale: () => {
      cleared += 1;
    },
  });
  // 目标变化：invalidate 作废旧请求、清理旧验证码。
  hook.invalidate();
  assert.equal(cleared, 1);
  assert.equal(hook.isCounting.value, false);

  resolveRequest!({ code: 0 });
  const result = await pending;
  assert.equal(result.stale, true);
  assert.equal(result.ok, false);
  assert.equal(hook.isCounting.value, false, 'stale success must not start countdown');
  assert.deepEqual(seen, [], 'stale response must not show toast');
  scope.stop();
});

test('stale failure after close is ignored, no toast and no error message', async () => {
  const seen: string[] = [];
  (globalThis as any).window = {
    $message: {
      success: (text: string) => seen.push('success:' + text),
      error: (text: string) => seen.push('error:' + text),
    },
  };
  const scope = effectScope();
  const hook = scope.run(() => useSendCode())!;
  let rejectRequest: ((e: Error) => void) | null = null;
  const request = new Promise((_resolve, reject) => {
    rejectRequest = reject;
  });
  const pending = hook.activateSend(request);
  hook.invalidate();
  rejectRequest!(new Error('旧请求失败'));
  const result = await pending;
  assert.equal(result.stale, true);
  assert.deepEqual(seen, []);
  scope.stop();
});

test('onScopeDispose invalidates in-flight request, avoiding countdown after unmount', async () => {
  const scope = effectScope();
  const hook = scope.run(() => useSendCode())!;
  let resolveRequest: ((v: any) => void) | null = null;
  const request = new Promise((resolve) => {
    resolveRequest = resolve;
  });
  const pending = hook.activateSend(request, { notify: false });
  scope.stop();
  resolveRequest!({ code: 0 });
  const result = await pending;
  assert.equal(result.stale, true);
  assert.equal(hook.isCounting.value, false);
});

test('notify=false keeps feedback local, notify=true uses global message', async () => {
  const seen: string[] = [];
  (globalThis as any).window = {
    $message: {
      success: (text: string) => seen.push('success:' + text),
      error: (text: string) => seen.push('error:' + text),
    },
  };
  const scope = effectScope();
  const hook = scope.run(() => useSendCode())!;
  await hook.activateSend(Promise.reject(new Error('绑定失败')), { notify: false });
  assert.deepEqual(seen, []);
  hook.invalidate();
  await hook.activateSend(Promise.reject(new Error('登录失败')), { notify: true });
  assert.deepEqual(seen, ['error:登录失败']);
  scope.stop();
});

test('hook used inside an active effect scope emits no Vue warning and cleans up on stop', async () => {
  const messages: string[] = [];
  const originalWarn = console.warn;
  console.warn = (...args: any[]) => {
    messages.push(args.join(' '));
  };
  try {
    const scope = effectScope();
    const hook = scope.run(() => useSendCode())!;
    const result = await hook.activateSend(Promise.resolve(), { notify: false });
    assert.equal(result.ok, true);
    scope.stop();
    assert.equal(hook.isCounting.value, false);
    assert.deepEqual(messages.filter((m) => m.includes('[Vue warn]')), []);
  } finally {
    console.warn = originalWarn;
  }
});
