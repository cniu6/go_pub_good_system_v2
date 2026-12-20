<template>
  <div>
    <n-spin :show="show" description="请稍候...">
      <n-form :label-width="100" :model="formValue" ref="formRef">
        <n-divider title-placement="left">开关配置</n-divider>
        <n-form-item label="登录验证码开关" path="loginCaptchaSwitch">
          <n-radio-group v-model:value="formValue.loginCaptchaSwitch" name="loginCaptchaSwitch">
            <n-space>
              <n-radio :value="1">开启</n-radio>
              <n-radio :value="2">关闭</n-radio>
            </n-space>
          </n-radio-group>
        </n-form-item>

        <n-form-item label="验证码方式" path="loginCaptchaType">
          <n-radio-group v-model:value="formValue.loginCaptchaType" name="loginCaptchaType">
            <n-space>
              <n-radio :value="1">字符</n-radio>
              <n-radio :value="2">算数</n-radio>
              <n-radio :value="3">极验</n-radio>
            </n-space>
          </n-radio-group>
        </n-form-item>

        <template v-if="formValue.loginCaptchaType === 3">
          <n-form-item label="极验验证ID" path="loginGeetestId">
            <n-input
              v-model:value="formValue.loginGeetestId"
              placeholder="极验 GT4 后台的 Captcha ID"
            />
          </n-form-item>
          <n-form-item label="极验验证密钥" path="loginGeetestKey">
            <n-input
              v-model:value="formValue.loginGeetestKey"
              type="password"
              show-password-on="click"
              placeholder="极验 GT4 后台的 Captcha Key"
            />
            <template #feedback>仅服务端使用，不会下发到前端</template>
          </n-form-item>
        </template>

        <n-form-item label="注册开关" path="loginRegisterSwitch">
          <n-radio-group v-model:value="formValue.loginRegisterSwitch" name="cashSwitch">
            <n-space>
              <n-radio :value="1">开启</n-radio>
              <n-radio :value="2">关闭</n-radio>
            </n-space>
          </n-radio-group>
        </n-form-item>

        <n-form-item label="强制邀请" path="loginForceInvite">
          <n-radio-group v-model:value="formValue.loginForceInvite" name="loginForceInvite">
            <n-space>
              <n-radio :value="1">开启</n-radio>
              <n-radio :value="2">关闭</n-radio>
            </n-space>
          </n-radio-group>
          <template #feedback>
            用户通过注册页面发起注册时是否必须填写邀请信息，用于上下级关系绑定</template
          >
        </n-form-item>

        <n-form-item label="自动获取openId" path="loginAutoOpenId">
          <n-radio-group v-model:value="formValue.loginAutoOpenId" name="loginAutoOpenId">
            <n-space>
              <n-radio :value="1">开启</n-radio>
              <n-radio :value="2">关闭</n-radio>
            </n-space>
          </n-radio-group>
          <template #feedback>
            在微信内登录后台时，自动获取当前登录人的openid（如开启需要配置微信公众号参数）</template
          >
        </n-form-item>

        <n-divider title-placement="left">注册默认信息配置</n-divider>
        <n-form-item label="默认注册头像" path="loginAvatar">
          <FileChooser v-model:value="formValue.loginAvatar" file-type="image" />
        </n-form-item>

        <n-form-item label="默认注册角色" path="loginRoleId">
          <n-tree-select
            key-field="id"
            :options="options.role"
            v-model:value="formValue.loginRoleId"
            :default-expand-all="true"
          />
        </n-form-item>

        <n-form-item label="默认注册部门" path="loginDeptId">
          <n-tree-select
            key-field="id"
            :options="options.dept"
            v-model:value="formValue.loginDeptId"
            :default-expand-all="true"
          />
        </n-form-item>

        <n-form-item label="默认注册岗位（非必选）" path="loginPostIds">
          <n-select v-model:value="formValue.loginPostIds" multiple :options="options.post" />
        </n-form-item>

        <n-divider title-placement="left">协议配置</n-divider>
        <n-form-item label="用户协议" path="loginProtocol">
          <Editor
            style="height: 320px"
            v-model:value="formValue.loginProtocol"
            id="loginProtocol"
          />
        </n-form-item>

        <n-form-item label="隐私权政策" path="loginPolicy">
          <Editor style="height: 320px" v-model:value="formValue.loginPolicy" id="loginPolicy" />
        </n-form-item>

        <div>
          <n-space>
            <n-button type="primary" @click="formSubmit">保存更新</n-button>
          </n-space>
        </div>
        <n-divider title-placement="left">登录会话</n-divider>
        <n-form-item label="登录模式" path="loginMultiLogin">
          <n-radio-group v-model:value="formValue.loginMultiLogin" name="loginMultiLogin">
            <n-space>
              <n-radio :value="1">允许多端登录</n-radio>
              <n-radio :value="2">仅允许单端登录</n-radio>
            </n-space>
          </n-radio-group>
          <template #feedback>
            多端登录时可在“个人中心 - 账号安全”查看并踢出在线设备；单端登录时新登录会顶掉旧登录。
            修改密码会立即让该账号的旧令牌失效。
          </template>
        </n-form-item>
      </n-form>
    </n-spin>
  </div>
