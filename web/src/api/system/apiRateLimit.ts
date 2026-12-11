import { http } from '@/utils/http/axios';

export interface ApiRateLimitBucket {
  rate: number;
  burst: number;
}

export interface ApiRateLimitAppDefaults {
  ip?: ApiRateLimitBucket;
  identity?: ApiRateLimitBucket;
  superAdmin?: ApiRateLimitBucket;
}

export interface ApiRateLimitRule {
  app: string;
  method: string;
  path: string;
  enabled: boolean;
  ipRate: number;
  ipBurst: number;
  bucketGroup: string;
}

export interface ApiRateLimitTier {
  key: string;
  name: string;
  rate: number;
  burst: number;
  superAdmin: boolean;
}

export interface ApiRateLimitTierRule {
  tierKey: string;
  app: string;
  method: string;
  path: string;
  rate: number;
  burst: number;
}

export interface ApiRateLimitRoleBinding {
  roleId: number;
  tierKey: string;
}

export interface ApiRateLimitMemberBinding {
  memberId: number;
  tierKey: string;
}

export interface ApiRateLimitStat {
  app: string;
  allowed: number;
  limited: number;
  unavailable: number;
}

export interface ApiRateLimitSettings {
  enabled: boolean | null;
  trustedProxies: string[] | null;
}

export interface ApiRateLimitOverrides {
  revision: number;
  settings: ApiRateLimitSettings;
  rules: ApiRateLimitRule[];
  tiers: ApiRateLimitTier[];
  tierRules: ApiRateLimitTierRule[];
  roleBindings: ApiRateLimitRoleBinding[];
  memberBindings: ApiRateLimitMemberBinding[];
}

export interface ApiRateLimitSnapshot extends ApiRateLimitOverrides {
  enabled: boolean;
  trustedProxies: string[];
  defaultEnabled: boolean;
  defaultTrustedProxies: string[];
  defaults: Record<string, ApiRateLimitAppDefaults>;
  defaultRules: ApiRateLimitRule[];
  defaultTiers: ApiRateLimitTier[];
  stats: ApiRateLimitStat[];
}

export interface ApiRateLimitSaveResult {
  revision: number;
}

/** 获取当前访问限速策略快照。http.request 会将统一响应解包为 data。 */
export function getApiRateLimit() {
  return http.request<ApiRateLimitSnapshot>({
    url: '/apiRateLimit/get',
    method: 'GET',
  });
}

/** 只提交数据库覆盖；revision 防止覆盖其他管理员刚保存的修改。 */
export function saveApiRateLimit({
  revision,
  settings,
  rules,
  tiers,
  tierRules,
  roleBindings,
  memberBindings,
}: ApiRateLimitOverrides) {
  return http.request<ApiRateLimitSaveResult>({
    url: '/apiRateLimit/save',
    method: 'POST',
    params: { revision, settings, rules, tiers, tierRules, roleBindings, memberBindings },
  });
}
