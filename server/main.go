// Package main
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package main

import (
	"fmt"
	"os"

	_ "github.com/gogf/gf/contrib/drivers/mysql/v2"
	_ "github.com/gogf/gf/contrib/drivers/pgsql/v2"
	_ "github.com/gogf/gf/contrib/nosql/redis/v2"
	"github.com/gogf/gf/v2/os/gctx"
	_ "hotgo/addons/modules"
	"hotgo/internal/cmd"
	"hotgo/internal/global"
	_ "hotgo/internal/logic"
	_ "hotgo/internal/packed"
)

func main() {
	ctx := gctx.GetInitCtx()
	// 缓存迁移是离线维护命令。file↔redis 不依赖业务数据库，不能先执行完整 global.Init，
	// 否则“尚未安装数据库”的开发环境连迁移命令本身都进不去。
	if !isCacheMigrationCommand(os.Args[1:]) {
		global.Init(ctx)
	}
	if err := cmd.Main.RunWithError(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func isCacheMigrationCommand(args []string) bool {
	if len(args) == 0 || args[0] != "tools" {
		return false
	}
	for i, arg := range args[1:] {
		if arg == "-m=cache" || arg == "--m=cache" {
			return true
		}
		if (arg == "-m" || arg == "--m") && i+2 < len(args) && args[i+2] == "cache" {
			return true
		}
	}
	return false
}
