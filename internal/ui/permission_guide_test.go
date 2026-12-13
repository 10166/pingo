package ui

import (
	"context"
	"testing"
	"time"

	"github.com/10166/pingo/internal/core"
	"github.com/egoist/mygo/ui"
)

func TestPermissionWelcomeActions(t *testing.T) {
	var perms core.PermissionStatus
	var closed, restarted bool
	opened := make(chan string, 2)
	st := NewPrefsState(PrefsActions{
		CheckPermissions: func() core.PermissionStatus { return perms },
		GuidePermission: func(ctx context.Context, kind string) error {
			opened <- kind
			<-ctx.Done()
			return ctx.Err()
		},
		Restart: func() error { restarted = true; return nil },
	})
	defer st.stopPermissionGuide()
	st.SetTab(prefsTabGuide)
	tester := ui.NewTester(func() { permissionWelcome(st, func() { closed = true }) }, 740, 540)
	tester.Frame()
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
	}
	checkGuide := func(want string) {
		t.Helper()
		click("前往授权")
		select {
		case got := <-opened:
			if got != want {
				t.Fatalf("opened %s, want %s", got, want)
			}
		case <-time.After(time.Second):
			t.Fatal("guide did not start")
		}
	}
	checkGuide("screen")
	click("重启 PinGo")
	if !restarted {
		t.Fatal("missing restart when status is stale")
	}
	perms.ScreenRecording = true
	click("重新检测权限")
	if _, ok := tester.Find("重启 PinGo"); ok {
		t.Fatal("restart still offered after grant")
	}
	checkGuide("accessibility")
	click("开始使用")
	if !closed {
		t.Fatal("optional permission blocked onboarding")
	}
	st.SetTab(prefsTabGeneral)
	if st.guideCancel != nil {
		t.Fatal("leaked permission guidance")
	}
	assertCleanGraph(t, tester)
}
