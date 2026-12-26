<template>
  <n-grid cols="1" responsive="screen" class="-mt-5">
    <n-grid-item>
      <n-list>
        <n-list-item>
          <template #suffix>
            <n-button type="primary" text @click="openUpdatePassForm">修改</n-button>
          </template>
          <n-thing title="账户密码">
            <template #description>
              <span class="text-gray-400">绑定手机和邮箱，并设置密码，帐号更安全</span>
            </template>
          </n-thing>
        </n-list-item>
        <n-list-item>
          <template #suffix>
            <n-button type="primary" text @click="openUpdateMobileForm">
              {{ userStore.info?.mobile ? '修改' : '绑定' }}
            </n-button>
          </template>
          <n-thing title="绑定手机">
            <template #description>
              <span class="text-gray-400"
                >已绑定手机号：{{
                  userStore.info?.mobile ? `+86${userStore.info.mobile}` : '未绑定'
                }}</span
              >
            </template>
          </n-thing>
        </n-list-item>
        <n-list-item>
          <template #suffix>
            <n-button type="primary" text @click="openUpdateEmailForm">
              {{ userStore.info?.email ? '修改' : '绑定' }}
            </n-button>
          </template>
          <n-thing title="绑定邮箱">
            <template #description>
              <span class="text-gray-400">已绑定邮箱：{{ userStore.info?.email || '未绑定' }}</span>
            </template>
          </n-thing>
        </n-list-item>
        <n-list-item>
          <template #suffix>
            <n-button type="primary" text :loading="sessionLoading" @click="loadSessions">
              刷新
            </n-button>
          </template>
          <n-thing title="登录设备">
            <template #description>
              <span class="text-gray-400">查看当前账号的在线设备，可踢出非本人设备</span>
              <n-space vertical class="mt-3">
                <n-empty v-if="sessions.length === 0" description="暂无其他在线设备" />
                <n-card v-for="item in sessions" :key="item.sessionId" size="small">
                  <n-space justify="space-between" align="center">
                    <n-space vertical :size="2">
                      <n-text>{{ item.ip }} {{ item.current ? '（当前设备）' : '' }}</n-text>
                      <n-text depth="3">{{ describeAgent(item.userAgent) }}</n-text>
                      <n-text depth="3">登录时间：{{ formatTime(item.loginAt) }}</n-text>
                    </n-space>
                    <n-button
                      v-if="!item.current"
                      type="error"
                      text
                      :loading="kickingToken === item.sessionId"
                      @click="kickSession(item.sessionId)"
                      >踢出</n-button
                    >
                  </n-space>
                </n-card>
              </n-space>
            </template>
          </n-thing>
        </n-list-item>
      </n-list>
    </n-grid-item>
  </n-grid>

  <n-modal
    v-model:show="showModal"
    :show-icon="false"
    preset="dialog"
    title="修改登录密码"
    :style="{ width: dialogWidth }"
  >
    <n-form :label-width="80" :model="formValue" :rules="passwordRules" ref="formRef">
      <n-form-item label="当前密码" path="oldPassword">
        <n-input
          type="password"
          v-model:value="formValue.oldPassword"
          placeholder="请输入当前密码"
        />
      </n-form-item>
      <n-form-item label="新密码" path="newPassword">
        <n-input type="password" v-model:value="formValue.newPassword" placeholder="请输入新密码" />
      </n-form-item>
      <div>
        <n-space justify="end">
          <n-button @click="showModal = false">取消</n-button>
          <n-button
            type="primary"
            :loading="pwdSubmitting"
            :disabled="pwdSubmitting"
            @click="formSubmit"
          >
            修改并重新登录
          </n-button>
        </n-space>
      </div>
    </n-form>
  </n-modal>

  <n-modal
    :block-scroll="false"
    :mask-closable="false"
    v-model:show="showMobileModal"
    :show-icon="false"
    preset="dialog"
    :title="userStore.info?.mobile ? '修改手机号' : '绑定手机号'"
    :style="{ width: dialogWidth }"
    @update:show="onMobileModalShow"
  >
    <n-form :label-width="80" :model="formMobileValue" :rules="mobileRules" ref="formMobileRef">
      <n-form-item label="新手机号" path="mobile">
        <n-input
          v-model:value="formMobileValue.mobile"
          placeholder="请输入11位大陆手机号"
          :maxlength="11"
          @update:value="onMobileInput"
        />
      </n-form-item>
      <n-form-item
        label="短信验证码"
        path="code"
        :validation-status="mobileCodeError ? 'error' : undefined"
        :feedback="mobileCodeFeedback"
      >
        <n-input-group>
          <n-input
            v-model:value="formMobileValue.code"
            placeholder="请输入验证码"
            :maxlength="6"
            @update:value="mobileCodeError = ''"
          />
          <n-button
            type="primary"
            ghost
            @click="sendMobileCode"
            :disabled="mobileIsCounting || mobileSendLoading"
            :loading="mobileSendLoading"
          >
            {{ mobileSendLabel }}
          </n-button>
        </n-input-group>
      </n-form-item>
      <div>
        <n-space justify="end">
          <n-button @click="showMobileModal = false">取消</n-button>
          <n-button type="primary" :loading="formMobileBtnLoading" @click="formMobileSubmit">
            保存更新
          </n-button>
        </n-space>
      </div>
    </n-form>
  </n-modal>

  <n-modal
    :block-scroll="false"
    :mask-closable="false"
    v-model:show="showEmailModal"
    :show-icon="false"
    preset="dialog"
    :title="userStore.info?.email ? '修改邮箱' : '绑定邮箱'"
    :style="{ width: dialogWidth }"
    @update:show="onEmailModalShow"
  >
    <n-form :label-width="80" :model="formEmailValue" :rules="emailRules" ref="formEmailRef">
      <n-form-item label="新邮箱" path="email">
        <n-input
          v-model:value="formEmailValue.email"
          placeholder="请输入要绑定的邮箱"
          @update:value="onEmailInput"
        />
      </n-form-item>
      <n-form-item
        label="邮箱验证码"
        path="code"
        :validation-status="emailCodeError ? 'error' : undefined"
        :feedback="emailCodeFeedback"
      >
        <n-input-group>
          <n-input
            v-model:value="formEmailValue.code"
            placeholder="请输入验证码"
            :maxlength="6"
            @update:value="emailCodeError = ''"
          />
          <n-button
            type="primary"
            ghost
            @click="sendEmailCode"
            :disabled="emailIsCounting || emailSendLoading"
            :loading="emailSendLoading"
          >
            {{ emailSendLabel }}
          </n-button>
        </n-input-group>
      </n-form-item>
      <div>
        <n-space justify="end">
          <n-button @click="showEmailModal = false">取消</n-button>
          <n-button type="primary" :loading="formEmailBtnLoading" @click="formEmailSubmit">
            保存更新
          </n-button>
        </n-space>
      </div>
    </n-form>
  </n-modal>
