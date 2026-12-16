import assert from 'node:assert/strict';
import test from 'node:test';
import { effectScope, ref } from 'vue';
import { useBindCodeFlow } from '../src/views/home/account/useBindCodeFlow';

test('late send result is ignored after target change or close', () => {
  const scope = effectScope();
  scope.run(() => {
    const open = ref(false);
    const flow = useBindCodeFlow(open);

    flow.opened();
    const tokenAtOpen = flow.token.value;
    assert.equal(flow.isCurrent(tokenAtOpen), true);

    // 号码改变：旧 token 失效，即使弹窗仍打开也不允许反馈。
    flow.targetChanged();
    assert.equal(flow.isCurrent(tokenAtOpen), false);
    const tokenAfterChange = flow.token.value;
    assert.equal(flow.isCurrent(tokenAfterChange), true);

    // 关闭弹窗后所有 token 都失效。
    flow.closed();
    assert.equal(flow.isCurrent(tokenAfterChange), false);
  });
  scope.stop();
});

test('reopening invalidates the previous session token', () => {
  const scope = effectScope();
  scope.run(() => {
    const open = ref(false);
    const flow = useBindCodeFlow(open);
    flow.opened();
    const first = flow.token.value;
    flow.closed();
    flow.opened();
    assert.equal(open.value, true);
    assert.equal(flow.isCurrent(first), false);
  });
  scope.stop();
});
