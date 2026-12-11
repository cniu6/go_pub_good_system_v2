<template>
  <n-card :bordered="false" class="proCard rate-limit-page" title="访问限速">
    <template #header-extra>
      <div class="page-actions">
        <n-tag v-if="dataLoaded" :type="hasChanges ? 'warning' : 'success'" size="small">
          版本 {{ snapshot.revision }}{{ hasChanges ? '，有未保存修改' : '，已同步' }}
        </n-tag>
        <n-tag v-else type="default" size="small">尚未加载</n-tag>
        <n-button :disabled="busy" @click="reloadLatest">重新加载</n-button>
        <n-button
          type="primary"
          :loading="saving"
          :disabled="editDisabled || !dataLoaded || !hasChanges"
          @click="saveAll"
        >
          保存全部
        </n-button>
      </div>
    </template>

    <div class="rate-limit-layout">
      <n-alert v-if="loadError" type="error" title="读取配置失败" :show-icon="true">
        <div class="alert-content">
          <span>{{ loadError }}</span>
          <n-button size="small" :disabled="busy" @click="loadSnapshot">重新加载</n-button>
        </div>
      </n-alert>

      <n-alert
        v-if="saveError"
        :type="saveConflict ? 'warning' : 'error'"
        :title="saveConflict ? '配置版本冲突' : '保存失败'"
        :show-icon="true"
      >
        <div class="alert-content">
          <span>{{ saveError }}</span>
          <n-button size="small" :disabled="busy" @click="reloadLatest">重新加载最新配置</n-button>
        </div>
      </n-alert>

      <n-alert v-if="dataLoaded && !canSave" type="info"> 当前账号仅可查看访问限速配置。 </n-alert>

      <n-alert v-if="hasChanges" type="warning" title="存在未保存的修改" :show-icon="true">
        当前页面只更新本地草稿；点击「保存全部」才会提交整份访问限速快照。
      </n-alert>

      <n-spin :show="loading" description="正在读取访问限速配置…">
        <template v-if="dataLoaded">
          <div class="rate-limit-content">
            <n-grid cols="1 s:1 m:2" x-gap="16" y-gap="16">
              <n-gi>
                <n-card size="small" title="全局设置">
                  <n-form :model="snapshot" label-placement="top">
                    <n-grid cols="1 s:1 m:2" x-gap="16">
                      <n-gi>
                        <n-form-item label="应用限速开关">
                          <n-space align="center">
                            <n-switch v-model:value="effectiveEnabled" :disabled="editDisabled" />
                            <n-button
                              v-if="snapshot.settings.enabled !== null"
                              text
                              type="primary"
                              :disabled="editDisabled"
                              @click="snapshot.settings.enabled = null"
                            >
                              恢复部署默认
                            </n-button>
                          </n-space>
                          <template #feedback>
                            {{
                              snapshot.settings.enabled === null ? '继承部署默认。' : '后台覆盖。'
                            }}关闭后全局暂停限速。
                          </template>
                        </n-form-item>
                      </n-gi>
                      <n-gi>
                        <n-form-item label="可信代理">
                          <n-space align="center">
                            <n-dynamic-tags
                              v-model:value="effectiveTrustedProxies"
                              :disabled="editDisabled"
                            />
                            <n-button
                              v-if="snapshot.settings.trustedProxies !== null"
                              text
                              type="primary"
                              :disabled="editDisabled"
                              @click="snapshot.settings.trustedProxies = null"
                            >
                              恢复部署默认
                            </n-button>
                          </n-space>
                          <template #feedback>
                            支持 IP / CIDR。{{
                              snapshot.settings.trustedProxies === null
                                ? '当前继承部署默认。'
                                : '列表为空时不信任任何代理。'
                            }}
                          </template>
                        </n-form-item>
                      </n-gi>
                    </n-grid>
                  </n-form>
                </n-card>
              </n-gi>

              <n-gi>
                <n-card size="small" title="YAML 默认（只读）">
                  <p class="card-hint">此处展示部署配置提供的应用默认额度，不会被本页覆盖。</p>
                  <BasicTable
                    v-if="defaultRows.length"
                    :columns="defaultColumns"
                    :data-source="defaultRows"
                    :row-key="defaultRowKey"
                    :pagination="false"
                    :flex-height="false"
                    :resize-height-offset="-10000"
                  />
                  <n-empty v-else size="small" description="服务端未返回 YAML 默认额度" />
                </n-card>
              </n-gi>
            </n-grid>

            <n-card size="small" title="YAML 接口与档位默认（只读）">
              <n-grid cols="1 s:1 m:2" x-gap="16" y-gap="16">
                <n-gi>
                  <h3 class="read-only-title">接口默认规则</h3>
                  <BasicTable
                    v-if="snapshot.defaultRules.length"
                    :columns="defaultRuleColumns"
                    :data-source="snapshot.defaultRules"
                    :row-key="defaultRuleRowKey"
                    :pagination="false"
                    :flex-height="false"
                    :resize-height-offset="-10000"
                    :scroll-x="820"
                  />
                  <n-empty v-else size="small" description="未配置 YAML 接口规则" />
                </n-gi>
                <n-gi>
                  <h3 class="read-only-title">档位默认</h3>
                  <BasicTable
                    v-if="snapshot.defaultTiers.length"
                    :columns="defaultTierColumns"
                    :data-source="snapshot.defaultTiers"
                    :row-key="defaultTierRowKey"
                    :pagination="false"
                    :flex-height="false"
                    :resize-height-offset="-10000"
                    :scroll-x="520"
                  />
                  <n-empty v-else size="small" description="未配置 YAML 档位" />
                </n-gi>
              </n-grid>
            </n-card>

            <n-card size="small" title="聚合统计">
              <BasicTable
                v-if="snapshot.stats.length"
                :columns="statsColumns"
                :data-source="snapshot.stats"
                :row-key="statRowKey"
                :pagination="false"
                :flex-height="false"
                :resize-height-offset="-10000"
              />
              <n-empty v-else size="small" description="暂无聚合统计数据" />
            </n-card>

            <n-card size="small" class="management-card">
              <n-tabs v-model:value="activeSection" type="line" animated>
                <n-tab-pane name="rules" tab="接口规则">
                  <section class="management-section">
                    <div class="section-heading">
                      <div>
                        <h2>接口规则</h2>
                        <p>按应用、HTTP 方法和精确路径配置 IP 限速；路径需以「/」开头。</p>
                      </div>
                      <n-button type="primary" :disabled="editDisabled" @click="openEditor('rule')">
                        新增接口规则
                      </n-button>
                    </div>
                    <BasicTable
                      v-if="snapshot.rules.length"
                      :columns="ruleColumns"
                      :data-source="snapshot.rules"
                      :row-key="ruleRowKey"
                      :actionColumn="ruleActionColumn"
                      :pagination="false"
                      :flex-height="false"
                      :resize-height-offset="-10000"
                      :scroll-x="1200"
                    />
                    <n-empty v-else size="small" description="暂无接口规则">
                      <template #extra>
                        <n-button
                          type="primary"
                          :disabled="editDisabled"
                          @click="openEditor('rule')"
                        >
                          新增第一条规则
                        </n-button>
                      </template>
                    </n-empty>
                  </section>
                </n-tab-pane>

                <n-tab-pane name="tiers" tab="限速档位">
                  <section class="management-section">
                    <div class="section-heading">
                      <div>
                        <h2>限速档位</h2>
                        <p>设置管理员身份桶的通用速率、突发值和超管专用属性。</p>
                      </div>
                      <n-button type="primary" :disabled="editDisabled" @click="openEditor('tier')">
                        新增档位
                      </n-button>
                    </div>
                    <BasicTable
                      v-if="snapshot.tiers.length"
                      :columns="tierColumns"
                      :data-source="snapshot.tiers"
                      :row-key="tierRowKey"
                      :actionColumn="tierActionColumn"
                      :pagination="false"
                      :flex-height="false"
                      :resize-height-offset="-10000"
                      :scroll-x="900"
                    />
                    <n-empty v-else size="small" description="暂无限速档位">
                      <template #extra>
                        <n-button
                          type="primary"
                          :disabled="editDisabled"
                          @click="openEditor('tier')"
                        >
                          新增第一个档位
                        </n-button>
                      </template>
                    </n-empty>
                  </section>

                  <n-divider />

                  <section class="management-section">
                    <div class="section-heading">
                      <div>
                        <h2>档位接口覆盖</h2>
                        <p>为单个档位和接口配置身份桶额度，未覆盖字段按服务端优先级继承。</p>
                      </div>
                      <n-button
                        type="primary"
                        :disabled="busy || tierOptions.length === 0"
                        @click="openEditor('tierRule')"
                      >
                        新增接口覆盖
                      </n-button>
                    </div>
                    <n-alert v-if="tierOptions.length === 0" type="info" :show-icon="true">
                      请先新增限速档位，再配置档位接口覆盖。
                    </n-alert>
                    <BasicTable
                      v-else-if="snapshot.tierRules.length"
                      :columns="tierRuleColumns"
                      :data-source="snapshot.tierRules"
                      :row-key="tierRuleRowKey"
                      :actionColumn="tierRuleActionColumn"
                      :pagination="false"
                      :flex-height="false"
                      :resize-height-offset="-10000"
                      :scroll-x="1260"
                    />
                    <n-empty v-else size="small" description="暂无档位接口覆盖">
                      <template #extra>
                        <n-button
                          type="primary"
                          :disabled="editDisabled"
                          @click="openEditor('tierRule')"
                        >
                          新增第一条接口覆盖
                        </n-button>
                      </template>
                    </n-empty>
                  </section>
                </n-tab-pane>

                <n-tab-pane name="roles" tab="角色绑定">
                  <section class="management-section">
                    <div class="section-heading">
                      <div>
                        <h2>角色绑定</h2>
                        <p>角色只用于选择限速档位，不改变现有角色权限。</p>
                      </div>
                      <n-button
                        type="primary"
                        :disabled="busy || tierOptions.length === 0"
                        @click="openEditor('roleBinding')"
                      >
                        新增角色绑定
                      </n-button>
                    </div>
                    <n-alert v-if="tierOptions.length === 0" type="info" :show-icon="true">
                      请先新增限速档位，再绑定角色。
                    </n-alert>
                    <BasicTable
                      v-else-if="snapshot.roleBindings.length"
                      :columns="roleBindingColumns"
                      :data-source="snapshot.roleBindings"
                      :row-key="roleBindingRowKey"
                      :actionColumn="roleBindingActionColumn"
                      :pagination="false"
                      :flex-height="false"
                      :resize-height-offset="-10000"
                      :scroll-x="700"
                    />
                    <n-empty v-else size="small" description="暂无角色绑定">
                      <template #extra>
                        <n-button
                          type="primary"
                          :disabled="busy"
                          @click="openEditor('roleBinding')"
                        >
                          新增第一个角色绑定
                        </n-button>
                      </template>
                    </n-empty>
                  </section>
                </n-tab-pane>

                <n-tab-pane name="members" tab="账号覆盖">
                  <section class="management-section">
                    <div class="section-heading">
                      <div>
                        <h2>账号覆盖</h2>
                        <p>按管理员账号 ID 指定限速档位；账号覆盖优先于角色绑定。</p>
                      </div>
                      <n-button
                        type="primary"
                        :disabled="busy || tierOptions.length === 0"
                        @click="openEditor('memberBinding')"
                      >
                        新增账号覆盖
                      </n-button>
                    </div>
                    <n-alert v-if="tierOptions.length === 0" type="info" :show-icon="true">
                      请先新增限速档位，再配置账号覆盖。
                    </n-alert>
                    <BasicTable
                      v-else-if="snapshot.memberBindings.length"
                      :columns="memberBindingColumns"
                      :data-source="snapshot.memberBindings"
                      :row-key="memberBindingRowKey"
                      :actionColumn="memberBindingActionColumn"
                      :pagination="false"
                      :flex-height="false"
                      :resize-height-offset="-10000"
                      :scroll-x="700"
                    />
                    <n-empty v-else size="small" description="暂无账号覆盖">
                      <template #extra>
                        <n-button
                          type="primary"
                          :disabled="busy"
                          @click="openEditor('memberBinding')"
                        >
                          新增第一个账号覆盖
                        </n-button>
                      </template>
                    </n-empty>
                  </section>
                </n-tab-pane>
              </n-tabs>
            </n-card>
          </div>
        </template>

        <n-empty v-else-if="!loading" description="尚未加载访问限速配置">
          <template #extra>
            <n-button type="primary" @click="loadSnapshot">重新加载</n-button>
          </template>
        </n-empty>
      </n-spin>
    </div>
  </n-card>

  <n-modal
    v-model:show="editorVisible"
    preset="dialog"
    :title="editorTitle"
    :mask-closable="false"
    class="rate-limit-modal"
  >
    <n-form
      ref="editorFormRef"
      :model="editorForm"
      :rules="editorRules"
      label-placement="top"
      class="editor-form"
    >
      <n-grid cols="1 s:1 m:2" x-gap="16">
        <template v-if="editorKind === 'rule'">
          <n-gi>
            <n-form-item label="应用标识" path="app">
              <n-input v-model:value="editorForm.app" placeholder="例如 admin 或 api" />
            </n-form-item>
          </n-gi>
          <n-gi>
            <n-form-item label="HTTP 方法" path="method">
              <n-input v-model:value="editorForm.method" placeholder="例如 GET" />
            </n-form-item>
          </n-gi>
          <n-gi :span="2">
            <n-form-item label="接口精确路径" path="path">
              <n-input v-model:value="editorForm.path" placeholder="例如 /site/accountLogin" />
              <template #feedback>
                必须以「/」开头；不支持前缀或通配符匹配，IP 速率和突发可同时留空继承应用默认。
              </template>
            </n-form-item>
          </n-gi>
          <n-gi>
            <n-form-item label="IP 速率（次/秒）" path="ipRate">
              <n-input-number
                v-model:value="editorForm.ipRate"
                :min="0.001"
                :step="0.1"
                :precision="2"
                clearable
                class="full-width"
              />
            </n-form-item>
          </n-gi>
          <n-gi>
            <n-form-item label="IP 突发容量" path="ipBurst">
              <n-input-number
                v-model:value="editorForm.ipBurst"
                :min="1"
                :step="1"
                :precision="0"
                clearable
                class="full-width"
              />
            </n-form-item>
          </n-gi>
          <n-gi :span="2">
            <n-form-item label="共享桶组（可选）" path="bucketGroup">
              <n-input v-model:value="editorForm.bucketGroup" placeholder="留空时按接口独立计数" />
            </n-form-item>
          </n-gi>
          <n-gi>
            <n-form-item label="规则状态" path="enabled">
              <n-switch v-model:value="editorForm.enabled" />
            </n-form-item>
          </n-gi>
        </template>

        <template v-else-if="editorKind === 'tier'">
          <n-gi>
            <n-form-item label="档位标识" path="key">
              <n-input
                v-model:value="editorForm.key"
                :disabled="editorIndex >= 0"
                placeholder="请输入唯一档位标识"
              />
              <template #feedback>编辑时标识不可变，以免破坏现有档位引用。</template>
            </n-form-item>
          </n-gi>
          <n-gi>
            <n-form-item label="档位名称" path="name">
              <n-input v-model:value="editorForm.name" placeholder="请输入档位名称" />
            </n-form-item>
          </n-gi>
          <n-gi>
            <n-form-item label="通用速率（次/秒）" path="rate">
              <n-input-number
                v-model:value="editorForm.rate"
                :min="0.001"
                :step="0.1"
                :precision="2"
                clearable
                class="full-width"
              />
            </n-form-item>
          </n-gi>
          <n-gi>
            <n-form-item label="通用突发容量" path="burst">
              <n-input-number
                v-model:value="editorForm.burst"
                :min="1"
                :step="1"
                :precision="0"
                clearable
                class="full-width"
              />
            </n-form-item>
          </n-gi>
          <n-gi :span="2">
            <n-form-item label="超管专用档位" path="superAdmin">
              <n-switch v-model:value="editorForm.superAdmin" />
            </n-form-item>
          </n-gi>
        </template>

        <template v-else-if="editorKind === 'tierRule'">
          <n-gi :span="2">
            <n-form-item label="限速档位" path="tierKey">
              <n-select
                v-model:value="editorForm.tierKey"
                :options="tierOptions"
                filterable
                clearable
                placeholder="请选择档位"
              />
            </n-form-item>
          </n-gi>
          <n-gi>
            <n-form-item label="应用标识" path="app">
              <n-input v-model:value="editorForm.app" placeholder="管理员身份档位仅支持 admin" />
            </n-form-item>
          </n-gi>
          <n-gi>
            <n-form-item label="HTTP 方法" path="method">
              <n-input v-model:value="editorForm.method" placeholder="例如 GET" />
            </n-form-item>
          </n-gi>
          <n-gi :span="2">
            <n-form-item label="接口精确路径" path="path">
              <n-input v-model:value="editorForm.path" placeholder="例如 /site/accountLogin" />
            </n-form-item>
          </n-gi>
          <n-gi>
            <n-form-item label="身份速率（次/秒，可留空继承）" path="rate">
              <n-input-number
                v-model:value="editorForm.rate"
                :min="0.001"
                :step="0.1"
                :precision="2"
                clearable
                class="full-width"
              />
            </n-form-item>
          </n-gi>
          <n-gi>
            <n-form-item label="身份突发容量（可留空继承）" path="burst">
              <n-input-number
                v-model:value="editorForm.burst"
                :min="1"
                :step="1"
                :precision="0"
                clearable
                class="full-width"
              />
            </n-form-item>
          </n-gi>
        </template>

        <template v-else-if="editorKind === 'roleBinding'">
          <n-gi>
            <n-form-item label="角色 ID" path="roleId">
              <n-input-number
                v-model:value="editorForm.roleId"
                :min="1"
                :step="1"
                :precision="0"
                clearable
                class="full-width"
              />
            </n-form-item>
          </n-gi>
          <n-gi>
            <n-form-item label="限速档位" path="tierKey">
              <n-select
                v-model:value="editorForm.tierKey"
                :options="tierOptions"
                filterable
                clearable
                placeholder="请选择档位"
              />
            </n-form-item>
          </n-gi>
        </template>

        <template v-else-if="editorKind === 'memberBinding'">
          <n-gi>
            <n-form-item label="管理员账号 ID" path="memberId">
              <n-input-number
                v-model:value="editorForm.memberId"
                :min="1"
                :step="1"
                :precision="0"
                clearable
                class="full-width"
              />
            </n-form-item>
          </n-gi>
          <n-gi>
            <n-form-item label="限速档位" path="tierKey">
              <n-select
                v-model:value="editorForm.tierKey"
                :options="tierOptions"
                filterable
                clearable
                placeholder="请选择档位"
              />
            </n-form-item>
          </n-gi>
        </template>
      </n-grid>
    </n-form>
    <p class="editor-hint">
      此处只修改本地快照；完成后还需点击页面顶部「保存全部」提交。档位接口覆盖可逐字段留空继承；两个字段都留空时会移除本接口覆盖并回退到档位和
      YAML 默认。
    </p>
    <template #action>
      <n-space>
        <n-button @click="editorVisible = false">取消</n-button>
        <n-button type="primary" :disabled="editDisabled" @click="submitEditor">加入快照</n-button>
      </n-space>
    </template>
  </n-modal>
