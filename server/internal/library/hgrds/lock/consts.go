// Package lock
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package lock

import (
	"github.com/gogf/gf/v2/errors/gerror"
	"time"
)

const (
	// 加锁脚本
	lockScript = `
	local token = redis.call('get', KEYS[1])
	if token then
		return 0
	else
		local setResult = redis.call('psetex', KEYS[1], ARGV[2], ARGV[1])
		return setResult
	end
`

	// 续约脚本
	renewalScript = `
	if redis.call('get',KEYS[1])==ARGV[2] then
		return redis.call('pexpire',KEYS[1],ARGV[1])
	end
	return 0
`

	// 解锁脚本
	unlockScript = `
	local token = redis.call("get", KEYS[1])
	if not token then return 0 end
	if token == ARGV[1] then
		return redis.call("del",KEYS[1])
	else
		return 2
	end
`
)

const (
	// DefaultTTL 锁默认过期时间
	DefaultTTL = time.Second * 10
	// DefaultTryLockInterval 默认重试获取锁间隔时间
	DefaultTryLockInterval = time.Millisecond * 100
)

var (
	// ErrUsed 锁实例在成功获取后不可再次申请
	ErrUsed = gerror.New("lock instance already used")
	// ErrLockFailed 加锁失败
	ErrLockFailed = gerror.New("lock failed")
	// ErrTimeout 加锁超时
	ErrTimeout = gerror.New("timeout")
	// ErrNotCaller 锁持有者不是当前实例
	ErrNotCaller = gerror.New("lock not held by the caller")
	// ErrNotExist 锁不存在
	ErrNotExist = gerror.New("lock does not exist")
)
