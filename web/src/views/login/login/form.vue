<template>
  <n-form
    ref="formRef"
    label-placement="left"
    size="large"
    :model="mode === 'account' ? formInline : formMobile"
    :rules="mode === 'account' ? rules : mobileRules"
  >
    <template v-if="mode === 'account'">
      <n-form-item path="username">
        <n-input
          @keyup.enter="debounceHandleSubmit"
          v-model:value="formInline.username"
          placeholder="请输入用户名"
          @update:value="onCredentialChange"
        >
          <template #prefix>
            <n-icon size="18" color="#808695">
              <PersonOutline />
            </n-icon>
          </template>
        </n-input>
      </n-form-item>
      <n-form-item path="pass">
        <n-input
          @keyup.enter="debounceHandleSubmit"
          v-model:value="formInline.pass"
          type="password"
          show-password-on="click"
          placeholder="请输入密码"
          @update:value="onCredentialChange"
        >
          <template #prefix>
            <n-icon size="18" color="#808695">
              <LockClosedOutline />
            </n-icon>
          </template>
        </n-input>
      </n-form-item>

      <n-form-item v-if="isGeetest && loginCaptchaSwitch">
        <Geetest
          ref="geetestRef"
          :captcha-id="userStore.loginConfig?.loginGeetestId || ''"
          @success="onGeetestSuccess"
          @error="onGeetestError"
        />
      </n-form-item>
      <n-form-item v-else path="code" v-show="codeBase64 !== ''">
        <n-input-group>
          <n-input
            :style="{ width: '100%' }"
            placeholder="验证码"
            @keyup.enter="debounceHandleSubmit"
            v-model:value="formInline.code"
          >
            <template #prefix>
              <n-icon size="18" color="#808695" :component="SafetyCertificateOutlined" />
            </template>
            <template #suffix> </template>
          </n-input>

          <n-loading-bar-provider :to="loadingBarTargetRef" container-style="position: absolute;">
            <img
              ref="loadingBarTargetRef"
              style="width: 100px"
              :src="codeBase64"
              @click="refreshCode"
              loading="lazy"
              alt="点击获取"
            />
            <loading-bar-trigger />
          </n-loading-bar-provider>
        </n-input-group>
      </n-form-item>
    </template>

    <template v-if="mode === 'mobile'">
      <n-form-item path="mobile">
        <n-input
          @keyup.enter="handleMobileSubmit"
          v-model:value="formMobile.mobile"
          placeholder="请输入手机号码"
        >
          <template #prefix>
            <n-icon size="18" color="#808695">
              <MobileOutlined />
            </n-icon>
          </template>
        </n-input>
      </n-form-item>

      <n-form-item path="code">
        <n-input-group>
          <n-input
            @keyup.enter="handleMobileSubmit"
            v-model:value="formMobile.code"
            placeholder="请输入验证码"
          >
            <template #prefix>
              <n-icon size="18" color="#808695" :component="SafetyCertificateOutlined" />
            </template>
          </n-input>
          <n-button
            type="primary"
            ghost
            @click="sendMobileCode"
            :disabled="isCounting || sendLoading"
            :loading="sendLoading"
          >
            {{ sendLabel }}
          </n-button>
        </n-input-group>
      </n-form-item>
    </template>

    <n-space :vertical="true" :size="24">
      <div class="flex-y-center justify-between">
        <n-checkbox v-model:checked="autoLogin">自动登录</n-checkbox>
        <n-button :text="true" @click="handleResetPassword">忘记密码？</n-button>
      </div>
      <n-button type="primary" size="large" :block="true" :loading="loading" @click="handleLogin">
        登录
      </n-button>

      <FormOther moduleKey="register" tag="注册账号" @update-active-module="updateActiveModule" />
    </n-space>

    <DemoAccount @fill="handleDemoAccountFill" />
  </n-form>
</template>

