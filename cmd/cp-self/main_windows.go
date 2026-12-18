//go:build windows

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"cp-self/internal/config"
	"cp-self/internal/store"
	"cp-self/internal/ui"
	"cp-self/internal/win32"
)

func main() {
	runtime.LockOSThread()

	dataFlag := flag.String("data", "", "custom portable data directory (defaults to cp-self-data beside cp-self.exe)")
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

	if err := ui.Run(dataDir, cfgPath, cfg, st, inst); err != nil {
		fatalDialog("运行界面失败", err)
	}
}

func fatalDialog(title string, err error) {
	win32.MessageBox(0, fmt.Sprintf("%s:\n\n%v", title, err), "cp-self", win32.MB_OK|win32.MB_ICONERROR)
	os.Exit(1)
}