</template>

<script lang="ts" setup>
  import { computed, h, nextTick, onMounted, ref } from 'vue';
  import { NTag, useDialog, useMessage } from 'naive-ui';
  import type { FormInst } from 'naive-ui';
  import { cloneDeep, isEqual } from 'lodash-es';
  import { BasicTable, TableAction } from '@/components/Table';
  import { usePermission } from '@/hooks/web/usePermission';
  import { getApiRateLimit, saveApiRateLimit } from '@/api/system/apiRateLimit';
  import type {
    ApiRateLimitAppDefaults,
    ApiRateLimitBucket,
    ApiRateLimitMemberBinding,
    ApiRateLimitRoleBinding,
    ApiRateLimitRule,
    ApiRateLimitSnapshot,
    ApiRateLimitStat,
    ApiRateLimitTier,
    ApiRateLimitTierRule,
  } from '@/api/system/apiRateLimit';

  type EditorKind = 'rule' | 'tier' | 'tierRule' | 'roleBinding' | 'memberBinding';
  type EditableRow =
    | ApiRateLimitRule
    | ApiRateLimitTier
    | ApiRateLimitTierRule
    | ApiRateLimitRoleBinding
    | ApiRateLimitMemberBinding;

  const message = useMessage();
  const dialog = useDialog();
  const loading = ref(false);
  const saving = ref(false);
  const dataLoaded = ref(false);
  const loadError = ref('');
  const saveError = ref('');
  const saveConflict = ref(false);
  const activeSection = ref('rules');
  const editorVisible = ref(false);
  const editorKind = ref<EditorKind | null>(null);
  const editorIndex = ref(-1);
  const editorFormRef = ref<FormInst | null>(null);
  const editorForm = ref<Record<string, any>>({});
  const snapshot = ref<ApiRateLimitSnapshot>(createEmptySnapshot());
  const savedSnapshot = ref<ApiRateLimitSnapshot>(createEmptySnapshot());

  const { hasPermission } = usePermission();
  const busy = computed(() => loading.value || saving.value);
  const canSave = computed(() => hasPermission(['/apiRateLimit/save']));
  const editDisabled = computed(() => busy.value || !canSave.value);
  const hasChanges = computed(
    () => dataLoaded.value && !isEqual(snapshot.value, savedSnapshot.value)
  );
  const effectiveEnabled = computed({
    get: () => snapshot.value.settings.enabled ?? snapshot.value.defaultEnabled,
    set: (value: boolean) => {
      snapshot.value.settings.enabled = value;
    },
  });
  const effectiveTrustedProxies = computed({
    get: () => snapshot.value.settings.trustedProxies ?? snapshot.value.defaultTrustedProxies,
    set: (value: string[]) => {
      snapshot.value.settings.trustedProxies = value;
    },
  });
  const effectiveTiers = computed(() => {
    const tiers = new Map(snapshot.value.defaultTiers.map((tier) => [tier.key, tier]));
    for (const tier of snapshot.value.tiers) tiers.set(tier.key, tier);
    return [...tiers.values()];
  });
  const tierOptions = computed(() =>
    effectiveTiers.value.map((tier) => ({
      label: `${tier.name}（${tier.key}）`,
      value: tier.key,
    }))
  );
  const defaultRows = computed(() =>
    Object.entries(snapshot.value.defaults).map(([app, defaults]) => ({
      app,
      ip: formatBucket(defaults.ip),
      identity: formatBucket(defaults.identity),
      superAdmin: formatBucket(defaults.superAdmin),
    }))
  );

  const defaultColumns = [
    { title: '应用', key: 'app', width: 100 },
    { title: 'IP 桶（速率 / 突发）', key: 'ip', minWidth: 170 },
    { title: '身份桶', key: 'identity', minWidth: 170 },
    { title: '超管身份桶', key: 'superAdmin', minWidth: 170 },
  ];
  const defaultRuleColumns = [
    { title: '应用', key: 'app', width: 90 },
    { title: '方法', key: 'method', width: 90 },
    { title: '接口路径', key: 'path', minWidth: 220, ellipsis: { tooltip: true } },
    {
      title: '状态',
      key: 'enabled',
      width: 90,
      render(row: ApiRateLimitRule) {
        return h(
          NTag,
          { type: row.enabled ? 'success' : 'default', size: 'small' },
          { default: () => (row.enabled ? '启用' : '停用') }
        );
      },
    },
    {
      title: 'IP 额度',
      key: 'ipRate',
      minWidth: 210,
      render(row: ApiRateLimitRule) {
        return formatDefaultRuleIPBucket(row);
      },
    },
  ];
  const defaultTierColumns = [
    { title: '档位', key: 'key', width: 150, ellipsis: { tooltip: true } },
    { title: '名称', key: 'name', minWidth: 120 },
    { title: '速率', key: 'rate', width: 100 },
    { title: '突发', key: 'burst', width: 90 },
    { title: '超管专用', key: 'superAdmin', width: 100 },
  ];
  const statsColumns = [
    { title: '应用', key: 'app', width: 100 },
    { title: '已放行', key: 'allowed', width: 120 },
    { title: '已限速', key: 'limited', width: 120 },
    { title: '服务不可用', key: 'unavailable', width: 140 },
  ];
  const ruleColumns = [
    { title: '应用', key: 'app', width: 100 },
    { title: 'HTTP 方法', key: 'method', width: 110 },
    { title: '接口路径', key: 'path', minWidth: 240, ellipsis: { tooltip: true } },
    {
      title: '规则状态',
      key: 'enabled',
      width: 110,
      render(row: ApiRateLimitRule) {
        return h(
          NTag,
          { type: row.enabled ? 'success' : 'default', size: 'small' },
          { default: () => (row.enabled ? '启用' : '停用') }
        );
      },
    },
    {
      title: '生效 IP 额度（来源）',
      key: 'ipRate',
      minWidth: 250,
      render(row: ApiRateLimitRule) {
        return formatRuleIPBucket(row);
      },
    },
    { title: '共享桶组', key: 'bucketGroup', minWidth: 150, ellipsis: { tooltip: true } },
  ];
  const tierColumns = [
    { title: '档位标识', key: 'key', width: 180, ellipsis: { tooltip: true } },
    { title: '档位名称', key: 'name', minWidth: 160 },
    { title: '通用速率（次/秒）', key: 'rate', width: 160 },
    { title: '通用突发', key: 'burst', width: 110 },
    {
      title: '超管专用',
      key: 'superAdmin',
      width: 110,
      render(row: ApiRateLimitTier) {
        return row.superAdmin ? '是' : '否';
      },
    },
  ];
  const tierRuleColumns = [
    { title: '档位', key: 'tierKey', width: 180, ellipsis: { tooltip: true } },
    { title: '应用', key: 'app', width: 100 },
    { title: 'HTTP 方法', key: 'method', width: 110 },
    { title: '接口路径', key: 'path', minWidth: 240, ellipsis: { tooltip: true } },
    {
      title: '身份速率（次/秒）',
      key: 'rate',
      width: 180,
      render(row: ApiRateLimitTierRule) {
        return row.rate > 0 ? row.rate : '继承档位/应用默认';
      },
    },
    {
      title: '身份突发',
      key: 'burst',
      width: 160,
      render(row: ApiRateLimitTierRule) {
        return row.burst > 0 ? row.burst : '继承档位/应用默认';
      },
    },
  ];
  const roleBindingColumns = [
    { title: '角色 ID', key: 'roleId', width: 150 },
    { title: '限速档位', key: 'tierKey', minWidth: 220, ellipsis: { tooltip: true } },
  ];
  const memberBindingColumns = [
    { title: '管理员账号 ID', key: 'memberId', width: 180 },
    { title: '限速档位', key: 'tierKey', minWidth: 220, ellipsis: { tooltip: true } },
  ];

  const ruleActionColumn = createActionColumn('rule');
  const tierActionColumn = createActionColumn('tier');
  const tierRuleActionColumn = createActionColumn('tierRule');
  const roleBindingActionColumn = createActionColumn('roleBinding');
  const memberBindingActionColumn = createActionColumn('memberBinding');

  const editorTitle = computed(() => {
    const titles: Record<EditorKind, string> = {
      rule: '接口规则',
      tier: '限速档位',
      tierRule: '档位接口覆盖',
      roleBinding: '角色绑定',
      memberBinding: '账号覆盖',
    };
    const kind = editorKind.value;
    return kind ? `${editorIndex.value >= 0 ? '编辑' : '新增'}${titles[kind]}` : '编辑配置';
  });
  const editorRules = computed(() => {
    const requiredText = (text: string) => ({
      required: true,
      whitespace: true,
      trigger: ['blur', 'input'],
      message: text,
    });
    const positiveRate = {
      required: true,
      type: 'number',
      trigger: ['blur', 'change'],
      validator: (_rule: unknown, value: unknown) => isPositiveRate(value),
      message: '请输入大于 0 的数值',
    };
    const positiveInteger = {
      required: true,
      type: 'number',
      trigger: ['blur', 'change'],
      validator: (_rule: unknown, value: unknown) => isPositiveInteger(value),
      message: '请输入大于 0 的整数',
    };
    const optionalRate = {
      trigger: ['blur', 'change'],
      validator: (_rule: unknown, value: unknown) =>
        value === null || value === undefined || value === 0 || isPositiveRate(value),
      message: '速率必须大于 0，留空时继承',
    };
    const optionalInteger = {
      trigger: ['blur', 'change'],
      validator: (_rule: unknown, value: unknown) =>
        value === null || value === undefined || value === 0 || isPositiveInteger(value),
      message: '突发值必须为正整数，留空时继承',
    };
    const routeRules = {
      app: requiredText('请输入应用标识'),
      method: requiredText('请输入 HTTP 方法'),
      path: [
        requiredText('请输入接口精确路径'),
        {
          trigger: ['blur'],
          validator: (_rule: unknown, value: unknown) =>
            typeof value === 'string' && value.startsWith('/'),
          message: '接口路径必须以「/」开头',
        },
      ],
    };
    const tierKey = requiredText('请选择限速档位');
    switch (editorKind.value) {
      case 'rule':
        return routeRules;
      case 'tier':
        return {
          key: requiredText('请输入档位标识'),
          name: requiredText('请输入档位名称'),
          rate: positiveRate,
          burst: positiveInteger,
        };
      case 'tierRule':
        return { ...routeRules, tierKey, rate: optionalRate, burst: optionalInteger };
      case 'roleBinding':
        return { roleId: positiveInteger, tierKey };
      case 'memberBinding':
        return { memberId: positiveInteger, tierKey };
      default:
        return {};
    }
  });

  function createEmptySnapshot(): ApiRateLimitSnapshot {
    return {
      revision: 0,
      settings: { enabled: null, trustedProxies: null },
      enabled: false,
      trustedProxies: [],
      defaultEnabled: false,
      defaultTrustedProxies: [],
      defaults: {},
      defaultRules: [],
      rules: [],
      defaultTiers: [],
      tiers: [],
      tierRules: [],
      roleBindings: [],
      memberBindings: [],
      stats: [],
    };
  }

  function formatBucket(bucket?: ApiRateLimitBucket) {
    return bucket ? `${bucket.rate} 次/秒，突发 ${bucket.burst}` : '未配置';
  }

  function formatDefaultRuleIPBucket(rule: ApiRateLimitRule) {
    if (!rule.enabled) return '该接口默认限速关闭';
    if (rule.ipRate > 0 && rule.ipBurst > 0) {
      return `${rule.ipRate} 次/秒，突发 ${rule.ipBurst}`;
    }
    return formatBucket(snapshot.value.defaults[rule.app]?.ip);
  }

  function formatRuleIPBucket(rule: ApiRateLimitRule) {
    if (!rule.enabled) return '该接口 IP 限速已关闭';
    if (rule.ipRate > 0 && rule.ipBurst > 0) {
      return `${rule.ipRate} 次/秒，突发 ${rule.ipBurst}（接口规则）`;
    }
    const yamlRule = snapshot.value.defaultRules.find(
      (item) =>
        makeRouteKey(item.app, item.method, item.path) ===
        makeRouteKey(rule.app, rule.method, rule.path)
    );
    if (yamlRule && yamlRule.ipRate > 0 && yamlRule.ipBurst > 0) {
      return `${yamlRule.ipRate} 次/秒，突发 ${yamlRule.ipBurst}（YAML 接口默认）`;
    }
    const fallback = snapshot.value.defaults[rule.app]?.ip;
    return fallback ? `${formatBucket(fallback)}（YAML 应用默认）` : '未配置';
  }

  function defaultRowKey(row: { app: string }) {
    return row.app;
  }

  function statRowKey(row: ApiRateLimitStat) {
    return row.app;
  }

  function defaultRuleRowKey(row: ApiRateLimitRule) {
    return `${row.app}\\u0000${row.method}\\u0000${row.path}`;
  }

  function defaultTierRowKey(row: ApiRateLimitTier) {
    return row.key;
  }

  function ruleRowKey(row: ApiRateLimitRule) {
    return `${row.app}\u0000${row.method}\u0000${row.path}`;
  }

  function tierRowKey(row: ApiRateLimitTier) {
    return row.key;
  }

  function tierRuleRowKey(row: ApiRateLimitTierRule) {
    return `${row.tierKey}\u0000${row.app}\u0000${row.method}\u0000${row.path}`;
  }

  function roleBindingRowKey(row: ApiRateLimitRoleBinding) {
    return String(row.roleId);
  }

  function memberBindingRowKey(row: ApiRateLimitMemberBinding) {
    return String(row.memberId);
  }

  function createActionColumn(kind: EditorKind) {
    return {
      width: 136,
      title: '操作',
      key: 'action',
      fixed: 'right',
      render(row: EditableRow) {
        if (editDisabled.value) return null;
        return h(TableAction as any, {
          style: 'button',
          actions: [
            { label: '编辑', onClick: () => openEditor(kind, row) },
            { label: '删除', onClick: () => deleteRow(kind, row) },
          ],
        });
      },
    };
  }

  function listFor(kind: EditorKind): EditableRow[] {
    switch (kind) {
      case 'rule':
        return snapshot.value.rules as EditableRow[];
      case 'tier':
        return snapshot.value.tiers as EditableRow[];
      case 'tierRule':
        return snapshot.value.tierRules as EditableRow[];
      case 'roleBinding':
        return snapshot.value.roleBindings as EditableRow[];
      case 'memberBinding':
        return snapshot.value.memberBindings as EditableRow[];
    }
  }

  function findRowIndex(kind: EditorKind, row: EditableRow) {
    switch (kind) {
      case 'rule': {
        const value = row as ApiRateLimitRule;
        return snapshot.value.rules.findIndex(
          (item) =>
            item.app === value.app && item.method === value.method && item.path === value.path
        );
      }
      case 'tier':
        return snapshot.value.tiers.findIndex((item) => item.key === (row as ApiRateLimitTier).key);
      case 'tierRule': {
        const value = row as ApiRateLimitTierRule;
        return snapshot.value.tierRules.findIndex(
          (item) =>
            item.tierKey === value.tierKey &&
            item.app === value.app &&
            item.method === value.method &&
            item.path === value.path
        );
      }
      case 'roleBinding':
        return snapshot.value.roleBindings.findIndex(
          (item) => item.roleId === (row as ApiRateLimitRoleBinding).roleId
        );
      case 'memberBinding':
        return snapshot.value.memberBindings.findIndex(
          (item) => item.memberId === (row as ApiRateLimitMemberBinding).memberId
        );
    }
  }

  function createEditorDefaults(kind: EditorKind) {
    switch (kind) {
      case 'rule':
        return {
          app: '',
          method: 'GET',
          path: '',
          enabled: true,
          ipRate: 1,
          ipBurst: 1,
          bucketGroup: '',
        };
      case 'tier':
        return { key: '', name: '', rate: 1, burst: 1, superAdmin: false };
      case 'tierRule':
        return { tierKey: '', app: 'admin', method: 'GET', path: '', rate: null, burst: null };
      case 'roleBinding':
        return { roleId: null, tierKey: '' };
      case 'memberBinding':
        return { memberId: null, tierKey: '' };
    }
  }

  function openEditor(kind: EditorKind, row?: EditableRow) {
    editorKind.value = kind;
    editorIndex.value = row ? findRowIndex(kind, row) : -1;
    editorForm.value = row
      ? (cloneDeep(row) as unknown as Record<string, any>)
      : createEditorDefaults(kind);
    editorVisible.value = true;
    void nextTick(() => editorFormRef.value?.restoreValidation());
  }

  function hasDuplicate(kind: EditorKind, value: Record<string, any>) {
    return listFor(kind).some((row, index) => {
      if (index === editorIndex.value) return false;
      switch (kind) {
        case 'rule': {
          const current = row as ApiRateLimitRule;
          return (
            current.app === value.app &&
            current.method.toUpperCase() === value.method &&
            current.path === value.path
          );
        }
        case 'tier':
          return (row as ApiRateLimitTier).key === value.key;
        case 'tierRule': {
          const current = row as ApiRateLimitTierRule;
          return (
            current.tierKey === value.tierKey &&
            current.app === value.app &&
            current.method.toUpperCase() === value.method &&
            current.path === value.path
          );
        }
        case 'roleBinding':
          return (row as ApiRateLimitRoleBinding).roleId === value.roleId;
        case 'memberBinding':
          return (row as ApiRateLimitMemberBinding).memberId === value.memberId;
      }
    });
  }

  function normalizeEditorValue(kind: EditorKind, value: Record<string, any>): EditableRow {
    switch (kind) {
      case 'rule':
        return {
          app: String(value.app).trim().toLowerCase(),
          method: String(value.method).trim().toUpperCase(),
          path: String(value.path).trim(),
          enabled: Boolean(value.enabled),
          ipRate: (value.ipRate ?? 0) as number,
          ipBurst: (value.ipBurst ?? 0) as number,
          bucketGroup: String(value.bucketGroup ?? '').trim(),
        };
      case 'tier':
        return {
          key: String(value.key).trim(),
          name: String(value.name).trim(),
          rate: value.rate as number,
          burst: value.burst as number,
          superAdmin: Boolean(value.superAdmin),
        };
      case 'tierRule':
        return {
          tierKey: String(value.tierKey).trim(),
          app: String(value.app).trim().toLowerCase(),
          method: String(value.method).trim().toUpperCase(),
          path: String(value.path).trim(),
          rate: (value.rate ?? 0) as number,
          burst: (value.burst ?? 0) as number,
        };
      case 'roleBinding':
        return { roleId: value.roleId as number, tierKey: String(value.tierKey).trim() };
      case 'memberBinding':
        return { memberId: value.memberId as number, tierKey: String(value.tierKey).trim() };
    }
  }

  async function submitEditor() {
    const form = editorFormRef.value;
    const kind = editorKind.value;
    if (editDisabled.value || !form || !kind) return;
    try {
      await form.validate();
    } catch {
      return;
    }

    const value = normalizeEditorValue(kind, editorForm.value);
    if (kind === 'rule') {
      const rule = value as ApiRateLimitRule;
      if ((rule.ipRate === 0) !== (rule.ipBurst === 0)) {
        message.error('IP 速率和突发容量需要同时填写，或同时留空继承应用默认。');
        return;
      }
    }
    if (kind === 'tierRule') {
      const tierRule = value as ApiRateLimitTierRule;
      if (tierRule.app !== 'admin') {
        message.error('管理员身份限速档位仅适用于 admin 应用。');
        return;
      }
    }
    if (
      kind === 'tierRule' &&
      (value as ApiRateLimitTierRule).rate === 0 &&
      (value as ApiRateLimitTierRule).burst === 0
    ) {
      if (editorIndex.value >= 0) listFor(kind).splice(editorIndex.value, 1);
      editorVisible.value = false;
      message.success('已移除接口覆盖并回退到档位默认，请保存全部配置使其生效。');
      return;
    }
    if (hasDuplicate(kind, value as unknown as Record<string, any>)) {
      message.error('存在相同的标识或绑定，请检查后再保存。');
      return;
    }
    if (
      (kind === 'tierRule' || kind === 'roleBinding' || kind === 'memberBinding') &&
      !snapshot.value.tiers.some((tier) => tier.key === (value as { tierKey: string }).tierKey)
    ) {
      message.error('所选限速档位不存在，请重新选择。');
      return;
    }

    const rows = listFor(kind);
    if (editorIndex.value >= 0) {
      rows.splice(editorIndex.value, 1, value);
    } else {
      rows.push(value);
    }
    editorVisible.value = false;
    message.success('已更新本地快照，请保存全部配置使其生效。');
  }

  function deleteRow(kind: EditorKind, row: EditableRow) {
    if (kind === 'tier') {
      const tierKey = (row as ApiRateLimitTier).key;
      const isReferenced =
        snapshot.value.tierRules.some((item) => item.tierKey === tierKey) ||
        snapshot.value.roleBindings.some((item) => item.tierKey === tierKey) ||
        snapshot.value.memberBindings.some((item) => item.tierKey === tierKey);
      if (isReferenced && !snapshot.value.defaultTiers.some((item) => item.key === tierKey)) {
        message.error('该档位仍被接口覆盖或绑定引用，请先删除或调整关联记录。');
        return;
      }
    }

    dialog.warning({
      title: '确认删除',
      content: '删除只会修改当前本地快照；点击「保存全部」后才会提交。',
      positiveText: '删除',
      negativeText: '取消',
      onPositiveClick: () => {
        const index = findRowIndex(kind, row);
        if (index < 0) return;
        listFor(kind).splice(index, 1);
        message.success('已从本地快照删除，请保存全部配置使其生效。');
      },
    });
  }

  function isPositiveRate(value: unknown): value is number {
    return typeof value === 'number' && Number.isFinite(value) && value > 0;
  }

  function isPositiveInteger(value: unknown): value is number {
    return typeof value === 'number' && Number.isInteger(value) && value > 0;
  }

  function isValidIpv4(address: string) {
    const parts = address.split('.');
    return (
      parts.length === 4 &&
      parts.every((part) => /^\d{1,3}$/.test(part) && Number(part) >= 0 && Number(part) <= 255)
    );
  }

  function isValidIpv6(address: string) {
    let normalized = address;
    if (address.includes('.')) {
      const lastColon = address.lastIndexOf(':');
      const ipv4Part = address.slice(lastColon + 1);
      if (lastColon < 0 || !isValidIpv4(ipv4Part)) return false;
      normalized = `${address.slice(0, lastColon)}:0:0`;
    }
    if (!/^[\da-fA-F:]+$/.test(normalized)) return false;
    const compressionCount = normalized.match(/::/g)?.length ?? 0;
    if (compressionCount > 1) return false;
    const groups = normalized.split(':');
    if (compressionCount === 0) {
      return groups.length === 8 && groups.every((group) => /^[\da-fA-F]{1,4}$/.test(group));
    }
    const nonEmptyGroups = groups.filter(Boolean);
    return (
      nonEmptyGroups.length < 8 && nonEmptyGroups.every((group) => /^[\da-fA-F]{1,4}$/.test(group))
    );
  }

  function isValidIpOrCidr(value: string) {
    const [address, prefix, ...extra] = value.split('/');
    if (!address || extra.length > 0) return false;
    const isIpv6 = address.includes(':');
    if (prefix !== undefined && (!/^\d+$/.test(prefix) || Number(prefix) > (isIpv6 ? 128 : 32))) {
      return false;
    }
    return isIpv6 ? isValidIpv6(address) : isValidIpv4(address);
  }

  function routeProblem(app: string, method: string, path: string) {
    if (!['admin', 'api'].includes(app.trim().toLowerCase())) return '应用标识仅支持 admin 或 api';
    if (!method.trim()) return 'HTTP 方法不能为空';
    if (!path.trim() || !path.trim().startsWith('/')) return '接口路径必须以「/」开头';
    if (/[?#*]/.test(path) || path.includes('..')) return '接口路径必须是无查询参数的精确路径';
    return '';
  }

  function validateSnapshot(value: ApiRateLimitSnapshot) {
    const trustedProxies = value.settings.trustedProxies?.map((proxy) => proxy.trim()) ?? [];
    if (trustedProxies.some((proxy) => !isValidIpOrCidr(proxy))) {
      return '可信代理请填写有效的 IP 地址或 CIDR。';
    }
    if (
      new Set(trustedProxies.map((proxy) => proxy.toLowerCase())).size !== trustedProxies.length
    ) {
      return '可信代理列表中存在重复地址。';
    }

    for (const [app, defaults] of Object.entries(value.defaults)) {
      if (!app.trim()) return 'YAML 默认中的应用标识不能为空。';
      const buckets: Array<keyof ApiRateLimitAppDefaults> = ['ip', 'identity', 'superAdmin'];
      for (const bucketKey of buckets) {
        const bucket = defaults[bucketKey];
        if (bucket && (!isPositiveRate(bucket.rate) || !isPositiveInteger(bucket.burst))) {
          return `应用「${app}」的 YAML 默认额度无效。`;
        }
      }
    }

    const routeKeys = new Set<string>();
    for (const rule of value.rules) {
      const error = routeProblem(rule.app, rule.method, rule.path);
      if (error) return `接口规则：${error}。`;
      if ((rule.ipRate === 0) !== (rule.ipBurst === 0)) {
        return `接口「${rule.path}」的 IP 速率和突发值必须同时填写或同时留空。`;
      }
      if (rule.ipRate !== 0 && (!isPositiveRate(rule.ipRate) || !isPositiveInteger(rule.ipBurst))) {
        return `接口「${rule.path}」的 IP 速率和突发值必须大于 0。`;
      }
      const key = makeRouteKey(rule.app, rule.method, rule.path);
      if (routeKeys.has(key)) return `接口「${rule.path}」存在重复规则。`;
      routeKeys.add(key);
    }

    const tiers = new Map(value.defaultTiers.map((tier) => [tier.key, tier]));
    const overrideKeys = new Set<string>();
    for (const tier of value.tiers) {
      const key = tier.key.trim();
      if (!key || !tier.name.trim()) return '限速档位标识和名称不能为空。';
      if (!isPositiveRate(tier.rate) || !isPositiveInteger(tier.burst)) {
        return `档位「${tier.name}」的速率和突发值必须大于 0。`;
      }
      if (overrideKeys.has(key)) return `档位标识「${key}」重复。`;
      overrideKeys.add(key);
      tiers.set(key, tier);
    }
    if ([...tiers.values()].filter((tier) => tier.superAdmin).length > 1) {
      return '超管专属档位只能设置一个。';
    }

    const tierRuleKeys = new Set<string>();
    for (const rule of value.tierRules) {
      const error = routeProblem(rule.app, rule.method, rule.path);
      if (error) return `档位接口覆盖：${error}。`;
      if (rule.app.trim().toLowerCase() !== 'admin') {
        return '管理员身份限速档位仅适用于 admin 应用。';
      }
      if (!tiers.has(rule.tierKey.trim())) {
        return `档位接口覆盖引用了不存在的档位「${rule.tierKey}」。`;
      }
      if (rule.rate !== 0 && !isPositiveRate(rule.rate)) {
        return `档位接口覆盖「${rule.path}」的速率必须大于 0。`;
      }
      if (rule.burst !== 0 && !isPositiveInteger(rule.burst)) {
        return `档位接口覆盖「${rule.path}」的突发值必须为大于 0 的整数。`;
      }
      const key = `${rule.tierKey}\u0000${makeRouteKey(rule.app, rule.method, rule.path)}`;
      if (tierRuleKeys.has(key)) return `档位「${rule.tierKey}」的接口覆盖「${rule.path}」重复。`;
      tierRuleKeys.add(key);
    }

    const roleIds = new Set<number>();
    for (const binding of value.roleBindings) {
      if (!isPositiveInteger(binding.roleId)) return '角色 ID 必须是大于 0 的整数。';
      if (!tiers.has(binding.tierKey.trim())) {
        return `角色绑定引用了不存在的档位「${binding.tierKey}」。`;
      }
      if (roleIds.has(binding.roleId)) {
        return `角色 ID「${binding.roleId}」存在重复绑定。`;
      }
      roleIds.add(binding.roleId);
    }

    const memberIds = new Set<number>();
    for (const binding of value.memberBindings) {
      if (!isPositiveInteger(binding.memberId)) return '管理员账号 ID 必须是大于 0 的整数。';
      if (!tiers.has(binding.tierKey.trim())) {
        return `账号覆盖引用了不存在的档位「${binding.tierKey}」。`;
      }
      if (memberIds.has(binding.memberId)) {
        return `管理员账号 ID「${binding.memberId}」存在重复覆盖。`;
      }
      memberIds.add(binding.memberId);
    }
    return '';
  }

  function normalizePath(path: string) {
    const trimmedPath = path.trim();
    return trimmedPath === '/' ? '/' : trimmedPath.replace(/\/+$/, '') || '/';
  }

  function makeRouteKey(app: string, method: string, path: string) {
    return `${app.trim().toLowerCase()}\u0000${method.trim().toUpperCase()}\u0000${normalizePath(path)}`;
  }

  function normalizeSnapshot(value: ApiRateLimitSnapshot): ApiRateLimitSnapshot {
    const trustedProxies = value.settings.trustedProxies?.map((proxy) => proxy.trim()) ?? null;
    return {
      ...cloneDeep(value),
      settings: { enabled: value.settings.enabled, trustedProxies },
      enabled: value.settings.enabled ?? value.defaultEnabled,
      trustedProxies: [...(trustedProxies ?? value.defaultTrustedProxies)],
      rules: value.rules.map((rule) => ({
        ...rule,
        app: rule.app.trim().toLowerCase(),
        method: rule.method.trim().toUpperCase(),
        path: normalizePath(rule.path),
        bucketGroup: rule.bucketGroup.trim(),
      })),
      tiers: value.tiers.map((tier) => ({
        ...tier,
        key: tier.key.trim(),
        name: tier.name.trim(),
      })),
      tierRules: value.tierRules.map((rule) => ({
        ...rule,
        tierKey: rule.tierKey.trim(),
        app: rule.app.trim().toLowerCase(),
        method: rule.method.trim().toUpperCase(),
        path: normalizePath(rule.path),
      })),
      roleBindings: value.roleBindings.map((binding) => ({
        ...binding,
        tierKey: binding.tierKey.trim(),
      })),
      memberBindings: value.memberBindings.map((binding) => ({
        ...binding,
        tierKey: binding.tierKey.trim(),
      })),
    };
  }

  function isSnapshot(value: unknown): value is ApiRateLimitSnapshot {
    if (!value || typeof value !== 'object') return false;
    const candidate = value as Record<string, unknown>;
    const settings = candidate.settings as Record<string, unknown> | null | undefined;
    const arrayFields = [
      'trustedProxies',
      'defaultTrustedProxies',
      'defaultRules',
      'rules',
      'defaultTiers',
      'tiers',
      'tierRules',
      'roleBindings',
      'memberBindings',
      'stats',
    ];
    return (
      typeof candidate.revision === 'number' &&
      Number.isFinite(candidate.revision) &&
      typeof candidate.enabled === 'boolean' &&
      typeof candidate.defaultEnabled === 'boolean' &&
      !!settings &&
      (settings.enabled === null || typeof settings.enabled === 'boolean') &&
      (settings.trustedProxies === null || Array.isArray(settings.trustedProxies)) &&
      candidate.defaults !== null &&
      typeof candidate.defaults === 'object' &&
      !Array.isArray(candidate.defaults) &&
      arrayFields.every((field) => Array.isArray(candidate[field]))
    );
  }

  function errorMessage(error: unknown) {
    if (error instanceof Error && error.message) return error.message;
    if (typeof error === 'string') return error;
    if (error && typeof error === 'object') {
      const value = error as {
        message?: unknown;
        data?: { message?: unknown };
        response?: { data?: { message?: unknown } };
      };
      const messageValue = value.message ?? value.data?.message ?? value.response?.data?.message;
      if (typeof messageValue === 'string' && messageValue) return messageValue;
    }
    return '请求失败，请稍后重试。';
  }

  function isRevisionConflict(error: unknown) {
    if (!error || typeof error !== 'object') return false;
    const value = error as {
      status?: number;
      statusCode?: number;
      response?: { status?: number };
    };
    if (value.status === 409 || value.statusCode === 409 || value.response?.status === 409) {
      return true;
    }
    return /revision|version|版本|冲突/i.test(errorMessage(error));
  }

  async function loadSnapshot() {
    if (busy.value) return;
    loading.value = true;
    loadError.value = '';
    try {
      const result = await getApiRateLimit();
      if (!isSnapshot(result)) {
        throw new Error('接口返回的访问限速快照结构不完整。');
      }
      snapshot.value = cloneDeep(result);
      savedSnapshot.value = cloneDeep(result);
      dataLoaded.value = true;
      saveError.value = '';
      saveConflict.value = false;
    } catch (error) {
      loadError.value = `读取访问限速配置失败：${errorMessage(error)}`;
    } finally {
      loading.value = false;
    }
  }

  function reloadLatest() {
    if (!hasChanges.value) {
      void loadSnapshot();
      return;
    }
    dialog.warning({
      title: '放弃未保存的修改？',
      content: '重新加载会用服务器上的最新快照替换当前本地草稿。',
      positiveText: '重新加载',
      negativeText: '继续编辑',
      onPositiveClick: () => {
        void loadSnapshot();
      },
    });
  }

  async function saveAll() {
    if (editDisabled.value || !dataLoaded.value) return;
    const validationError = validateSnapshot(snapshot.value);
    if (validationError) {
      message.error(validationError);
      return;
    }

    saving.value = true;
    saveError.value = '';
    saveConflict.value = false;
    const payload = normalizeSnapshot(snapshot.value);
    snapshot.value = cloneDeep(payload);
    try {
      const result = await saveApiRateLimit(payload);
      if (!result || !Number.isFinite(result.revision)) {
        throw new Error('保存接口未返回有效 revision。');
      }
      snapshot.value.revision = result.revision;
      savedSnapshot.value = cloneDeep(snapshot.value);
      message.success('访问限速配置已保存。');
    } catch (error) {
      saveConflict.value = isRevisionConflict(error);
      saveError.value = saveConflict.value
        ? '服务器配置版本已变化，本次未保存；请重新加载最新配置后再编辑。'
        : `保存访问限速配置失败：${errorMessage(error)}。可以重试或重新加载最新配置。`;
      message.error(saveError.value);
    } finally {
      saving.value = false;
    }
  }

  onMounted(() => {
    void loadSnapshot();
  });
</script>

<style lang="less" scoped>
  .rate-limit-page {
    min-width: 0;
  }

  .rate-limit-layout,
  .rate-limit-content {
    display: grid;
    gap: 16px;
    min-width: 0;
  }

  .page-actions,
  .alert-content,
  .section-heading {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    min-width: 0;
  }

  .page-actions {
    flex-wrap: wrap;
  }

  .alert-content {
    flex-wrap: wrap;
  }

  .card-hint,
  .read-only-title,
  .section-heading p,
  .editor-hint {
    margin: 0;
    color: var(--text-color-3);
  }

  .card-hint {
    margin-bottom: 12px;
  }

  .read-only-title {
    margin: 0 0 12px;
    font-size: 14px;
    font-weight: 600;
  }

  .management-card {
    min-width: 0;
  }

  .management-section {
    display: grid;
    gap: 16px;
    min-width: 0;
    padding-top: 8px;
  }

  .section-heading {
    align-items: flex-start;
  }

  .section-heading h2 {
    margin: 0 0 6px;
    font-size: 16px;
    font-weight: 600;
  }

  .section-heading p {
    line-height: 1.6;
  }

  .editor-form {
    padding-top: 16px;
  }

  .editor-hint {
    margin-top: 4px;
    line-height: 1.6;
  }

  .full-width {
    width: 100%;
  }

  :deep(.rate-limit-modal) {
    width: min(720px, calc(100vw - 32px));
  }

  @media (max-width: 640px) {
    .page-actions {
      justify-content: flex-start;
    }

    .section-heading {
      flex-direction: column;
      align-items: stretch;
    }
  }
</style>
