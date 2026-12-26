// Package admin
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package admin

import (
	"context"
	"fmt"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
	"github.com/gogf/gf/v2/util/gconv"
	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/disk"
	"github.com/shirou/gopsutil/v3/host"
	"github.com/shirou/gopsutil/v3/mem"
	"github.com/shirou/gopsutil/v3/process"
	"hotgo/internal/consts"
	"hotgo/internal/dao"
	"hotgo/internal/library/contexts"
	"hotgo/internal/model"
	"hotgo/internal/service"
	"hotgo/internal/websocket"
	"hotgo/utility/file"
	"hotgo/utility/format"
	"hotgo/utility/simple"
	"os"
	"runtime"
	"time"
)

var (
	Monitor = cMonitor{}
)

type cMonitor struct{}

type MonitorHeadExtra struct {
	Data  interface{} `json:"data"`
	Data1 string      `json:"data1,omitempty"`
}
type MonitorHead struct {
	Title       string           `json:"title"`
	Data        string           `json:"data"`
	BottomTitle string           `json:"bottomTitle"`
	TotalSum    string           `json:"totalSum"`
	IconClass   string           `json:"iconClass"`
	Extra       MonitorHeadExtra `json:"extra"`
}

// verifyMonitorPermission 校验后台服务监控访问权限：超管或 Casbin 规则通过，或角色绑定了“服务监控”菜单。
// 本地“服务监控”菜单 permissions 为空，Casbin 无 /monitor/runInfo 规则，需保留菜单绑定兜底。
func verifyMonitorPermission(client *websocket.Client, event string, casbinPath string) bool {
	if client == nil {
		return false
	}
	ctx := client.Context()
	user := contexts.GetUser(ctx)
	if user == nil || user.App != consts.AppAdmin {
		g.Log().Warningf(ctx, "监控接口拒绝非后台用户访问 event:%s user:%+v", event, user)
		return false
	}

	if service.AdminMember().VerifySuperId(ctx, user.Id) {
		return true
	}
	if service.AdminRole().Verify(ctx, casbinPath, "GET") {
		return true
	}

	ok, err := hasServeMonitorMenu(ctx, user.Id)
	if err != nil {
		g.Log().Warningf(ctx, "监控接口菜单权限校验失败 event:%s userId:%d err:%+v", event, user.Id, err)
		return false
	}
	if !ok {
		g.Log().Warningf(ctx, "监控接口无访问权限 event:%s userId:%d", event, user.Id)
	}
	return ok
}