</template>

<script lang="ts" setup>
  import { onMounted, ref } from 'vue';
  import { useMessage } from 'naive-ui';
  import { getConfig, updateConfig } from '@/api/sys/config';
  import Editor from '@/components/Editor/editor.vue';
  import FileChooser from '@/components/FileChooser/index.vue';
  import { getDeptOption } from '@/api/org/dept';
  import { getRoleOption } from '@/api/system/role';
  import { getPostOption } from '@/api/org/post';
  import { storage } from '@/utils/Storage';
  import { ACCESS_TOKEN, CURRENT_DICT, CURRENT_USER, TABS_ROUTES } from '@/store/mutation-types';

  const message = useMessage();
  const formRef: any = ref(null);
  const group = ref('login');
  const show = ref(false);
  const originalMode = ref(1);

  function normalizeLoginMode(value: unknown) {
    if (
      value === true ||
      value === 1 ||
      value === '1' ||
      value === 'true' ||
      value === 'True' ||
      value === 'TRUE'
    ) {
      return 1;
    }
    if (
      value === false ||
      value === 2 ||
      value === '2' ||
      value === 'false' ||
      value === 'False' ||
      value === 'FALSE'
    ) {
      return 2;
    }
    return 1;
  }

  const formValue = ref({
    loginRegisterSwitch: 1,
    loginCaptchaSwitch: 1,
    loginCaptchaType: 1, // 1: 'str' 2: 'numMath' 3: 'geetest'
    loginGeetestId: '',
    loginGeetestKey: '',
    loginForceInvite: 2,
    loginAutoOpenId: 2,
    loginAvatar: '',
    loginProtocol: '',
    loginPolicy: '',
    loginRoleId: null,
    loginDeptId: null,
    loginPostIds: [],
    loginMultiLogin: 1,
  });

  const options = ref<any>({
    role: [],
    roleTabs: [{ id: -1, name: '全部' }],
    dept: [],
    post: [],
  });

  async function loadOptions() {
    const dept = await getDeptOption();
    if (dept.list !== undefined) {
      options.value.dept = dept.list;
    }

    const role = await getRoleOption();
    if (role.list !== undefined) {
      options.value.role = role.list;
      treeDataToCompressed(role.list);
    }

    const post = await getPostOption();
    if (post.list !== undefined && post.list.length > 0) {
      for (let i = 0; i < post.list.length; i++) {
        post.list[i].label = post.list[i].name;
        post.list[i].value = post.list[i].id;
      }
      options.value.post = post.list;
    }
  }

  function treeDataToCompressed(source) {
    for (const i in source) {
      options.value.roleTabs.push(source[i]);
      if (source[i].children && source[i].children.length > 0) {
        treeDataToCompressed(source[i].children);
      } // 子级递归
    }

    return options.value.roleTabs;
  }

  function formSubmit() {
    formRef.value.validate((errors) => {
      if (!errors) {
        // 极验模式下缺密钥会导致所有人无法登录，保存前拦截
        if (
          formValue.value.loginCaptchaType === 3 &&
          (!formValue.value.loginGeetestId || !formValue.value.loginGeetestKey)
        ) {
          message.error('验证码方式为极验时，必须填写极验验证ID和密钥，否则将无法登录');
          return;
        }
        const modeChanged =
          normalizeLoginMode(formValue.value.loginMultiLogin) !== originalMode.value;
        updateConfig({ group: group.value, list: formValue.value })
          .then((res) => {
            if (modeChanged) {
              if (res?.revocationPending) {
                message.warning('登录模式已保存，但旧会话撤销仍待服务端补偿；旧会话可能短暂有效，请稍后再核对登录设备');
              } else {
                message.success('更新成功，登录模式已变更，旧会话已撤销');
              }
              // 当前浏览器先清理本地态；服务端撤销结果由响应标记区分是否仍待补偿。
              storage.remove(ACCESS_TOKEN);
              storage.remove(CURRENT_USER);
              storage.remove(CURRENT_DICT);
              storage.remove(TABS_ROUTES);
              setTimeout(() => location.reload(), 800);
              return;
            }
            message.success('更新成功');
            load();
          })
          .catch((error) => {
            message.error(error.toString());
          });
      } else {
        message.error('验证失败，请填写完整信息');
      }
    });
  }

  function load() {
    show.value = true;
    getConfig({ group: group.value })
      .then((res) => {
        formValue.value = res.list;
        originalMode.value = normalizeLoginMode(res.list?.loginMultiLogin);
      })
      .finally(() => {
        show.value = false;
      });
  }

  onMounted(async () => {
    load();
    await loadOptions();
  });
</script>
