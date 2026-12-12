package main

// Win32 / COM 的最小绑定：只用标准库 syscall，不用 cgo，在 Mac 上就能交叉编译出 exe。

import (
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")
	oleaut32 = syscall.NewLazyDLL("oleaut32.dll")
	version  = syscall.NewLazyDLL("version.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")

	pRegisterClassExW           = user32.NewProc("RegisterClassExW")
	pCreateWindowExW            = user32.NewProc("CreateWindowExW")
	pDefWindowProcW             = user32.NewProc("DefWindowProcW")
	pGetMessageW                = user32.NewProc("GetMessageW")
	pTranslateMessage           = user32.NewProc("TranslateMessage")
	pDispatchMessageW           = user32.NewProc("DispatchMessageW")
	pPostMessageW               = user32.NewProc("PostMessageW")
	pSendMessageW               = user32.NewProc("SendMessageW")
	pSendMessageTimeoutW        = user32.NewProc("SendMessageTimeoutW")
	pPostQuitMessage            = user32.NewProc("PostQuitMessage")
	pRegisterWindowMessageW     = user32.NewProc("RegisterWindowMessageW")
	pShowWindow                 = user32.NewProc("ShowWindow")
	pSetWindowPos               = user32.NewProc("SetWindowPos")
	pGetWindowRect              = user32.NewProc("GetWindowRect")
	pSetWindowRgn               = user32.NewProc("SetWindowRgn")
	pSetLayeredWindowAttributes = user32.NewProc("SetLayeredWindowAttributes")
	pInvalidateRect             = user32.NewProc("InvalidateRect")
	pBeginPaint                 = user32.NewProc("BeginPaint")
	pEndPaint                   = user32.NewProc("EndPaint")
	pGetDC                      = user32.NewProc("GetDC")
	pReleaseDC                  = user32.NewProc("ReleaseDC")
	pFillRect                   = user32.NewProc("FillRect")
	pDrawTextW                  = user32.NewProc("DrawTextW")
	pSetTimer                   = user32.NewProc("SetTimer")
	pKillTimer                  = user32.NewProc("KillTimer")
	pSetCapture                 = user32.NewProc("SetCapture")
	pReleaseCapture             = user32.NewProc("ReleaseCapture")
	pGetCursorPos               = user32.NewProc("GetCursorPos")
	pLoadCursorW                = user32.NewProc("LoadCursorW")
	pSetCursor                  = user32.NewProc("SetCursor")
	pRegisterHotKey             = user32.NewProc("RegisterHotKey")
	pUnregisterHotKey           = user32.NewProc("UnregisterHotKey")
	pCreatePopupMenu            = user32.NewProc("CreatePopupMenu")
	pAppendMenuW                = user32.NewProc("AppendMenuW")
	pTrackPopupMenu             = user32.NewProc("TrackPopupMenu")
	pDestroyMenu                = user32.NewProc("DestroyMenu")
	pSetForegroundWindow        = user32.NewProc("SetForegroundWindow")
	pGetForegroundWindow        = user32.NewProc("GetForegroundWindow")
	pGetWindowThreadProcessId   = user32.NewProc("GetWindowThreadProcessId")
	pGetClassNameW              = user32.NewProc("GetClassNameW")
	pGetWindowTextW             = user32.NewProc("GetWindowTextW")
	pGetGUIThreadInfo           = user32.NewProc("GetGUIThreadInfo")
	pClientToScreen             = user32.NewProc("ClientToScreen")
	pEnumDisplayMonitors        = user32.NewProc("EnumDisplayMonitors")
	pGetMonitorInfoW            = user32.NewProc("GetMonitorInfoW")
	pOpenClipboard              = user32.NewProc("OpenClipboard")
	pCloseClipboard             = user32.NewProc("CloseClipboard")
	pEmptyClipboard             = user32.NewProc("EmptyClipboard")
	pGetClipboardData           = user32.NewProc("GetClipboardData")
	pSetClipboardData           = user32.NewProc("SetClipboardData")
	pGetClipboardSequenceNumber = user32.NewProc("GetClipboardSequenceNumber")
	pSendInput                  = user32.NewProc("SendInput")
	pGetAsyncKeyState           = user32.NewProc("GetAsyncKeyState")
	pCreateIconIndirect         = user32.NewProc("CreateIconIndirect")
	pSetProcessDpiAwarenessCtx  = user32.NewProc("SetProcessDpiAwarenessContext")
	pSetProcessDPIAware         = user32.NewProc("SetProcessDPIAware")
	pGetDpiForSystem            = user32.NewProc("GetDpiForSystem")
	pMessageBoxW                = user32.NewProc("MessageBoxW")

	pCreateFontW           = gdi32.NewProc("CreateFontW")
	pSelectObject          = gdi32.NewProc("SelectObject")
	pDeleteObject          = gdi32.NewProc("DeleteObject")
	pCreateSolidBrush      = gdi32.NewProc("CreateSolidBrush")
	pCreatePen             = gdi32.NewProc("CreatePen")
	pSetTextColor          = gdi32.NewProc("SetTextColor")
	pSetBkMode             = gdi32.NewProc("SetBkMode")
	pRoundRect             = gdi32.NewProc("RoundRect")
	pEllipse               = gdi32.NewProc("Ellipse")
	pCreateRoundRectRgn    = gdi32.NewProc("CreateRoundRectRgn")
	pCreateRectRgn         = gdi32.NewProc("CreateRectRgn")
	pCombineRgn            = gdi32.NewProc("CombineRgn")
	pGetTextExtentPoint32W = gdi32.NewProc("GetTextExtentPoint32W")
	pCreateCompatibleDC    = gdi32.NewProc("CreateCompatibleDC")
	pCreateCompatibleBmp   = gdi32.NewProc("CreateCompatibleBitmap")
	pDeleteDC              = gdi32.NewProc("DeleteDC")
	pBitBlt                = gdi32.NewProc("BitBlt")
	pCreateDIBSection      = gdi32.NewProc("CreateDIBSection")
	pCreateBitmap          = gdi32.NewProc("CreateBitmap")
	pGetStockObject        = gdi32.NewProc("GetStockObject")

	pGetModuleHandleW           = kernel32.NewProc("GetModuleHandleW")
	pGetCurrentThreadId         = kernel32.NewProc("GetCurrentThreadId")
	pOpenProcess                = kernel32.NewProc("OpenProcess")
	pCloseHandle                = kernel32.NewProc("CloseHandle")
	pQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
	pGlobalAlloc                = kernel32.NewProc("GlobalAlloc")
	pGlobalLock                 = kernel32.NewProc("GlobalLock")
	pGlobalUnlock               = kernel32.NewProc("GlobalUnlock")
	pGlobalSize                 = kernel32.NewProc("GlobalSize")
	pCreateMutexW               = kernel32.NewProc("CreateMutexW")

	pShellNotifyIconW       = shell32.NewProc("Shell_NotifyIconW")
	pShellNotifyIconGetRect = shell32.NewProc("Shell_NotifyIconGetRect")
	pShellExecuteW          = shell32.NewProc("ShellExecuteW")

	pCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	pCoCreateInstance = ole32.NewProc("CoCreateInstance")

	pSysFreeString       = oleaut32.NewProc("SysFreeString")
	pSysAllocString      = oleaut32.NewProc("SysAllocString")
	pSysStringLen        = oleaut32.NewProc("SysStringLen")
	pSafeArrayGetUBound  = oleaut32.NewProc("SafeArrayGetUBound")
	pSafeArrayGetLBound  = oleaut32.NewProc("SafeArrayGetLBound")
	pSafeArrayAccessData = oleaut32.NewProc("SafeArrayAccessData")
	pSafeArrayUnaccess   = oleaut32.NewProc("SafeArrayUnaccessData")
	pSafeArrayDestroy    = oleaut32.NewProc("SafeArrayDestroy")

	pGetFileVersionInfoSizeW = version.NewProc("GetFileVersionInfoSizeW")
	pGetFileVersionInfoW     = version.NewProc("GetFileVersionInfoW")
	pVerQueryValueW          = version.NewProc("VerQueryValueW")

	pDwmGetWindowAttribute = dwmapi.NewProc("DwmGetWindowAttribute")
)

