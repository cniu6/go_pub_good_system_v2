// Package sms
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package sms

import (
	"context"
	"fmt"
	"hotgo/internal/consts"
	"hotgo/internal/model/input/sysin"
)

// Drive 短信驱动
type Drive interface {
	SendCode(ctx context.Context, in *sysin.SendCodeInp) (err error)
}

// driveFactory 允许测试注入本地替身，生产环境使用默认驱动实现。
var driveFactory = defaultDrive

// SetDriveFactory 替换驱动工厂；仅供隔离测试注入本地替身使用。
func SetDriveFactory(factory func(name string) (Drive, error)) {
	if factory == nil {
		driveFactory = defaultDrive
		return
	}
	driveFactory = factory
}

// New 初始化短信驱动；未知驱动返回错误，不在业务调用点 panic。
func New(name ...string) (Drive, error) {
	instanceName := consts.SmsDriveAliYun
	if len(name) > 0 && name[0] != "" {
		instanceName = name[0]
	}
	return driveFactory(instanceName)
}

func defaultDrive(name string) (Drive, error) {
	switch name {
	case consts.SmsDriveAliYun:
		return &AliYunDrive{}, nil
	case consts.SmsDriveTencent:
		return &TencentDrive{}, nil
	default:
		return nil, fmt.Errorf("暂不支持短信驱动:%v", name)
	}
}
