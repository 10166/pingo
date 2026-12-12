//go:build windows

package windows

import (
	"context"
	"errors"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"github.com/10166/pingo/internal/core"
	win "golang.org/x/sys/windows"
)

var (
	coCreate = syscall.NewLazyDLL("ole32.dll").NewProc("CoCreateInstance")
	freeBSTR = syscall.NewLazyDLL("oleaut32.dll").NewProc("SysFreeString")
	// A hung external provider must never accumulate blocked OS threads.
	automationSlot = make(chan struct{}, 1)
)

func (d *desktop) ElementAt(pt core.LogicalPoint) ([]core.UIElementInfo, error) {
	windows, err := d.ListVisibleWindows()
	if err != nil {
		return nil, err
	}
	return d.ElementAtForWindows(pt, windows)
}

// Use the frozen window list, since ElementFromPoint would hit our overlay.
func (d *desktop) ElementAtForWindows(pt core.LogicalPoint, windows []core.WindowInfo) ([]core.UIElementInfo, error) {
	var hwnd uintptr
	for _, w := range windows {
		if w.IsOnScreen && w.Bounds.Contains(pt) {
			hwnd = uintptr(w.ID)
			break
		}
	}
	ms := d.snapshot()
	if hwnd == 0 || len(ms) == 0 {
		return nil, nil
	}
	select {
	case automationSlot <- struct{}{}:
	default:
		return nil, errors.New("UI Automation busy")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	type response struct {
		items []core.UIElementInfo
		err   error
	}
	done := make(chan response, 1)
	go func() {
		defer func() { <-automationSlot }()
		var r response
		r.err = apartment(func() error {
			defer perMonitor()()
			var client *object
			cls := guid("ff48dba4-60ef-4201-aa87-54103eef594e")
			iid := guid("30cbe57d-d9d0-452a-ab13-7ac5ac4825ee")
			hr, _, _ := coCreate.Call(uintptr(unsafe.Pointer(cls)), 0, 1, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&client)))
			if err := hresult(hr, "CUIAutomation"); err != nil {
				return err
			}
			defer client.release()
			root, err := client.get(6, hwnd)
			if err != nil {
				return err
			}
			defer root.release()
			walker, err := client.get(14)
			if err != nil {
				return err
			}
			defer walker.release()
			walk := uiaWalk{ctx: ctx, ms: ms, pt: pt, walker: walker, remaining: 160}
			walk.visit(root, 0)
			r.items = walk.items
			return ctx.Err()
		})
		done <- r
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-done:
		return r.items, r.err
	}
}

type uiaWalk struct {
	ctx       context.Context
	walker    *object
	ms        []monitor
	pt        core.LogicalPoint
	remaining int
	items     []core.UIElementInfo
}

func (w *uiaWalk) visit(node *object, depth int) {
	if node == nil || w.ctx.Err() != nil || w.remaining <= 0 {
		return
	}
	w.remaining--
	var b rect
	if node.call(43, uintptr(unsafe.Pointer(&b))) != nil {
		return
	}
	area := b.image()
	bounds := owner(w.ms, area).logical(area)
	if !bounds.Contains(w.pt) && depth > 0 {
		return
	}
	if kind, err := node.number(21); err == nil && kind != 50032 && bounds.Contains(w.pt) {
		var name *uint16
		title := ""
		if node.call(23, uintptr(unsafe.Pointer(&name))) == nil && name != nil {
			title = win.UTF16PtrToString(name)
			freeBSTR.Call(uintptr(unsafe.Pointer(name)))
		}
		w.items = append(w.items, core.UIElementInfo{Role: uiaRole(kind), Title: title, Bounds: bounds, Depth: depth})
	}
	if depth >= 12 || w.ctx.Err() != nil {
		return
	}
	child, _ := w.walker.get(4, uintptr(unsafe.Pointer(node)))
	for child != nil {
		w.visit(child, depth+1)
		if w.ctx.Err() != nil || w.remaining <= 0 {
			child.release()
			return
		}
		next, _ := w.walker.get(6, uintptr(unsafe.Pointer(child)))
		child.release()
		child = next
	}
	runtime.KeepAlive(node)
}

// UIA_ControlTypeIds in UIAutomationClient.h, mapped to existing snap labels.
func uiaRole(kind uint32) string {
	switch kind {
	case 50000, 50031:
		return "AXButton"
	case 50002:
		return "AXCheckBox"
	case 50003:
		return "AXComboBox"
	case 50004:
		return "AXTextField"
	case 50005:
		return "AXLink"
	case 50006:
		return "AXImage"
	case 50007, 50024, 50029:
		return "AXRow"
	case 50008:
		return "AXList"
	case 50011:
		return "AXMenuButton"
	case 50013:
		return "AXRadioButton"
	case 50018, 50019:
		return "AXTabGroup"
	case 50020:
		return "AXStaticText"
	case 50021:
		return "AXToolbar"
	case 50023:
		return "AXOutline"
	case 50028, 50036:
		return "AXTable"
	case 50030:
		return "AXWebArea"
	case 50033:
		return "AXScrollArea"
	default:
		return "AXGroup"
	}
}
