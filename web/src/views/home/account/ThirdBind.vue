<template>
  <n-grid cols="1" responsive="screen" class="-mt-5">
    <n-grid-item>
      <n-list>
        <n-list-item>
          <template #suffix>
            <n-button size="small" :disabled="true">暂未开放</n-button>
          </template>
          <n-thing title="绑定微信">
            <template #description>
              <span class="text-gray-400">第三方账号绑定暂未开放</span>
            </template>
          </n-thing>
        </n-list-item>
        <n-list-item>
          <template #suffix>
            <n-button size="small" :disabled="true">暂未开放</n-button>
          </template>
          <n-thing title="绑定抖音">
            <template #description>
              <span class="text-gray-400">第三方账号绑定暂未开放</span>
            </template>
          </n-thing>
        </n-list-item>
      </n-list>
    </n-grid-item>
  </n-grid>
</template>

<script lang="ts" setup>
  // 第三方绑定（微信/抖音）尚未开放，保留原有两项入口占位，禁止复用手机号/密码弹窗。
</script>