// hasServeMonitorMenu 判断用户角色是否绑定了已启用的“服务监控”菜单
func hasServeMonitorMenu(ctx context.Context, userId int64) (bool, error) {
	roleId := contexts.GetRoleId(ctx)
	if roleId == 0 {
		val, err := dao.AdminMember.Ctx(ctx).
			Fields(dao.AdminMember.Columns().RoleId).
			WherePri(userId).
			Value()
		if err != nil {
			return false, err
		}
		roleId = val.Int64()
	}
	if roleId == 0 {
		return false, nil
	}

	menu, err := dao.AdminMenu.Ctx(ctx).
		Fields(dao.AdminMenu.Columns().Id).
		Where(dao.AdminMenu.Columns().Name, "monitor_serve_monitor").
		Where(dao.AdminMenu.Columns().Status, consts.StatusEnabled).
		One()
	if err != nil {
		return false, err
	}
	if menu.IsEmpty() {
		return false, nil
	}

	count, err := dao.AdminRoleMenu.Ctx(ctx).
		Where(dao.AdminRoleMenu.Columns().RoleId, roleId).
		Where(dao.AdminRoleMenu.Columns().MenuId, menu[dao.AdminMenu.Columns().Id]).
		Count()
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// RunInfo 运行信息
func (c *cMonitor) RunInfo(client *websocket.Client, req *websocket.WRequest) {
	if !verifyMonitorPermission(client, req.Event, "/monitor/runInfo") {
		websocket.SendError(client, req.Event, gerror.New("你没有访问权限！"))
		return
	}
	var (
		meta     = service.AdminMonitor().GetMeta(client.Context())
		mHost, _ = host.Info()
		pwd, _   = os.Getwd()
		gm       runtime.MemStats
	)

	runtime.ReadMemStats(&gm)

	data := g.Map{
		// 服务器信息
		"hostname":    mHost.Hostname,
		"os":          mHost.OS,
		"arch":        mHost.KernelArch,
		"intranet_ip": meta.IntranetIP,
		"public_ip":   meta.PublicIP,

		// 运行信息
		"version":   runtime.Version(), // GO 版本
		"hgVersion": consts.VersionApp, // HG 版本
		"startTime": gtime.New(meta.STartTime),
		"runTime":   gtime.Now().Timestamp() - meta.STartTime,
		"rootPath":  runtime.GOROOT(),
		"pwd":       pwd,
		"goroutine": runtime.NumGoroutine(),
		"goMem":     format.FileSize(int64(gm.Sys)),
		"goSize":    file.DirSize(pwd),
	}

	if simple.IsDemo(client.Context()) {
		data["rootPath"] = consts.DemoTips
		data["pwd"] = consts.DemoTips
		data["intranet_ip"] = consts.DemoTips
		data["public_ip"] = consts.DemoTips
	}

	websocket.SendSuccess(client, req.Event, data)
}

// Trends 实时数据
func (c *cMonitor) Trends(client *websocket.Client, req *websocket.WRequest) {
	if !verifyMonitorPermission(client, req.Event, "/monitor/trends") {
		websocket.SendError(client, req.Event, gerror.New("你没有访问权限！"))
		return
	}
	type NetC struct {
		Time      *gtime.Time `json:"time"`
		BytesSent string      `json:"bytesSent"` // number of bytes sent
		BytesRecv string      `json:"bytesRecv"` // number of bytes received
		Down      float64     `json:"down"`
		UP        float64     `json:"up"`
	}

	var (
		mCpu, cpuErr         = cpu.Info()
		mCpuUsed             float64
		mMem, memErr         = mem.VirtualMemory()
		mMemUsed             float64
		mDisk, diskErr       = disk.Usage("/")
		mProcess, processErr = process.Pids()
		mLoadAvg             = new(model.LoadAvgStats)
		monitorHeads         []MonitorHead
		nets                 []NetC
		meta                 = service.AdminMonitor().GetMeta(client.Context())
	)

	if cpuErr != nil {
		g.Log().Infof(client.Context(), "read CPU info fail:%+v", cpuErr)
		mCpu = []cpu.InfoStat{{VendorID: "", ModelName: ""}}
	}

	if memErr != nil {
		g.Log().Infof(client.Context(), "read mem info fail:%+v", memErr)
		mMem = new(mem.VirtualMemoryStat)
	}

	if diskErr != nil {
		g.Log().Infof(client.Context(), "read disk info fail:%+v", diskErr)
		mDisk = new(disk.UsageStat)
	}

	if processErr != nil {
		g.Log().Infof(client.Context(), "read process.Pids fail:%+v", processErr)
	}

	// cpu使用率
	cu, err := cpu.Percent(time.Second, false)
	if err == nil {
		mCpuUsed = gconv.Float64(fmt.Sprintf("%.2f", cu[0]))
	}

	// 内存使用率
	mMemUsed = gconv.Float64(fmt.Sprintf("%.2f", mMem.UsedPercent))

	// 负载
	if len(meta.LoadAvg) > 0 {
		mLoadAvg = meta.LoadAvg[len(meta.LoadAvg)-1]
	}

	monitorHeads = append(monitorHeads, MonitorHead{
		Title:       "CPU",
		Data:        "使用率 " + format.Round2String(mCpuUsed) + "%",
		BottomTitle: "CPU数量",
		TotalSum:    gconv.String(runtime.NumCPU()) + "核心",
		IconClass:   "HardwareChip",
		Extra: MonitorHeadExtra{
			Data:  mCpu[0].VendorID,
			Data1: mCpu[0].ModelName,
		}},
		MonitorHead{
			Title:       "内存",
			Data:        "使用率 " + format.Round2String(mMemUsed) + "%",
			BottomTitle: "总内存",
			TotalSum:    format.FileSize(int64(mMem.Total)),
			IconClass:   "AppsSharp",
			Extra: MonitorHeadExtra{
				Data:  format.FileSize(int64(mMem.Used)),
				Data1: format.FileSize(int64(mMem.Total - mMem.Used)),
			}},
		MonitorHead{
			Title:       "磁盘",
			Data:        "已用 " + format.FileSize(int64(mDisk.Used)),
			BottomTitle: "总容量",
			TotalSum:    format.FileSize(int64(mDisk.Total)),
			IconClass:   "PieChart",
			Extra: MonitorHeadExtra{
				Data: format.Round2String(mDisk.UsedPercent),
			}},
		MonitorHead{
			Title:       "负载",
			Data:        format.Round2String(mLoadAvg.Ratio) + "%",
			BottomTitle: "总进程数",
			TotalSum:    gconv.String(len(mProcess)) + "个",
			IconClass:   "Analytics",
		})

	for _, v := range meta.NetIO {
		nets = append(nets, NetC{
			Time:      v.Time,
			BytesSent: format.FileSize(int64(v.BytesSent)), // 转换为最大整数单位
			BytesRecv: format.FileSize(int64(v.BytesRecv)),
			Down:      format.Round2Float64(v.Down / 1024), // 转换为kb
			UP:        format.Round2Float64(v.UP / 1024),
		})
	}

	websocket.SendSuccess(client, req.Event, g.Map{
		"head": monitorHeads,
		"load": meta.LoadAvg,
		"net":  nets,
	})
}
