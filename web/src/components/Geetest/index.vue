<template>
  <div ref="captchaEl" class="geetest-captcha"></div>
</template>

<script lang="ts" setup>
  import { onBeforeUnmount, onMounted, ref } from 'vue';

  declare global {
    interface Window {
      initGeetest4?: (config: Record<string, any>, cb: (captcha: any) => void) => void;
    }
  }

  // 极验验证参数，与后端 AccountLoginInp 字段对应
  export interface GeetestResult {
    lot_number: string;
    captcha_output: string;
    pass_token: string;
    gen_time: string;
    captcha_id: string;
  }

  const props = withDefaults(defineProps<{ captchaId: string }>(), { captchaId: '' });
  const emit = defineEmits<{
    success: [result: GeetestResult];
    error: [error: unknown];
    ready: [];
  }>();

  const captchaEl = ref<HTMLElement>();
  let captcha: any = null;
  let scriptLoading: Promise<void> | null = null;

  // gt4.js 只加载一次
  function loadScript(): Promise<void> {
    if (window.initGeetest4) return Promise.resolve();
    scriptLoading ??= new Promise<void>((resolve, reject) => {
      const s = document.createElement('script');
      s.src = 'https://static.geetest.com/v4/gt4.js';
      s.onload = () => resolve();
      s.onerror = () => reject(new Error('极验组件加载失败'));
      document.head.appendChild(s);
    });
    return scriptLoading;
  }

  onMounted(async () => {
    if (!props.captchaId) {
      emit('error', new Error('极验 captchaId 未配置'));
      return;
    }
    try {
      await loadScript();
      window.initGeetest4?.(
        {
          captchaId: props.captchaId,
          product: 'bind', // 点击按钮弹出滑块
          language: 'zho',
          nativeButton: { width: '100%', height: '40px' },
        },
        (obj) => {
          captcha = obj;
          captcha
            .onReady(() => emit('ready'))
            .onSuccess(() => {
              const v = captcha.getValidate();
              if (v) {
                emit('success', { ...v, captcha_id: props.captchaId });
              }
            })
            .onError((e: unknown) => emit('error', e));
          captcha.appendTo(captchaEl.value);
        }
      );
    } catch (e) {
      emit('error', e);
    }
  });

  onBeforeUnmount(() => {
    captcha?.destroy?.();
    captcha = null;
  });

  // 登录失败等场景重置验证状态
  function reset() {
    captcha?.reset?.();
  }
  defineExpose({ reset });
</script>

<style scoped>
  .geetest-captcha {
    width: 100%;
    min-height: 40px;
  }
  .geetest-captcha :deep(.geetest_captcha) {
    width: 100%;
  }
</style>