const (
	wmDestroy       = 0x0002
	wmPaint         = 0x000F
	wmTimer         = 0x0113
	wmSetCursor     = 0x0020
	wmMouseActivate = 0x0021
	wmHotkey        = 0x0312
	wmMouseMove     = 0x0200
	wmLButtonDown   = 0x0201
	wmLButtonUp     = 0x0202
	wmRButtonUp     = 0x0205
	wmNull          = 0x0000
	wmApp           = 0x8000
	wmCaptureChange = 0x0215

	wsPopup           = 0x80000000
	wsExTopmost       = 0x00000008
	wsExToolWindow    = 0x00000080
	wsExLayered       = 0x00080000
	wsExNoActivate    = 0x08000000
	swHide            = 0
	swShowNoActivate  = 4
	swpNoActivate     = 0x0010
	swpShowWindow     = 0x0040
	swpNoSize         = 0x0001
	hwndTopmost       = ^uintptr(0) // (HWND)-1
	maNoActivate      = 3
	lwaAlpha          = 2
	idcArrow          = 32512
	idcHand           = 32649
	modAlt            = 0x0001
	modControlW       = 0x0002
	modShiftW         = 0x0004
	modWin            = 0x0008
	modNoRepeat       = 0x4000
	mfString          = 0x0000
	mfGrayed          = 0x0001
	mfChecked         = 0x0008
	mfPopup           = 0x0010
	mfSeparator       = 0x0800
	tpmReturnCmd      = 0x0100
	tpmRightButton    = 0x0002
	tpmNoNotify       = 0x0080
	tpmBottomAlign    = 0x0020
	dtLeft            = 0x0000
	dtVCenter         = 0x0004
	dtSingleLine      = 0x0020
	dtWordBreak       = 0x0010
	dtNoPrefix        = 0x0800
	dtCalcRect        = 0x0400
	dtEndEllipsis     = 0x8000
	dtEditControl     = 0x2000
	transparentBk     = 1
	rgnOr             = 2
	cfUnicodeText     = 13
	gmemMoveable      = 0x0002
	inputKeyboard     = 1
	keyEventFKeyUp    = 0x0002
	vkShift           = 0x10
	vkControl         = 0x11
	vkMenu            = 0x12
	vkLWin            = 0x5B
	vkRWin            = 0x5C
	vkRight           = 0x27
	nimAdd            = 0
	nimModify         = 1
	nimDelete         = 2
	nifMessage        = 1
	nifIcon           = 2
	nifTip            = 4
	nifInfo           = 0x10
	processQueryLimit = 0x1000
	nullBrush         = 5
)

