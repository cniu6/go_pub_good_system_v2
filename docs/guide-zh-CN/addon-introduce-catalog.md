## 模块介绍及目录

目录

- 模块介绍
- 启动流程
- 目录结构

### 模块介绍

> 定位：开发独立、临时性、工具类型的功能时推荐使用插件化开发，例如：小游戏(大转盘/消消乐/抽奖/大屏互动/红包等)、小插件(广告管理/文章管理/友情链接等等)、小模块(报名/投票/签到)、小程序、大型插件微商城等等。

> 插件模块方便多项目复用，同时完美支持多人协同开发，每个插件模块都有独立的微架构目录结构，多插件之间完全隔离。

### 启动流程

`server/main.go` 显式导入 `hotgo/addons/modules`，各插件包在初始化时注册 `Module`；HTTP 启动阶段由模块管理器筛选已安装插件，再调用其 `Start` 注册路由。插件包进入程序不等于已安装或已启用，生命周期见 `server/internal/library/addons/`。


### 目录结构
- 详细介绍请参考：[目录结构](sys-catalog.md)
```
/server
├── addons           
│   ├── modules        
│   ├── xxx插件 
│   |   ├── api
│   |   ├── consts
│   |   ├── controller
│   |   ├── crons
│   |   ├── global
│   |   ├── logic
│   |   ├── model
│   |   ├── queues
│   |   ├── resource
│   |   ├── router
│   |   ├── service
│   |   ├── main.go
│   |   └── README.md
```
