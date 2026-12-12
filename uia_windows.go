package main

// UI Automation（Windows 的无障碍接口，相当于 macOS 的 AX）：读焦点输入框的文字、光标和位置。
// COM 对象只在一个专门的线程（多线程套间）里用，所有调用经 uiaDo 排队过去。

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

type com struct{ p unsafe.Pointer }

func (o com) ok() bool { return o.p != nil }

func (o com) call(i int, args ...uintptr) uintptr {
	vt := *(**[64]uintptr)(o.p)
	r, _, _ := syscall.SyscallN(vt[i], append([]uintptr{uintptr(o.p)}, args...)...)
	return r
}

func (o com) Release() {
	if o.p != nil {
		o.call(2)
	}
}

func failed(hr uintptr) bool { return int32(hr) < 0 }

func mustGUID(s string) guid {
	var g guid
	_, err := fmt.Sscanf(s, "%08x-%04x-%04x-%02x%02x-%02x%02x%02x%02x%02x%02x",
		&g.Data1, &g.Data2, &g.Data3, &g.Data4[0], &g.Data4[1], &g.Data4[2], &g.Data4[3],
		&g.Data4[4], &g.Data4[5], &g.Data4[6], &g.Data4[7])
	if err != nil {
		panic(err)
	}
	return g
}

var (
	clsidCUIAutomation = mustGUID("ff48dba4-60ef-4201-aa87-54103eef594e")
	iidIUIAutomation   = mustGUID("30cbe57d-d9d0-452a-ab13-7ac5ac4825ee")
	iidTextPattern     = mustGUID("32eba289-3583-42c9-9c59-3b6d9a1e9b6a")
	iidTextPattern2    = mustGUID("506a921a-fcc9-409f-b23b-37eb74106872")
	iidValuePattern    = mustGUID("a94cd8b1-0844-4cd6-9d2d-640537ab39e9")
	errNoUIA           = errors.New("UI Automation 不可用")
	uiaCh              = make(chan func())
	uia                com
	uiaReady           = make(chan error, 1)
)

// 控件类型和模式编号（UIAutomationClient.h）
const (
	ctEdit     = 50004
	ctDocument = 50030
	ctPane     = 50033
	ctWindow   = 50032

	patValue = 10002
	patText  = 10014
	patText2 = 10024

	tuCharacter = 0
	epStart     = 0
	epEnd       = 1
)

// IUIAutomation / IUIAutomationElement / 模式接口的虚表下标（IUnknown 占 0–2）
const (
	uiaGetFocusedElement = 8

	elGetCurrentPatternAs = 14
	elProcessID           = 20
	elControlType         = 21
	elName                = 23
	elHasKeyboardFocus    = 26
	elIsKeyboardFocusable = 27
	elClassName           = 30
	elIsPassword          = 35
	elNativeWindowHandle  = 36
	elFrameworkID         = 40
	elBoundingRectangle   = 43

	vpSetValue   = 3
	vpValue      = 4
	vpIsReadOnly = 5

	tpGetSelection  = 5
	tpDocumentRange = 7
	tp2GetCaret     = 10

	raLength     = 3
	raGetElement = 4

	trClone               = 3
	trGetAttributeValue   = 9
	trFindText            = 8
	trGetBoundingRects    = 10
	trGetText             = 12
	trMoveEndpointByUnit  = 14
	trMoveEndpointByRange = 15
	trSelect              = 16
)

// uiaStart 起 UI Automation 线程；失败时之后的读取都返回读不到。
func uiaStart() {
	go func() {
		runtime.LockOSThread()
		pCoInitializeEx.Call(0, 0) // COINIT_MULTITHREADED
		var p unsafe.Pointer
		hr, _, _ := pCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidCUIAutomation)), 0, 1|4, // INPROC_SERVER | LOCAL_SERVER
			uintptr(unsafe.Pointer(&iidIUIAutomation)), uintptr(unsafe.Pointer(&p)))
		if failed(hr) || p == nil {
			uiaReady <- fmt.Errorf("%w：0x%x", errNoUIA, uint32(hr))
			for f := range uiaCh {
				f()
			}
			return
		}
		uia = com{p}
		uiaReady <- nil
		for f := range uiaCh {
			f()
		}
	}()
}

// uiaDo 在 UI Automation 线程里执行 f，等它做完。f 里的 panic 记日志后吞掉（读坏一次不至于让语泡退出）。
func uiaDo(f func()) {
	done := make(chan struct{})
	uiaCh <- func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				debugf("UI Automation 出错：%v", r)
			}
		}()
		if uia.ok() {
			f()
		}
	}
	<-done
}

// ── 元素 ─────────────────────────────────────────────────

func focusedElement() com {
	var p unsafe.Pointer
	if failed(uia.call(uiaGetFocusedElement, uintptr(unsafe.Pointer(&p)))) {
		return com{}
	}
	return com{p}
}

func bstrOut(o com, idx int, args ...uintptr) string {
	var b *uint16
	if failed(o.call(idx, append(args, uintptr(unsafe.Pointer(&b)))...)) || b == nil {
		return ""
	}
	defer pSysFreeString.Call(uintptr(unsafe.Pointer(b)))
	n, _, _ := pSysStringLen.Call(uintptr(unsafe.Pointer(b)))
	return string(utf16.Decode(unsafe.Slice(b, int(n))))
}

// bstrLen16 读一段文字，只要它的 UTF-16 长度（算光标偏移用）。
func bstrLen16(o com, idx int, args ...uintptr) int {
	var b *uint16
	if failed(o.call(idx, append(args, uintptr(unsafe.Pointer(&b)))...)) || b == nil {
		return 0
	}
	defer pSysFreeString.Call(uintptr(unsafe.Pointer(b)))
	n, _, _ := pSysStringLen.Call(uintptr(unsafe.Pointer(b)))
	return int(n)
}