type point struct{ X, Y int32 }

type rect struct{ Left, Top, Right, Bottom int32 }

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
	_       uint32
}

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type paintStruct struct {
	Hdc         uintptr
	Erase       int32
	RcPaint     rect
	Restore     int32
	IncUpdate   int32
	RgbReserved [32]byte
}

type monitorInfo struct {
	Size    uint32
	Monitor rect
	Work    rect
	Flags   uint32
}

type guiThreadInfo struct {
	Size          uint32
	Flags         uint32
	HwndActive    uintptr
	HwndFocus     uintptr
	HwndCapture   uintptr
	HwndMenuOwner uintptr
	HwndMoveSize  uintptr
	HwndCaret     uintptr
	RcCaret       rect
}

type keybdInput struct {
	Vk    uint16
	Scan  uint16
	Flags uint32
	Time  uint32
	Extra uintptr
}

// input 是 INPUT 结构（键盘那一支）；联合体按最大的 MOUSEINPUT 补齐。
type input struct {
	Type uint32
	Ki   keybdInput
	_    [8]byte
}

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

type notifyIconData struct {
	Size            uint32
	Hwnd            uintptr
	ID              uint32
	Flags           uint32
	CallbackMessage uint32
	Icon            uintptr
	Tip             [128]uint16
	State           uint32
	StateMask       uint32
	Info            [256]uint16
	Version         uint32
	InfoTitle       [64]uint16
	InfoFlags       uint32
	GuidItem        guid
	BalloonIcon     uintptr
}

type notifyIconIdentifier struct {
	Size     uint32
	Hwnd     uintptr
	ID       uint32
	GuidItem guid
}

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

func u16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

// u16z 把 Go 字符串转成以 0 结尾的 UTF-16（字符串里本身的 \0 会被截断，不报错）。
func u16z(s string) []uint16 {
	a := utf16.Encode([]rune(s))
	for i, c := range a {
		if c == 0 {
			a = a[:i]
			break
		}
	}
	return append(a, 0)
}

func fromU16(p *uint16) string {
	if p == nil {
		return ""
	}
	n := 0
	for ptr := unsafe.Pointer(p); *(*uint16)(ptr) != 0; n++ {
		ptr = unsafe.Add(ptr, 2)
	}
	return string(utf16.Decode(unsafe.Slice(p, n)))
}

// copyU16 把 s 写进定长数组（托盘提示等），超长截断。
func copyU16(dst []uint16, s string) {
	a := utf16.Encode([]rune(s))
	n := min(len(a), len(dst)-1)
	copy(dst, a[:n])
	dst[n] = 0
}

func rgbColor(hex uint32) uintptr {
	r, g, b := (hex>>16)&0xff, (hex>>8)&0xff, hex&0xff
	return uintptr(r | g<<8 | b<<16)
}

func currentThreadID() uint32 {
	id, _, _ := pGetCurrentThreadId.Call()
	return uint32(id)
}

func loword(v uintptr) int { return int(int16(v & 0xffff)) }
func hiword(v uintptr) int { return int(int16((v >> 16) & 0xffff)) }

// sysPtr 把系统调用返回的地址（不归 Go 管的内存，比如 GlobalLock 的结果）当指针用。
func sysPtr(u uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&u)) }
