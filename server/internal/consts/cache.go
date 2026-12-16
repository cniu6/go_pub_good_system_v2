// Package consts
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package consts

// cache
const (
	CacheToken                 = "token"                    // 登录token
	CacheTokenBind             = "token_bind"               // 登录用户身份绑定（兼容旧版）
	CacheTokenSession          = "token_session"            // 多端登录单设备会话
	CacheTokenEpoch            = "token_epoch"              // 用户登录世代，改密/禁用时变化
	CacheTokenGlobalEpoch      = "token_global_epoch"       // 全局登录世代，切换模式/单端新登录时变化
	CacheTokenGlobalEpochGuard = "token_global_epoch_guard" // 全局世代发布标记，保证换代单调有序
	CacheTokenRevoked          = "token_revoked"            // 单会话撤销墓碑，防止并发续期复活
	CacheMultipartUpload       = "multipart_upload"         // 分片上传
	CacheWechatAuthState       = "wechat:authorize:state"   // 一次性微信授权状态
)
