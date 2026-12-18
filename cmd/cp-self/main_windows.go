//go:build windows

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"cp-self/internal/config"
	"cp-self/internal/importer"
	"cp-self/internal/store"
	"cp-self/internal/ui"
	"cp-self/internal/win32"
)

func main() {
	runtime.LockOSThread()

	dataFlag := flag.String("data", "", "custom portable data directory (defaults to cp-self-data beside cp-self.exe)")
	importFlag := flag.String("import", "", "import history from a SQLite 3 Main/Data database file (.db) into cp-self-data and exit")
	silentFlag := flag.Bool("silent", false, "start hidden in the system tray (recommended for shell:startup auto-start)")
	flag.Parse()

	dataDir, err := config.ResolveDataDir(*dataFlag, "")
	if err != nil {
		fatalDialog("初始化便携数据目录失败", err)
	}

	inst, alreadyRunning, err := win32.AcquireInstance(dataDir)
	if err != nil {
		fatalDialog("初始化单实例锁失败", err)
	}
	if alreadyRunning {
		if strings.TrimSpace(*importFlag) != "" {
			win32.MessageBox(0, "检测到 cp-self 正在运行。\n请先右键托盘图标直接点击「导入 SQLite 历史库 (.db)...」，或退出后再使用 -import 参数。", "cp-self", win32.MB_OK|win32.MB_ICONINFORMATION)
		}
		// Existing instance has already been signaled to show its window.
		return
	}
	defer inst.Release()

	cfgPath := filepath.Join(dataDir, config.ConfigFileName)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		fatalDialog("读取配置文件失败 ("+cfgPath+")", err)
	}
	if _, statErr := os.Stat(cfgPath); errors.Is(statErr, os.ErrNotExist) {
		_ = config.Save(cfgPath, cfg)
	}

	st, err := store.Open(store.Options{
		DataDir:         dataDir,
		MaxClips:        cfg.Storage.MaxClips,
		MaxDays:         cfg.Storage.MaxDays,
		MaxBlobMB:       cfg.Storage.MaxBlobMB,
		CompactAfterOps: cfg.Storage.CompactAfterOps,
	})
	if err != nil {
		fatalDialog("打开本地历史存储失败", err)
	}
	defer st.Close()

	if dbPath := strings.TrimSpace(*importFlag); dbPath != "" {
		stats, impErr := importer.ImportSQLiteHistory(context.Background(), dbPath, st, nil)
		if impErr != nil {
			fatalDialog("导入历史数据库失败", impErr)
		}
		summary := fmt.Sprintf(
			"历史库导入完成 (%s)\n\n读取主表记录: %d 条\n成功导入: %d 条\n自动去重跳过: %d 条\n跳过分组记录: %d 条\n转换图片(PNG+缩略图): %d 张\n耗时: %v",
			filepath.Base(dbPath),
			stats.TotalMainRows,
			stats.Imported,
			stats.DuplicatesSkipped,
			stats.GroupsSkipped,
			stats.ImagesConverted,
			stats.Duration.Round(time.Millisecond),
		)
		win32.MessageBox(0, summary, "cp-self 导入完成", win32.MB_OK|win32.MB_ICONINFORMATION)
		return
	}

	if err := ui.Run(dataDir, cfgPath, cfg, st, inst, *silentFlag); err != nil {
		fatalDialog("运行界面失败", err)
	}
}

func fatalDialog(title string, err error) {
	win32.MessageBox(0, fmt.Sprintf("%s:\n\n%v", title, err), "cp-self", win32.MB_OK|win32.MB_ICONERROR)
	os.Exit(1)
}
