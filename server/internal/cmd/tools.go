// Package cmd
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package cmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcmd"
	"github.com/gogf/gf/v2/os/gres"
	"hotgo/internal/library/cache"
	"hotgo/internal/library/casbin"
)

var (
	Tools = &gcmd.Command{
		Name:        "tools",
		Brief:       "常用工具",
		Description: ``,
		Func: func(ctx context.Context, parser *gcmd.Parser) (err error) {
			args := parser.GetOptAll()
			g.Log().Debugf(ctx, "tools args:%v", args)
			if len(args) == 0 {
				err = gerror.New("tools args cannot be empty.")
				return
			}

			method, ok := args["m"]
			if !ok {
				err = gerror.New("tools method cannot be empty.")
				return
			}

			switch method {
			case "casbin":
				err = handleCasbin(ctx, args)
			case "gres":
				err = handleGRes(ctx, args)
			case "cache":
				err = handleCache(ctx, args)
			default:
				err = gerror.Newf("tools method[%v] does not exist", method)
			}

			if err == nil {
				g.Log().Info(ctx, "tools exec successful!")
			}
			return
		},
	}
)

// handleCasbin casbin.
func handleCasbin(ctx context.Context, args map[string]string) (err error) {
	a1, ok := args["a1"]
	if !ok {
		err = gerror.New("casbin args cannot be empty.")
		return
	}

	casbin.InitEnforcer(ctx)
	switch a1 {
	case "clear":
		err = casbin.Clear(ctx)
	case "refresh":
		err = casbin.Refresh(ctx)
	default:
		err = gerror.Newf("casbin a1 is invalid, a1:%v", a1)
	}
	return
}

func handleGRes(ctx context.Context, args map[string]string) (err error) {
	a1, ok := args["a1"]
	if !ok {
		err = gerror.New("gres args cannot be empty.")
		return
	}

	switch a1 {
	case "dump":
		gres.Dump()
	case "content":
		path, ok := args["a2"]
		if !ok {
			err = gerror.New("缺少查看文件路径参数：`a2`")
			return
		}

		if !gres.Contains(path) {
			err = gerror.Newf("没有找到资源文件:%v", path)
			return
		}
		content := string(gres.GetContent(path))

		if len(content) == 0 {
			err = gerror.Newf("没有找到资源文件内容，请确认传入`a2`参数是一个文件，a2:%v", path)
			return
		}
		fmt.Println("以下是资源文件内容:")
		fmt.Println(content)
	default:
		err = gerror.Newf("handleGRes a1 is invalid, a1:%v", a1)
	}
	return
}

// handleCache 缓存驱动迁移。
// 这是离线工具：先停服、备份源数据，再在维护窗口执行；不做在线热迁移。
// 用法：
//
//	go run main.go tools -m=cache -a1=file -a2=redis -a3=dry
//	go run main.go tools -m=cache -a1=file -a2=redis
//	go run main.go tools -m=cache -a1=file -a2=redis -a3=overwrite -a4=delete-source
func handleCache(ctx context.Context, args map[string]string) (err error) {
	from, ok := args["a1"]
	if !ok || strings.TrimSpace(from) == "" {
		return gerror.New("缺少源驱动参数：`a1`，例如 -m=cache -a1=file -a2=redis")
	}
	to, ok := args["a2"]
	if !ok || strings.TrimSpace(to) == "" {
		return gerror.New("缺少目标驱动参数：`a2`，例如 -m=cache -a1=file -a2=redis")
	}

	// a3/a4/a5 必须显式写出合法值，避免拼错参数被静默忽略成危险默认值。
	mode := strings.ToLower(strings.TrimSpace(args["a3"]))
	deleteSource := strings.ToLower(strings.TrimSpace(args["a4"]))
	legacy := strings.TrimSpace(args["a5"])
	option := cache.MigrateOptions{
		DryRun:       mode == "dry",
		Overwrite:    mode == "overwrite",
		DeleteSource: deleteSource == "delete-source",
	}
	if mode != "" && !option.DryRun && !option.Overwrite {
		return gerror.New("a3 只支持 dry 或 overwrite")
	}
	if deleteSource != "" && !option.DeleteSource {
		return gerror.New("a4 只支持 delete-source")
	}
	if legacy != "" {
		return gerror.New("a5 已移除：损坏或无法反推 key 的旧数据必须明确修复，不允许部分迁移")
	}
	if option.DryRun && option.DeleteSource {
		return gerror.New("dry-run 不能同时删除源键")
	}
	if option.DryRun {
		g.Log().Info(ctx, "dry run：只读扫描与校验，不写目标、不建表、不删除任何数据")
	}

	report, err := cache.Migrate(ctx, from, to, option)
	if report != nil {
		g.Log().Infof(ctx, "缓存迁移 %v -> %v：%v", from, to, report.Describe())
	}
	if err != nil {
		return err
	}
	if report.HasBlockingFailures() {
		return gerror.Newf("缓存迁移校验失败，禁止切换驱动：%d 个键失败，%d 个未覆盖的同名键冲突", report.Failed, report.Existing)
	}
	return nil
}
