import { ref, type Ref } from 'vue';

/**
 * 绑定/换绑验证码的“目标令牌”逻辑。
 * 每次打开弹窗或修改目标值时递增 token；迟到的发送响应只有 token 仍匹配且弹窗仍打开时才允许反馈。
 */
export function useBindCodeFlow(isOpen: Ref<boolean>) {
  const token = ref(0);

  function targetChanged() {
    token.value += 1;
  }

  function opened() {
    token.value += 1;
    isOpen.value = true;
  }

  function closed() {
    token.value += 1;
    isOpen.value = false;
  }

  function isCurrent(captured: number): boolean {
    return captured === token.value && isOpen.value;
  }

  return { token, targetChanged, opened, closed, isCurrent };
}
