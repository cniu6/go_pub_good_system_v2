<template>
  <div class="geetest-captcha">
    <n-button type="primary" ghost block :loading="initializing" :disabled="disabled" @click="open">
      {{ buttonText }}
    </n-button>
    <n-text v-if="errorMessage" type="error" depth="3" class="geetest-error">
      {{ errorMessage }}
    </n-text>
  </div>
</template>

<script lang="ts" setup>
  import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
  import { NButton, NText } from 'naive-ui';
  import { useGeetestState, type CaptchaAdapter } from './useGeetestState';

  declare global {
    interface Window {
      initGeetest4?: (config: Record<string, any>, cb: (captcha: any) => void) => void;
    }
  }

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

  const disabled = ref(false);

  let scriptLoading: Promise<void> | null = null;

  function loadScript(): Promise<void> {
    if (window.initGeetest4) return Promise.resolve();
    if (scriptLoading) return scriptLoading;
    scriptLoading = new Promise<void>((resolve, reject) => {
      const s = document.createElement('script');
      s.src = 'https://static.geetest.com/v4/gt4.js';
      s.async = true;
      s.onload = () => {
        if (window.initGeetest4) resolve();
        else reject(new Error('极验组件初始化失败'));
      };
      s.onerror = () => {
        s.remove();
        reject(new Error('极验组件加载失败'));
      };
      document.head.appendChild(s);
    }).catch((error) => {
      scriptLoading = null;
      throw error;
    });
    return scriptLoading;
  }

  const state = useGeetestState({
    captchaId: () => props.captchaId,
    loadScript,
    createCaptcha: (id, ready) => {
      window.initGeetest4?.(
        { captchaId: id, product: 'bind', language: 'zho' },
        (obj: CaptchaAdapter) => ready(obj)
      );
    },
    onSuccess: (result) => emit('success', result as GeetestResult),
    onError: (error) => emit('error', error),
    onReady: () => emit('ready'),
  });

  const { initializing, ready, errorMessage, init, open, reset, destroy, dispose } = state;
  const buttonText = computed(() => {
    if (errorMessage.value) return '重新加载验证';
    if (initializing.value) return '验证组件加载中';
    if (ready.value) return '点击完成安全验证';
    return '加载验证';
  });

  onMounted(() => {
    if (!props.captchaId) {
      errorMessage.value = '极验 captchaId 未配置';
      emit('error', new Error('极验 captchaId 未配置'));
      return;
    }
    void init();
  });

  watch(
    () => props.captchaId,
    () => {
      destroy();
      errorMessage.value = '';
      if (props.captchaId) void init();
    }
  );

  onBeforeUnmount(dispose);

  defineExpose({ reset, openCaptcha: open });
</script>

<style scoped>
  .geetest-captcha {
    width: 100%;
    min-height: 40px;
  }
  .geetest-error {
    display: block;
    margin-top: 6px;
  }
</style>