<script lang="ts" setup>
  import '../components/style.less';
  import { computed, onBeforeUnmount, onMounted, ref } from 'vue';
  import Geetest from '@/components/Geetest/index.vue';
  import type { GeetestResult } from '@/components/Geetest/index.vue';
  import { useRoute, useRouter } from 'vue-router';
  import { useUserStore } from '@/store/modules/user';
  import { useMessage, useLoadingBar } from 'naive-ui';
  import { ResultEnum } from '@/enums/httpEnum';
  import { PersonOutline, LockClosedOutline } from '@vicons/ionicons5';
  import { PageEnum } from '@/enums/pageEnum';
  import { SafetyCertificateOutlined, MobileOutlined } from '@vicons/antd';
  import { GetCaptcha } from '@/api/base';
  import { aesEcb } from '@/utils/encrypt';
  import DemoAccount from './demo-account.vue';
  import FormOther from '../components/form-other.vue';
  import { useSendCode } from '@/hooks/common';
  import { SendSms } from '@/api/system/user';
  import { validate } from '@/utils/validateUtil';
  import { useDebounceFn } from '@vueuse/core';

  interface Props {
    mode: string;
  }
  const props = withDefaults(defineProps<Props>(), { mode: 'account' });

  interface FormState {
    username: string;
    pass: string;
    cid: string;
    code: string;
    password: string;
  }
  interface FormMobileState {
    mobile: string;
    code: string;
  }

  const formRef = ref();
  const message = useMessage();
  const loading = ref(false);
  const autoLogin = ref(true);
  const codeBase64 = ref('');
  const loadingBar = useLoadingBar();
  const loadingBarTargetRef = ref<undefined | HTMLElement>(undefined);
  const userStore = useUserStore();
  const router = useRouter();
  const route = useRoute();
  const {
    sendLabel,
    isCounting,
    loading: sendLoading,
    activateSend,
    stop: stopSendCode,
  } = useSendCode();
  const emit = defineEmits(['updateActiveModule']);
  const geetestRef = ref<InstanceType<typeof Geetest>>();
  const geetestResult = ref<GeetestResult | null>(null);
  const geetestBusy = ref(false);
  const isGeetest = computed(() => userStore.loginConfig?.loginCaptchaType === 3);
  const loginCaptchaSwitch = computed(() => userStore.loginConfig?.loginCaptchaSwitch === 1);

  function isCompleteGeetest(value: GeetestResult | null): value is GeetestResult {
    return (
      !!value &&
      !!value.lot_number &&
      !!value.pass_token &&
      !!value.captcha_output &&
      !!value.gen_time &&
      !!value.captcha_id
    );
  }

  function onGeetestSuccess(result: GeetestResult) {
    geetestBusy.value = false;
    if (!isCompleteGeetest(result)) {
      message.error('安全验证结果异常，请重试');
      return;
    }
    geetestResult.value = result;
  }

  function onGeetestError() {
    geetestBusy.value = false;
    geetestResult.value = null;
  }

  function resetGeetest() {
    geetestResult.value = null;
    geetestBusy.value = false;
    geetestRef.value?.reset();
  }

  function onCredentialChange() {
    // 账号或密码变化后旧凭证立即作废，防止用过期滑块结果登录。
    resetGeetest();
  }

  const LOGIN_NAME = PageEnum.BASE_LOGIN_NAME;
  const debounceHandleSubmit = useDebounceFn((e) => {
    handleSubmit(e);
  }, 500);
  const formInline = ref<FormState>({ username: '', pass: '', cid: '', code: '', password: '' });
  const formMobile = ref<FormMobileState>({ mobile: '', code: '' });

  const rules = {
    username: { required: true, message: '请输入用户名', trigger: 'blur' },
    pass: { required: true, message: '请输入密码', trigger: 'blur' },
  };
  const mobileRules = {
    mobile: { required: true, message: '请输入手机号码', trigger: 'blur' },
    code: { required: true, message: '请输入验证码', trigger: 'blur' },
  };

  const handleSubmit = (e) => {
    e.preventDefault();
    if (loading.value) return;
    formRef.value.validate(async (errors) => {
      if (errors) {
        message.error('请填写完整信息，并且进行验证码校验');
        return;
      }
      if (loginCaptchaSwitch.value) {
        if (isGeetest.value) {
          if (!isCompleteGeetest(geetestResult.value)) {
            if (geetestBusy.value) {
              message.info('正在加载安全验证，请稍候');
              return;
            }
            geetestBusy.value = true;
            geetestRef.value?.openCaptcha?.();
            return;
          }
        } else if (formInline.value.code === '') {
          message.error('请输入验证码');
          return;
        }
      }

      const params = {
        username: formInline.value.username,
        password: aesEcb.encrypt(formInline.value.pass),
        cid: formInline.value.cid,
        code: formInline.value.code,
        ...(isGeetest.value ? (geetestResult.value ?? {}) : {}),
      };
      await handleLoginResp(userStore.login(params));
    });
  };

  async function refreshCode() {
    if (!loginCaptchaSwitch.value || isGeetest.value) return;
    loadingBar.start();
    try {
      const data = await GetCaptcha();
      codeBase64.value = data.base64;
      formInline.value.cid = data.cid;
      formInline.value.code = '';
    } finally {
      loadingBar.finish();
    }
  }

  async function handleDemoAccountFill(user: { username: string; password: string }) {
    if (loading.value) return;
    if (props.mode !== 'account') {
      updateActiveModule('account');
    }
    onCredentialChange();
    formInline.value.username = user.username;
    formInline.value.pass = user.password;
    formInline.value.code = '';
    await refreshCode();
    if (!loginCaptchaSwitch.value) {
      handleSubmit({ preventDefault() {} });
    } else {
      message.info('已填入演示账号，请输入验证码后点击登录');
    }
  }

  const handleMobileSubmit = (e) => {
    e.preventDefault();
    if (loading.value) return;
    formRef.value.validate(async (errors) => {
      if (errors) {
        message.error('请填写完整信息，并且进行验证码校验');
        return;
      }
      const params = { mobile: formMobile.value.mobile, code: formMobile.value.code };
      await handleLoginResp(userStore.mobileLogin(params));
    });
  };

  function updateActiveModule(key: string) {
    emit('updateActiveModule', key);
  }

  function sendMobileCode() {
    validate.phone(mobileRules.mobile, formMobile.value.mobile, function (error?: Error) {
      if (error === undefined) {
        void activateSend(SendSms({ mobile: formMobile.value.mobile, event: 'login' }));
        return;
      }
      message.error(error.message);
    });
  }

  function handleResetPassword() {
    message.info('如果你忘记了密码，请联系管理员找回');
  }

  function handleLogin(e) {
    if (props.mode === 'account') {
      debounceHandleSubmit(e);
      return;
    }
    handleMobileSubmit(e);
  }

  async function handleLoginResp(request: Promise<any>) {
    message.loading('登录中...');
    loading.value = true;
    try {
      const { code, message: msg } = await request;
      message.destroyAll();
      if (code == ResultEnum.SUCCESS) {
        const toPath = decodeURIComponent((route.query?.redirect || '/') as string);
        message.success('登录成功，即将进入系统');
        if (route.name === LOGIN_NAME) await router.replace('/');
        else await router.replace(toPath);
      } else {
        message.destroyAll();
        message.info(msg || '登录失败');
        resetGeetest();
        await refreshCode();
      }
    } catch (error: any) {
      message.destroyAll();
      message.error(error?.message || '登录失败，请稍后重试');
      resetGeetest();
    } finally {
      loading.value = false;
    }
  }

  let refreshTimer: ReturnType<typeof setTimeout> | undefined;
  onMounted(() => {
    refreshTimer = setTimeout(() => {
      void refreshCode();
    });
  });
  onBeforeUnmount(() => {
    if (refreshTimer) clearTimeout(refreshTimer);
    stopSendCode();
  });
</script>