</template>

<script lang="ts" setup>
  import { computed, onBeforeUnmount, onMounted, ref } from 'vue';
  import { useMessage } from 'naive-ui';
  import { useRouter, useRoute } from 'vue-router';
  import { useSendCode, isValidEmail, isValidMobile } from '@/hooks/common';
  import { adaModalWidth } from '@/utils/hotgo';
  import { aesEcb } from '@/utils/encrypt';
  import {
    updateMemberPwd,
    updateMemberMobile,
    updateMemberEmail,
    SendBindEmail,
    SendBindSms,
    getLoginSessions,
    kickLoginSession,
  } from '@/api/system/user';
  import { useUserStore } from '@/store/modules/user';
  import { useBindCodeFlow } from './useBindCodeFlow';

  interface LoginSessionItem {
    sessionId: string;
    loginAt: string;
    expireAt: string;
    ip: string;
    userAgent: string;
    current: boolean;
  }

  const sessions = ref<LoginSessionItem[]>([]);
  const sessionLoading = ref(false);
  const kickingToken = ref('');

  async function loadSessions() {
    sessionLoading.value = true;
    try {
      const res = await getLoginSessions();
      sessions.value = (res?.list || []) as LoginSessionItem[];
    } finally {
      sessionLoading.value = false;
    }
  }

  async function kickSession(sessionId: string) {
    kickingToken.value = sessionId;
    try {
      await kickLoginSession(sessionId);
      message.success('已踢出该设备');
      await loadSessions();
    } finally {
      kickingToken.value = '';
    }
  }

  function describeAgent(userAgent: string) {
    return userAgent || '未知设备';
  }

  function formatTime(value: string) {
    if (!value) return '-';
    return value.replace('T', ' ').slice(0, 19);
  }

  onMounted(() => {
    void loadSessions();
  });

  const userStore = useUserStore();
  const message = useMessage();
  const router = useRouter();
  const route = useRoute();
  const dialogWidth = computed(() => adaModalWidth(580));

  const showMobileModal = ref(false);
  const showEmailModal = ref(false);

  // 每个弹窗独立的发送交互；invalidate() 在目标变化/关窗/卸载时作废旧请求、停倒计时并清旧验证码。
  const {
    sendLabel: mobileSendLabel,
    isCounting: mobileIsCounting,
    loading: mobileSendLoading,
    activateSend: activateMobileSend,
    invalidate: invalidateMobileSend,
  } = useSendCode();
  const {
    sendLabel: emailSendLabel,
    isCounting: emailIsCounting,
    loading: emailSendLoading,
    activateSend: activateEmailSend,
    invalidate: invalidateEmailSend,
  } = useSendCode();

  // 目标令牌：发送与提交共用，响应返回时校验目标未变且弹窗未关。
  const mobileFlow = useBindCodeFlow(showMobileModal);
  const emailFlow = useBindCodeFlow(showEmailModal);

  // 修改密码
  const showModal = ref(false);
  const formRef: any = ref(null);
  const formValue = ref({ oldPassword: '', newPassword: '' });
  const passwordRules = {
    oldPassword: { required: true, message: '请输入当前密码', trigger: 'blur' },
    newPassword: { required: true, message: '请输入新密码', trigger: 'blur' },
  };
  const pwdSubmitting = ref(false);

  function openUpdatePassForm() {
    formValue.value.oldPassword = '';
    formValue.value.newPassword = '';
    showModal.value = true;
  }

  function formSubmit() {
    if (pwdSubmitting.value) return;
    formRef.value.validate((errors) => {
      if (errors) {
        message.error('请填写完整信息');
        return;
      }
      pwdSubmitting.value = true;
      updateMemberPwd({
        ...formValue.value,
        oldPassword: aesEcb.encrypt(formValue.value.oldPassword),
        newPassword: aesEcb.encrypt(formValue.value.newPassword),
      })
        .then(() => {
          message.success('密码已更新，请重新登录');
          showModal.value = false;
          userStore.clearSession();
          router
            .replace({ name: 'Login', query: { redirect: route.fullPath } })
            .finally(() => location.reload());
        })
        .catch((error) => {
          message.error(error?.message || '修改密码失败，请稍后重试');
        })
        .finally(() => {
          pwdSubmitting.value = false;
        });
    });
  }

  // 手机号绑定/换绑
  const formMobileBtnLoading = ref(false);
  const formMobileRef: any = ref(null);
  const mobileCodeError = ref('');
  const formMobileValue = ref({ mobile: '', code: '' });
  const mobileRules = {
    mobile: {
      required: true,
      message: '请输入11位大陆手机号',
      trigger: ['blur', 'input'],
      validator: (_rule, value: string, callback: (e?: Error) => void) => {
        if (!value) callback(new Error('请输入11位大陆手机号'));
        else if (!isValidMobile(value)) callback(new Error('请输入正确的手机号'));
        else callback();
      },
    },
    code: { required: true, message: '请输入短信验证码', trigger: ['blur', 'input'] },
  };
  const maskMobile = (value: string) => {
    const mobile = value.trim();
    return isValidMobile(mobile) ? `${mobile.slice(0, 3)}****${mobile.slice(-4)}` : '';
  };
  const mobileCodeFeedback = computed(() => {
    if (mobileCodeError.value) return mobileCodeError.value;
    if (isValidMobile(formMobileValue.value.mobile))
      return `接收号码：+86${maskMobile(formMobileValue.value.mobile)}`;
    return '填写新手机号后获取验证码';
  });

  function onMobileInput() {
    mobileCodeError.value = '';
    mobileFlow.targetChanged();
    invalidateMobileSend(() => {
      formMobileValue.value.code = '';
    });
  }

  function resetMobileModal() {
    mobileFlow.closed();
    formMobileValue.value.mobile = '';
    formMobileValue.value.code = '';
    mobileCodeError.value = '';
    invalidateMobileSend();
  }

  function onMobileModalShow(open: boolean) {
    if (!open) resetMobileModal();
  }

  function openUpdateMobileForm() {
    resetMobileModal();
    mobileFlow.opened();
  }

  async function sendMobileCode() {
    mobileCodeError.value = '';
    const mobile = formMobileValue.value.mobile.trim();
    if (!isValidMobile(mobile)) {
      mobileCodeError.value = '请输入正确的手机号';
      return;
    }
    if (mobile === (userStore.info?.mobile || '')) {
      mobileCodeError.value = '新旧手机号不能一样';
      return;
    }
    // hook 内部校验请求是否仍为当前目标；失效时静默返回，不弹 toast、不启倒计时。
    const result = await activateMobileSend(SendBindSms({ mobile }), {
      notify: false,
      onStale: () => {
        formMobileValue.value.code = '';
      },
    });
    if (result.stale || !result.ok) {
      if (!result.stale) mobileCodeError.value = result.message || '验证码发送失败，请稍后重试';
      return;
    }
    message.success('验证码已发送，请注意查收');
  }

  function formMobileSubmit() {
    if (formMobileBtnLoading.value) return;
    formMobileRef.value.validate((errors) => {
      if (errors) {
        message.error('请填写完整信息');
        return;
      }
      const token = mobileFlow.token.value;
      const mobile = formMobileValue.value.mobile.trim();
      formMobileBtnLoading.value = true;
      updateMemberMobile({ mobile, code: formMobileValue.value.code.trim() })
        .then(() => {
          if (!mobileFlow.isCurrent(token)) return;
          message.success('更新成功');
          showMobileModal.value = false;
          void userStore.GetInfo();
        })
        .catch((error) => {
          if (!mobileFlow.isCurrent(token)) return;
          mobileCodeError.value = error?.message || '更新失败，请检查验证码';
        })
        .finally(() => {
          formMobileBtnLoading.value = false;
        });
    });
  }

  // 邮箱绑定/换绑
  const formEmailBtnLoading = ref(false);
  const formEmailRef: any = ref(null);
  const emailCodeError = ref('');
  const formEmailValue = ref({ email: '', code: '' });
  const emailRules = {
    email: {
      required: true,
      message: '请输入正确的邮箱地址',
      trigger: ['blur', 'input'],
      validator: (_rule, value: string, callback: (e?: Error) => void) => {
        if (!value) callback(new Error('请输入新邮箱'));
        else if (!isValidEmail(value)) callback(new Error('请输入正确的邮箱地址'));
        else callback();
      },
    },
    code: { required: true, message: '请输入邮箱验证码', trigger: ['blur', 'input'] },
  };
  const maskEmail = (value: string) => {
    const email = value.trim();
    if (!isValidEmail(email)) return '';
    const at = email.indexOf('@');
    return `${email.slice(0, 1)}***${email.slice(at)}`;
  };
  const emailCodeFeedback = computed(() => {
    if (emailCodeError.value) return emailCodeError.value;
    if (isValidEmail(formEmailValue.value.email))
      return `接收邮箱：${maskEmail(formEmailValue.value.email)}`;
    return '填写新邮箱后获取验证码';
  });

  function onEmailInput() {
    emailCodeError.value = '';
    emailFlow.targetChanged();
    invalidateEmailSend(() => {
      formEmailValue.value.code = '';
    });
  }

  function resetEmailModal() {
    emailFlow.closed();
    formEmailValue.value.email = '';
    formEmailValue.value.code = '';
    emailCodeError.value = '';
    invalidateEmailSend();
  }

  function onEmailModalShow(open: boolean) {
    if (!open) resetEmailModal();
  }

  function openUpdateEmailForm() {
    resetEmailModal();
    emailFlow.opened();
  }

  async function sendEmailCode() {
    emailCodeError.value = '';
    const email = formEmailValue.value.email.trim();
    if (!isValidEmail(email)) {
      emailCodeError.value = '请输入正确的邮箱地址';
      return;
    }
    if (email.toLowerCase() === (userStore.info?.email || '').toLowerCase()) {
      emailCodeError.value = '新旧邮箱不能一样';
      return;
    }
    const result = await activateEmailSend(SendBindEmail({ email }), {
      notify: false,
      onStale: () => {
        formEmailValue.value.code = '';
      },
    });
    if (result.stale || !result.ok) {
      if (!result.stale) emailCodeError.value = result.message || '验证码发送失败，请稍后重试';
      return;
    }
    message.success('验证码已发送，请注意查收');
  }

  function formEmailSubmit() {
    if (formEmailBtnLoading.value) return;
    formEmailRef.value.validate((errors) => {
      if (errors) {
        message.error('请填写完整信息');
        return;
      }
      const token = emailFlow.token.value;
      const email = formEmailValue.value.email.trim();
      formEmailBtnLoading.value = true;
      updateMemberEmail({ email, code: formEmailValue.value.code.trim() })
        .then(() => {
          if (!emailFlow.isCurrent(token)) return;
          message.success('更新成功');
          showEmailModal.value = false;
          void userStore.GetInfo();
        })
        .catch((error) => {
          if (!emailFlow.isCurrent(token)) return;
          emailCodeError.value = error?.message || '更新失败，请检查验证码';
        })
        .finally(() => {
          formEmailBtnLoading.value = false;
        });
    });
  }

  onBeforeUnmount(() => {
    // 卸载后迟到的发送/提交响应不再修改界面状态。
    mobileFlow.closed();
    emailFlow.closed();
    invalidateMobileSend();
    invalidateEmailSend();
  });
</script>