func intOut(o com, idx int) int {
	var v int32
	if failed(o.call(idx, uintptr(unsafe.Pointer(&v)))) {
		return 0
	}
	return int(v)
}

func ptrOut(o com, idx int) uintptr {
	var v uintptr
	if failed(o.call(idx, uintptr(unsafe.Pointer(&v)))) {
		return 0
	}
	return v
}

func comOut(o com, idx int, args ...uintptr) com {
	var p unsafe.Pointer
	if failed(o.call(idx, append(args, uintptr(unsafe.Pointer(&p)))...)) {
		return com{}
	}
	return com{p}
}

func elRect(el com) (rect, bool) {
	var r rect
	if failed(el.call(elBoundingRectangle, uintptr(unsafe.Pointer(&r)))) || r.Right <= r.Left || r.Bottom <= r.Top {
		return rect{}, false
	}
	return r, true
}

func pattern(el com, id int, iid *guid) com {
	var p unsafe.Pointer
	if failed(el.call(elGetCurrentPatternAs, uintptr(id), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&p)))) {
		return com{}
	}
	return com{p}
}

// ── 文字范围 ─────────────────────────────────────────────

func rangeText(r com, max int) string { return bstrOut(r, trGetText, uintptr(int32ToPtr(max))) }

func int32ToPtr(v int) uintptr { return uintptr(int64(v)) } // 负数（-1 = 不限长度）按补码传

// prefixLen：文档开头到 r 的起点（或终点）有多少 UTF-16 码元。
func prefixLen(doc, r com, endpoint int) int {
	p := comOut(doc, trClone)
	if !p.ok() {
		return 0
	}
	defer p.Release()
	p.call(trMoveEndpointByRange, epEnd, uintptr(r.p), uintptr(endpoint))
	return bstrLen16(p, trGetText, int32ToPtr(-1))
}

// rangeRects 返回范围在屏幕上的矩形（物理像素），读不到返回 nil。
func rangeRects(r com) []rect {
	var sa unsafe.Pointer
	if failed(r.call(trGetBoundingRects, uintptr(unsafe.Pointer(&sa)))) || sa == nil {
		return nil
	}
	defer pSafeArrayDestroy.Call(uintptr(sa))
	var lb, ub int32
	pSafeArrayGetLBound.Call(uintptr(sa), 1, uintptr(unsafe.Pointer(&lb)))
	pSafeArrayGetUBound.Call(uintptr(sa), 1, uintptr(unsafe.Pointer(&ub)))
	n := int(ub - lb + 1)
	if n < 4 {
		return nil
	}
	var data unsafe.Pointer
	if failed(r1(pSafeArrayAccessData.Call(uintptr(sa), uintptr(unsafe.Pointer(&data))))) {
		return nil
	}
	defer pSafeArrayUnaccess.Call(uintptr(sa))
	d := unsafe.Slice((*float64)(data), n)
	var out []rect
	for i := 0; i+3 < n; i += 4 {
		x, y, w, h := d[i], d[i+1], d[i+2], d[i+3]
		out = append(out, rect{int32(x), int32(y), int32(x + w), int32(y + h)})
	}
	return out
}

func r1(a, _ uintptr, _ error) uintptr { return a }

// caretRect：光标（空范围）的位置。空范围多半没有矩形，就往后扩一个字取左边，或往前扩一个字取右边。
func caretRect(r com) (rect, bool) {
	if rs := rangeRects(r); len(rs) > 0 {
		x := rs[0]
		x.Right = x.Left + 1
		return x, true
	}
	for _, try := range []struct {
		ep, n int
		right bool
	}{{epEnd, 1, false}, {epStart, -1, true}} {
		c := comOut(r, trClone)
		if !c.ok() {
			continue
		}
		var moved int32
		c.call(trMoveEndpointByUnit, uintptr(try.ep), tuCharacter, int32ToPtr(try.n), uintptr(unsafe.Pointer(&moved)))
		rs := rangeRects(c)
		c.Release()
		if moved != 0 && len(rs) > 0 {
			x := rs[0]
			if try.right {
				x = rs[len(rs)-1]
				x.Left = x.Right - 1
			} else {
				x.Right = x.Left + 1
			}
			return x, true
		}
	}
	return rect{}, false
}

var pVariantClear = oleaut32.NewProc("VariantClear")

// variant 是 64 位下的 VARIANT（24 字节）。
type variant struct {
	VT  uint16
	_   [3]uint16
	Val int64
	_   int64
}

const attrIsReadOnly = 40015 // UIA_IsReadOnlyAttributeId

// rangeReadOnly 读文字范围的「只读」属性：known = 提供方回答了（混合或不支持时 false）。
func rangeReadOnly(r com) (ro, known bool) {
	var v variant
	if failed(r.call(trGetAttributeValue, attrIsReadOnly, uintptr(unsafe.Pointer(&v)))) {
		return false, false
	}
	defer pVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	if v.VT != 11 { // VT_BOOL
		return false, false
	}
	return int16(v.Val) != 0, true
}

// firstSelection 取文本模式的第一个选区（光标就是空选区）。
func firstSelection(tp com) com {
	arr := comOut(tp, tpGetSelection)
	if !arr.ok() {
		return com{}
	}
	defer arr.Release()
	if intOut(arr, raLength) < 1 {
		return com{}
	}
	return comOut(arr, raGetElement, 0)
}
