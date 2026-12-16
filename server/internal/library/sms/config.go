// Package sms
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package sms

import (
	"context"
	"sync"

	"hotgo/internal/dao"
	"hotgo/internal/model"

	"github.com/gogf/gf/v2/database/gdb"
)

var (
	configMu sync.RWMutex
	config   *model.SmsConfig
)

// SetConfig 替换短信配置快照，避免后台保存配置与发送并发读写同一指针。
func SetConfig(c *model.SmsConfig) {
	configMu.Lock()
	defer configMu.Unlock()
	if c == nil {
		config = nil
		return
	}
	copied := *c
	config = &copied
}

// GetConfig 返回当前短信配置快照；调用方修改返回值不会影响正在使用的配置。
func GetConfig() *model.SmsConfig {
	configMu.RLock()
	defer configMu.RUnlock()
	if config == nil {
		return nil
	}
	copied := *config
	return &copied
}

func GetModel(ctx context.Context) *gdb.Model {
	return dao.SysSmsLog.Ctx(ctx)
}
