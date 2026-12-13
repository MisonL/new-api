package common

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"sort"
	"strings"
	"time"

	"github.com/shirou/gopsutil/cpu"
)

// pprofFileKeepLimit 限制 cpu-*.pprof 的保留数量：高负载运行会按分钟级
// 持续写文件，没有清理会耗盘。
const pprofFileKeepLimit = 10

// prunePProfDir 保留最新的 keep 个 cpu-*.pprof（文件名带可排序时间戳）。
func prunePProfDir(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), "cpu-") && strings.HasSuffix(entry.Name(), ".pprof") {
			names = append(names, entry.Name())
		}
	}
	if len(names) <= keep {
		return
	}
	sort.Strings(names)
	for _, name := range names[:len(names)-keep] {
		_ = os.Remove(filepath.Join(dir, name))
	}
}

// Monitor 定时监控cpu使用率，超过阈值输出pprof文件。
// 诊断辅助不得因采集的瞬时错误终止进程：此前的 panic 由裸 goroutine 触发，
// 一次 gopsutil 读错误或空结果就会杀掉整个网关。
func Monitor() {
	for {
		percent, err := cpu.Percent(time.Second, false)
		if err != nil || len(percent) == 0 {
			SysLog(fmt.Sprintf("cpu monitor: percent unavailable (err=%v), skip this round", err))
			time.Sleep(30 * time.Second)
			continue
		}
		if percent[0] > 80 {
			fmt.Println("cpu usage too high")
			// write pprof file
			if _, err := os.Stat("./pprof"); os.IsNotExist(err) {
				err := os.Mkdir("./pprof", os.ModePerm)
				if err != nil {
					SysLog("创建pprof文件夹失败 " + err.Error())
					continue
				}
			}
			prunePProfDir("./pprof", pprofFileKeepLimit-1)
			f, err := os.Create("./pprof/" + fmt.Sprintf("cpu-%s.pprof", time.Now().Format("20060102150405")))
			if err != nil {
				SysLog("创建pprof文件失败 " + err.Error())
				continue
			}
			err = pprof.StartCPUProfile(f)
			if err != nil {
				SysLog("启动pprof失败 " + err.Error())
				_ = f.Close()
				continue
			}
			time.Sleep(10 * time.Second) // profile for 30 seconds
			pprof.StopCPUProfile()
			f.Close()
		}
		time.Sleep(30 * time.Second)
	}
}
