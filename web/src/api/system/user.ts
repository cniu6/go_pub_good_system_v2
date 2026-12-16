import { http } from '@/utils/http/axios';
import { ApiEnum } from '@/enums/apiEnum';

export interface BasicResponseModel<T = any> {
  code: number;
  message: string;
  data: T;
}

export interface BasicPageParams {
  pageNumber: number;
  pageSize: number;
  total: number;
}

export function getConfig() {
  return http.request({
    url: ApiEnum.SiteConfig,
    method: 'get',
    headers: { hostname: location.hostname },
  });
}

/**
 * @description: 获取用户信息
 */
export function getUserInfo() {
  return http.request({
    url: ApiEnum.MemberInfo,
    method: 'get',
  });
}

export function updateMemberProfile(params) {
  return http.request({
    url: '/member/updateProfile',
    method: 'post',
    params,
  });
}

export function updateMemberPwd(params) {
  return http.request({
    url: '/member/updatePwd',
    method: 'post',
    params,
  });
}

export function updateMemberMobile(params) {
  return http.request({
    url: '/member/updateMobile',
    method: 'post',
    params,
  });
}

export function updateMemberEmail(params) {
  return http.request({
    url: '/member/updateEmail',
    method: 'post',
    params,
  });
}

export function SendBindEmail(params: { email: string }) {
  return http.request({
    url: '/ems/sendBind',
    method: 'post',
    params,
  });
}

export function SendBindSms(params: { mobile: string }) {
  return http.request({
    url: '/sms/sendBind',
    method: 'post',
    params,
  });
}

export function SendSms(params) {
  return http.request({
    url: '/sms/send',
    method: 'post',
    params,
  });
}

export function updateMemberCash(params) {
  return http.request({
    url: '/member/updateCash',
    method: 'post',
    params,
  });
}

/**
 * @description: 用户登录配置
 */
export function getLoginConfig() {
  return http.request<BasicResponseModel>({
    url: ApiEnum.SiteLoginConfig,
    method: 'get',
  });
}

/**
 * @description: 用户注册
 */
export function register(params) {
  return http.request<BasicResponseModel>(
    {
      url: ApiEnum.SiteRegister,
      method: 'POST',
      params,
    },
    {
      isTransformResponse: false,
    }
  );
}

/**
 * @description: 用户登录
 */
export function login(params) {
  return http.request<BasicResponseModel>(
    {
      url: ApiEnum.SiteAccountLogin,
      method: 'POST',
      params,
    },
    {
      isTransformResponse: false,
    }
  );
}

/**
 * @description: 手机号登录
 */
export function mobileLogin(params) {
  return http.request<BasicResponseModel>(
    {
      url: ApiEnum.SiteMobileLogin,
      method: 'POST',
      params,
    },
    {
      isTransformResponse: false,
    }
  );
}

/**
 * @description: 用户注销
 */
export function logout() {
  return http.request<BasicResponseModel>(
    {
      url: ApiEnum.SiteLogout,
      method: 'POST',
    },
    {
      isTransformResponse: false,
    }
  );
}

/**
 * @description: 用户修改密码
 */
export function changePassword(params, uid) {
  return http.request(
    {
      url: `/user/u${uid}/changepw`,
      method: 'POST',
      params,
    },
    {
      isTransformResponse: false,
    }
  );
}

/**
 * @description: 获取登录设备，memberId 为空时表示当前账号
 */
export function getLoginSessions(memberId?: number) {
  return http.request({
    url: ApiEnum.SiteSessionList,
    method: 'get',
    params: memberId && memberId > 0 ? { memberId } : undefined,
  });
}

/**
 * @description: 踢出登录设备，memberId 为空时表示当前账号
 */
export function kickLoginSession(sessionId: string, memberId?: number) {
  return http.request({
    url: ApiEnum.SiteKickSession,
    method: 'post',
    params: { sessionId, ...(memberId && memberId > 0 ? { memberId } : {}) },
  });
}

/**
 * @description: 更新登录模式（单端/多端，仅超管）
 */
export function updateLoginMode(multiLogin: boolean) {
  return http.request({
    url: ApiEnum.SiteUpdateLoginMode,
    method: 'post',
    params: { multiLogin },
  });
}
