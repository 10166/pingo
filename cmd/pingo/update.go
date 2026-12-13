package main

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/10166/pingo/internal/app"
	"github.com/egoist/mygo"
)

func canInstallUpdate() bool {
	// MyGo updates the Windows app directory by file name. A renamed
	// portable copy would otherwise relaunch the old executable.
	if runtime.GOOS == "windows" {
		exe, err := os.Executable()
		if err != nil || !strings.EqualFold(filepath.Base(exe), "PinGo.exe") {
			return false
		}
	}
	return mygo.Updater.Enabled()
}

// installUpdate is called off the UI thread only after the user requests
// installation. The ordinary GitHub release check never installs anything.
func (c *AppController) installUpdate(version string, progress func(int)) error {
	if !c.updateBusy.CompareAndSwap(false, true) {
		return errors.New("正在检查更新，请稍后重试")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	c.mu.Lock()
	c.installCancel = cancel
	c.mu.Unlock()
	err := installSignedUpdate(ctx, version, progress)
	cancel()
	c.mu.Lock()
	c.installCancel = nil
	c.mu.Unlock()
	// After staging, keep the selected release until restart. Menu checks
	// return the cached result and the background checker skips this run.
	if err != nil {
		c.updateBusy.Store(false)
	}
	return err
}

func installSignedUpdate(ctx context.Context, version string, progress func(int)) error {
	up, err := mygo.Updater.Check(ctx)
	if err != nil {
		log.Printf("pingo: checking update manifest: %v", err)
		return errors.New("无法读取更新清单，请检查网络和安装目录的写入权限")
	}
	// The latest release may have changed since the user saw the card.
	if up == nil || up.Version != version || app.CompareSemver(appVersion, version) >= 0 {
		return errors.New("此版本已不可用，请重新检查更新")
	}
	last := -1
	err = up.Install(ctx, func(done, total int64) {
		if total > 0 && progress != nil {
			if percent := min(100, int(done*100/total)); percent != last {
				last = percent
				progress(percent)
			}
		}
	})
	if err != nil {
		log.Printf("pingo: installing signed update: %v", err)
		return errors.New("下载、签名校验或安装失败，请重试或手动下载")
	}
	return nil
}

func (c *AppController) restartPinGo() error {
	if c.state.State() != app.StateIdle || c.scrollActive.Load() {
		return errors.New("请先完成或取消截图，再重启 PinGo")
	}
	if c.pinMgr.Count() != 0 {
		answer, err := mygo.Dialog.Message(mygo.MessageOptions{
			Type:               mygo.MessageWarning,
			Title:              "重启 PinGo",
			Message:            "重启会关闭所有贴图，是否继续？",
			Detail:             "如需保留贴图，请先保存再重启。",
			Buttons:            []string{"稍后重启", "关闭贴图并重启"},
			DestructiveButtons: []int{1},
		})
		if err != nil {
			return errors.New("无法确认重启，请稍后重试")
		}
		if answer.Button != 1 {
			return nil
		}
	}
	mygo.App.Relaunch()
	return nil
}
