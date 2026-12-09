<template>
  <n-modal
    v-model:show="visible"
    preset="card"
    :title="memberName ? `${memberName} - 登录设备` : '登录设备'"
    :style="{ width: dialogWidth }"
    :mask-closable="false"
  >
    <n-spin :show="loading" description="正在加载登录设备...">
      <n-empty v-if="sessions.length === 0" description="当前没有在线设备" />
      <n-space v-else vertical>
        <n-card v-for="item in sessions" :key="item.sessionId" size="small">
          <n-space justify="space-between" align="center">
            <n-space vertical :size="2">
              <n-text>{{ item.ip || '未知 IP' }} {{ item.current ? '（当前设备）' : '' }}</n-text>
              <n-text depth="3">{{ item.userAgent || '未知设备' }}</n-text>
              <n-text depth="3">登录时间：{{ formatTime(item.loginAt) }}</n-text>
              <n-text depth="3">有效期至：{{ formatTime(item.expireAt) }}</n-text>
            </n-space>
            <n-button
              type="error"
              text
              :disabled="item.current"
              :loading="kickingSessionId === item.sessionId"
              @click="kick(item.sessionId)"
            >
              {{ item.current ? '当前设备' : '踢出' }}
            </n-button>
          </n-space>
        </n-card>
      </n-space>
    </n-spin>

    <template #footer>
      <n-space justify="end">
        <n-button @click="load">刷新</n-button>
        <n-button @click="visible = false">关闭</n-button>
      </n-space>
    </template>
  </n-modal>
</template>

<script lang="ts" setup>
  import { computed, ref, watch } from 'vue';
  import { useMessage } from 'naive-ui';
  import { getLoginSessions, kickLoginSession } from '@/api/system/user';
  import { adaModalWidth } from '@/utils/hotgo';

  interface LoginSessionItem {
    sessionId: string;
    loginAt: string;
    expireAt: string;
    ip: string;
    userAgent: string;
    current: boolean;
  }

  interface Props {
    showModal: boolean;
    memberId: number;
    memberName?: string;
  }

  const props = defineProps<Props>();
  const emit = defineEmits(['update-show-modal']);
  const message = useMessage();
  const loading = ref(false);
  const kickingSessionId = ref('');
  const sessions = ref<LoginSessionItem[]>([]);
  const dialogWidth = computed(() => adaModalWidth(720));

  const visible = computed({
    get: () => props.showModal,
    set: (value) => emit('update-show-modal', value),
  });

  watch(
    () => props.showModal,
    (show) => {
      if (show && props.memberId > 0) load();
    }
  );

  async function load() {
    loading.value = true;
    try {
      const res = await getLoginSessions(props.memberId);
      sessions.value = (res?.list || []) as LoginSessionItem[];
    } finally {
      loading.value = false;
    }
  }

  async function kick(sessionId: string) {
    kickingSessionId.value = sessionId;
    try {
      await kickLoginSession(sessionId, props.memberId);
      message.success('设备已踢出');
      await load();
    } finally {
      kickingSessionId.value = '';
    }
  }

  function formatTime(value: string) {
    if (!value) return '-';
    return value.replace('T', ' ').slice(0, 19);
  }
</script>
