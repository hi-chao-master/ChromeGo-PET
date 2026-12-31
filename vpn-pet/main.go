// ChromeGo VPN 静默守护 + 桌面悬浮按钮
// 用 Go 原生 Win32 API 实现，单文件 exe，无外部依赖。
package main

import (
	"bufio"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

// ---------------- Win32 常量 ----------------
const (
	WS_POPUP         = 0x80000000
	WS_VISIBLE       = 0x10000000
	WS_EX_TOPMOST    = 0x00000008
	WS_EX_TOOLWINDOW = 0x00000080
	WS_EX_LAYERED    = 0x00080000
	LWA_COLORKEY     = 0x00000001
	CS_HREDRAW       = 0x00000001
	CS_VREDRAW       = 0x00000002
	CS_DBLCLKS       = 0x00000008

	WM_NULL           = 0x0000
	WM_DESTROY        = 0x0002
	WM_CLOSE          = 0x0010
	WM_CONTEXTMENU    = 0x007B
	WM_PAINT          = 0x000F
	WM_ERASEBKGND     = 0x0014
	WM_MOUSEMOVE      = 0x0200
	WM_LBUTTONDOWN    = 0x0201
	WM_LBUTTONUP      = 0x0202
	WM_LBUTTONDBLCLK  = 0x0203
	WM_RBUTTONUP      = 0x0205
	WM_CAPTURECHANGED = 0x0215
	WM_DRAWITEM       = 0x002B
	WM_MEASUREITEM    = 0x002C
	WM_USER           = 0x0400
	WM_APP_STATUS     = 0x8001

	MF_STRING                        = 0x00000000
	MF_GRAYED                        = 0x00000001
	MF_DISABLED                      = 0x00000002
	MF_OWNERDRAW                     = 0x00000100
	TPM_RETURNCMD                    = 0x00000100
	TPM_LEFTALIGN                    = 0x00000000
	ODS_SELECTED                     = 0x00000001
	SWP_NOACTIVATE                   = 0x0010
	SM_CXSCREEN                      = 0
	SM_CYSCREEN                      = 1
	SWP_NOSIZE                       = 0x0001
	SWP_NOMOVE                       = 0x0002
	SWP_NOZORDER                     = 0x0004
	SWP_SHOWWINDOW                   = 0x0040
	CREATE_NO_WINDOW                 = 0x08000000
	NIM_ADD                          = 0x00000000
	NIM_MODIFY                       = 0x00000001
	NIM_DELETE                       = 0x00000002
	NIF_MESSAGE                      = 0x00000001
	NIF_ICON                         = 0x00000002
	NIF_TIP                          = 0x00000004
	IDI_APPLICATION                  = 32512
	INTERNET_OPTION_REFRESH          = 37
	INTERNET_OPTION_SETTINGS_CHANGED = 39
)

// ---------------- Win32 结构 ----------------
type WNDCLASSEXW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type RECT struct {
	Left, Top, Right, Bottom int32
}

type PAINTSTRUCT struct {
	hdc         uintptr
	fErase      int32
	rcPaint     RECT
	fRestore    int32
	fIncUpdate  int32
	rgbReserved [32]byte
}

type POINT struct {
	X, Y int32
}

type MSG struct {
	HWND    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
}

type SIZE struct {
	CX, CY int32
}

type MEASUREITEMSTRUCT struct {
	CtlType    uint32
	CtlID      uint32
	itemID     uint32
	itemWidth  uint32
	itemHeight uint32
	itemData   uintptr
}

type DRAWITEMSTRUCT struct {
	CtlType    uint32
	CtlID      uint32
	itemID     uint32
	itemAction uint32
	itemState  uint32
	hwndItem   uintptr
	hDC        uintptr
	rcItem     RECT
	itemData   uintptr
}

type BLENDFUNCTION struct {
	BlendOp             byte
	BlendFlags          byte
	SourceConstantAlpha byte
	AlphaFormat         byte
}

type BITMAPINFOHEADER struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type BITMAPINFO struct {
	bmiHeader BITMAPINFOHEADER
	bmiColors [3]uint32
}

type NOTIFYICONDATAW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uTimeout         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     uintptr
}

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	wininet  = syscall.NewLazyDLL("wininet.dll")

	procRegisterClassExW       = user32.NewProc("RegisterClassExW")
	procCreateWindowExW        = user32.NewProc("CreateWindowExW")
	procGetMessageW            = user32.NewProc("GetMessageW")
	procTranslateMessage       = user32.NewProc("TranslateMessage")
	procDispatchMessageW       = user32.NewProc("DispatchMessageW")
	procDefWindowProcW         = user32.NewProc("DefWindowProcW")
	procBeginPaint             = user32.NewProc("BeginPaint")
	procEndPaint               = user32.NewProc("EndPaint")
	procGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	procSetWindowPos           = user32.NewProc("SetWindowPos")
	procCreatePopupMenu        = user32.NewProc("CreatePopupMenu")
	procAppendMenuW            = user32.NewProc("AppendMenuW")
	procTrackPopupMenu         = user32.NewProc("TrackPopupMenu")
	procDestroyMenu            = user32.NewProc("DestroyMenu")
	procGetCursorPos           = user32.NewProc("GetCursorPos")
	procGetWindowRect          = user32.NewProc("GetWindowRect")
	procLoadIconW              = user32.NewProc("LoadIconW")
	procLoadCursorW            = user32.NewProc("LoadCursorW")
	procSetLayeredWindowAttrs  = user32.NewProc("SetLayeredWindowAttributes")
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procCreateSolidBrush       = gdi32.NewProc("CreateSolidBrush")
	procCreatePen              = gdi32.NewProc("CreatePen")
	procEllipse                = gdi32.NewProc("Ellipse")
	procRectangle              = gdi32.NewProc("Rectangle")
	procCreateRoundRectRgn     = gdi32.NewProc("CreateRoundRectRgn")
	procCreateDIBSection       = gdi32.NewProc("CreateDIBSection")
	procSetBkColor             = gdi32.NewProc("SetBkColor")
	procSetBkMode              = gdi32.NewProc("SetBkMode")
	procSetTextColor           = gdi32.NewProc("SetTextColor")
	procCreateFontW            = gdi32.NewProc("CreateFontW")
	procTextOutW               = gdi32.NewProc("TextOutW")
	procGetTextExtentPoint32W  = gdi32.NewProc("GetTextExtentPoint32W")
	procPostMessageW           = user32.NewProc("PostMessageW")
	procInvalidateRect         = user32.NewProc("InvalidateRect")
	procSetProcessDPIAware     = user32.NewProc("SetProcessDPIAware")
	procSetCapture             = user32.NewProc("SetCapture")
	procReleaseCapture         = user32.NewProc("ReleaseCapture")
	procSetWindowRgn           = user32.NewProc("SetWindowRgn")
	procUpdateLayeredWindow    = user32.NewProc("UpdateLayeredWindow")
	procFillRect               = user32.NewProc("FillRect")
	procGetDC                  = user32.NewProc("GetDC")
	procReleaseDC              = user32.NewProc("ReleaseDC")
	procSetForegroundWindow    = user32.NewProc("SetForegroundWindow")
	procRegisterWindowMessageW = user32.NewProc("RegisterWindowMessageW")

	procGetCurrentProcess        = kernel32.NewProc("GetCurrentProcess")
	procGetModuleHandleW         = kernel32.NewProc("GetModuleHandleW")
	procExitProcess              = kernel32.NewProc("ExitProcess")
	procCreateToolhelp32Snapshot = kernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32FirstW          = kernel32.NewProc("Process32FirstW")
	procProcess32NextW           = kernel32.NewProc("Process32NextW")
	procOpenProcess              = kernel32.NewProc("OpenProcess")
	procTerminateProcess         = kernel32.NewProc("TerminateProcess")
	procOpenProcessToken         = advapi32.NewProc("OpenProcessToken")
	procGetTokenInformation      = advapi32.NewProc("GetTokenInformation")
	procRegOpenKeyExW            = advapi32.NewProc("RegOpenKeyExW")
	procRegQueryValueExW         = advapi32.NewProc("RegQueryValueExW")
	procRegSetValueExW           = advapi32.NewProc("RegSetValueExW")
	procRegDeleteValueW          = advapi32.NewProc("RegDeleteValueW")
	procRegCloseKey              = advapi32.NewProc("RegCloseKey")
	procCloseHandle              = kernel32.NewProc("CloseHandle")
	procShellExecuteW            = shell32.NewProc("ShellExecuteW")
	procShellNotifyIconW         = shell32.NewProc("Shell_NotifyIconW")
	procInternetSetOptionW       = wininet.NewProc("InternetSetOptionW")
)

func utf16Ptr(s string) *uint16 {
	u := utf16.Encode([]rune(s))
	if len(u) == 0 {
		return nil
	}
	return &u[0]
}

func rgb(r, g, b byte) uint32 {
	return uint32(r) | uint32(g)<<8 | uint32(b)<<16
}

func i64(v int64) uintptr { return uintptr(v) }

// ---------------- 协议清单（从 10 个 .cmd 解析） ----------------
type Proto struct {
	ID       int
	Name     string
	Script   string // 对应 .cmd 脚本文件名，用于界面展示
	Dir      string
	Exe      string
	Args     []string
	Extra    []Step // 额外启动步骤（mieru）
	ProxyTyp string // "socks5" / "http" / "auto"
	Port     int
	Special  string // "psiphon"
}

type Step struct {
	Exe  string
	Args []string
}

var appDir string
var logPath string
var testMode = "false"  // 仅用于编译测试副本：-ldflags "-X main.testMode=true"
var noElevate = "false" // 仅用于编译测试副本：跳过提权以验证进程清理

func buildProtos() []Proto {
	abs := func(rel ...string) string {
		p := make([]string, 0, len(rel)+1)
		p = append(p, appDir)
		p = append(p, rel...)
		return filepath.Join(p...)
	}
	list := []Proto{
		{ID: 1, Name: "Clash.Meta", Script: "1.clash.meta翻墙.cmd", Dir: abs("clash.meta"),
			Exe:  abs("clash.meta", "clash.meta-windows-386.exe"),
			Args: []string{"-d", abs("clash.meta")}, ProxyTyp: "http", Port: 7890},
		{ID: 2, Name: "Xray", Script: "2.Xray翻墙.cmd", Dir: abs("Xray"),
			Exe:  abs("Xray", "xray.exe"),
			Args: []string{"-c", abs("Xray", "config.json")}, ProxyTyp: "socks5", Port: 1080},
		{ID: 3, Name: "Hysteria", Script: "3.hysteria翻墙.cmd", Dir: abs("hysteria"),
			Exe:  abs("hysteria", "hysteria-tun-windows-6.0-386.exe"),
			Args: []string{"-c", abs("hysteria", "config.json")}, ProxyTyp: "socks5", Port: 1080},
		{ID: 4, Name: "Sing-box", Script: "4.singbox翻墙.cmd", Dir: abs("singbox"),
			Exe:  abs("singbox", "sing-box.exe"),
			Args: []string{"run", "-c", abs("singbox", "config.json")}, ProxyTyp: "socks5", Port: 1080},
		{ID: 5, Name: "NaiveProxy", Script: "5.naiveproxy翻墙.cmd", Dir: abs("naiveproxy"),
			Exe:  abs("naiveproxy", "naive.exe"),
			Args: []string{abs("naiveproxy", "config.json")}, ProxyTyp: "socks5", Port: 1080},
		{ID: 6, Name: "Hysteria2", Script: "6.hysteria2翻墙.cmd", Dir: abs("hysteria2"),
			Exe:  abs("hysteria2", "hysteria2.exe"),
			Args: []string{"-c", abs("hysteria2", "config.json")}, ProxyTyp: "socks5", Port: 1080},
		{ID: 7, Name: "Juicity", Script: "7.juicity翻墙.cmd", Dir: abs("juicity"),
			Exe:  abs("juicity", "juicity-client.exe"),
			Args: []string{"run", "-c", abs("juicity", "config.json")}, ProxyTyp: "socks5", Port: 1080},
		{ID: 8, Name: "Mieru", Script: "8.mieru翻墙.cmd", Dir: abs("mieru"),
			Exe:      abs("mieru", "mieru.exe"),
			Args:     []string{"apply", "config", abs("mieru", "config.json")},
			Extra:    []Step{{Exe: abs("mieru", "mieru.exe"), Args: []string{"start"}}},
			ProxyTyp: "socks5", Port: 3080},
	}
	// 严格按脚本编号 1→8 升序探测，避免目录字符串排序造成 1,10,2... 的乱序
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list
}

var protos []Proto

func logf(format string, args ...interface{}) {
	if logPath == "" {
		return
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "[%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
}

// ---------------- 提权 ----------------
func isElevated() bool {
	var tok syscall.Handle
	cur, _, _ := procGetCurrentProcess.Call()
	r, _, _ := procOpenProcessToken.Call(cur, 0x0008, uintptr(unsafe.Pointer(&tok)))
	if r == 0 {
		return false
	}
	defer procCloseHandle.Call(uintptr(tok))
	var elevation uint32
	var retLen uint32
	r, _, _ = procGetTokenInformation.Call(uintptr(tok), 20, uintptr(unsafe.Pointer(&elevation)), 4, uintptr(unsafe.Pointer(&retLen)))
	return r != 0 && elevation != 0
}

func elevateSelf() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	r, _, _ := procShellExecuteW.Call(0, strPtr("runas"), strPtr(exe), 0, 0, 1)
	return r > 32
}

// ---------------- 状态与记忆 ----------------
type State struct {
	OK             bool
	ProtoID        int
	ProtoName      string
	Script         string // 当前正在测试 / 已成功的脚本文件名
	Busy           bool
	Message        string
	ChromeLaunched bool
	ProxyTyp       string
	ProxyAddr      string
}

type Memory struct {
	LastOK    int    `json:"last_ok"`
	LastName  string `json:"last_ok_name"`
	UpdatedAt string `json:"updated_at"`
}

var (
	stateMu              sync.Mutex
	st                   = State{Message: "正在初始化..."}
	mem                  Memory
	memPath              string
	hwndMain             uintptr
	appIcon              uintptr // 程序图标（内嵌 logo.ico，资源 ID 1）
	curProc              *os.Process
	curProc2             *os.Process
	origProxyEnableDword uint32
	origProxyEnableOK    bool
	origProxyServer      = ""
	proxyChanged         = false
	failStreak           = 0
	abortConnect         int32
	manualStop           = false
	msgTaskbarCreated    uint32
)

var strCache = map[string]*uint16{}

func strPtr(s string) uintptr {
	if p, ok := strCache[s]; ok {
		return uintptr(unsafe.Pointer(p))
	}
	u := utf16.Encode(append([]rune(s), 0))
	p := &u[0]
	strCache[s] = p
	return uintptr(unsafe.Pointer(p))
}

var fontFacePtr = utf16Ptr("Microsoft YaHei")

func getState() State {
	stateMu.Lock()
	defer stateMu.Unlock()
	return st
}

func setState(fn func(*State)) {
	stateMu.Lock()
	fn(&st)
	stateMu.Unlock()
	notifyUI()
}

func notifyUI() {
	if hwndMain != 0 {
		procPostMessageW.Call(hwndMain, WM_APP_STATUS, 0, 0)
	}
}

func loadMemory() {
	memPath = filepath.Join(appDir, "vpn_state.json")
	data, err := os.ReadFile(memPath)
	if err != nil {
		return
	}
	if err := json.Unmarshal(data, &mem); err != nil {
		logf("读取记忆失败: %v", err)
	}
	// 记忆中的协议必须仍在 1~8 探测列表内
	valid := false
	for _, p := range protos {
		if p.ID == mem.LastOK {
			valid = true
			break
		}
	}
	if !valid {
		mem = Memory{}
	}
}

func saveMemory(id int, name string) {
	mem = Memory{LastOK: id, LastName: name, UpdatedAt: time.Now().Format("2006-01-02 15:04:05")}
	b, err := json.MarshalIndent(mem, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(memPath, b, 0644)
}

// ---------------- 注册表直读（无 reg.exe 依赖） ----------------
const (
	HKEY_CURRENT_USER  = uintptr(0x80000001)
	HKEY_LOCAL_MACHINE = uintptr(0x80000002)
	KEY_QUERY_VALUE    = uintptr(0x0001)
	KEY_SET_VALUE      = uintptr(0x0002)
	REG_SZ             = 1
	REG_EXPAND_SZ      = 2
	REG_DWORD          = 4
)

func regOpen(root uintptr, path string) (syscall.Handle, bool) {
	pathU := utf16.Encode(append([]rune(path), 0))
	var h syscall.Handle
	r, _, _ := procRegOpenKeyExW.Call(root, uintptr(unsafe.Pointer(&pathU[0])), 0, KEY_QUERY_VALUE|KEY_SET_VALUE, uintptr(unsafe.Pointer(&h)))
	if r != 0 {
		return 0, false
	}
	return h, true
}

func regQueryStr(root uintptr, path, name string) string {
	h, ok := regOpen(root, path)
	if !ok {
		return ""
	}
	defer procRegCloseKey.Call(uintptr(h))
	nameU := utf16.Encode(append([]rune(name), 0))
	var typ, size uint32
	r, _, _ := procRegQueryValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(&nameU[0])), 0, uintptr(unsafe.Pointer(&typ)), 0, uintptr(unsafe.Pointer(&size)))
	if r != 0 || size == 0 || size > 65536 {
		return ""
	}
	buf := make([]byte, size+4)
	r, _, _ = procRegQueryValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(&nameU[0])), 0, uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r != 0 {
		return ""
	}
	if typ == REG_SZ || typ == REG_EXPAND_SZ {
		u := unsafe.Slice((*uint16)(unsafe.Pointer(&buf[0])), len(buf)/2)
		return strings.TrimRight(string(utf16.Decode(u)), "\x00")
	}
	return ""
}

func regQueryDword(root uintptr, path, name string) (uint32, bool) {
	h, ok := regOpen(root, path)
	if !ok {
		return 0, false
	}
	defer procRegCloseKey.Call(uintptr(h))
	nameU := utf16.Encode(append([]rune(name), 0))
	var typ, size, val uint32
	size = 4
	r, _, _ := procRegQueryValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(&nameU[0])), 0, uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&val)), uintptr(unsafe.Pointer(&size)))
	return val, r == 0 && typ == REG_DWORD
}

func regSetDword(root uintptr, path, name string, val uint32) {
	h, ok := regOpen(root, path)
	if !ok {
		return
	}
	defer procRegCloseKey.Call(uintptr(h))
	nameU := utf16.Encode(append([]rune(name), 0))
	procRegSetValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(&nameU[0])), 0, REG_DWORD, uintptr(unsafe.Pointer(&val)), 4)
}

func regSetString(root uintptr, path, name, val string) {
	h, ok := regOpen(root, path)
	if !ok {
		return
	}
	defer procRegCloseKey.Call(uintptr(h))
	nameU := utf16.Encode(append([]rune(name), 0))
	valU := utf16.Encode(append([]rune(val), 0))
	procRegSetValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(&nameU[0])), 0, REG_SZ,
		uintptr(unsafe.Pointer(&valU[0])), uintptr(len(valU)*2))
}

func regDeleteValue(root uintptr, path, name string) {
	h, ok := regOpen(root, path)
	if !ok {
		return
	}
	defer procRegCloseKey.Call(uintptr(h))
	nameU := utf16.Encode(append([]rune(name), 0))
	procRegDeleteValueW.Call(uintptr(h), uintptr(unsafe.Pointer(&nameU[0])))
}

const iePath = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

func refreshSystemProxy() {
	procInternetSetOptionW.Call(0, INTERNET_OPTION_SETTINGS_CHANGED, 0, 0)
	procInternetSetOptionW.Call(0, INTERNET_OPTION_REFRESH, 0, 0)
}

func snapshotSystemProxy() {
	origProxyEnableDword, origProxyEnableOK = regQueryDword(HKEY_CURRENT_USER, iePath, "ProxyEnable")
	origProxyServer = regQueryStr(HKEY_CURRENT_USER, iePath, "ProxyServer")
}

func restoreSystemProxy() {
	if !proxyChanged {
		return
	}
	if origProxyEnableOK {
		regSetDword(HKEY_CURRENT_USER, iePath, "ProxyEnable", origProxyEnableDword)
	}
	if origProxyServer != "" {
		regSetString(HKEY_CURRENT_USER, iePath, "ProxyServer", origProxyServer)
	} else {
		regDeleteValue(HKEY_CURRENT_USER, iePath, "ProxyServer")
	}
	refreshSystemProxy()
	proxyChanged = false
}

func systemProxyAddr() string {
	en, ok := regQueryDword(HKEY_CURRENT_USER, iePath, "ProxyEnable")
	server := regQueryStr(HKEY_CURRENT_USER, iePath, "ProxyServer")
	if !ok || en == 0 || server == "" {
		return ""
	}
	if i := strings.Index(server, "="); i >= 0 {
		return strings.TrimSpace(server[i+1:])
	}
	return strings.TrimSpace(server)
}

// ---------------- 进程启动与清理 ----------------
func startProcess(exe string, args []string, workDir string) (*os.Process, error) {
	if _, err := os.Stat(exe); err != nil {
		return nil, fmt.Errorf("程序不存在: %s", exe)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = workDir
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: CREATE_NO_WINDOW}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Process, nil
}

const (
	TH32CS_SNAPPROCESS = 0x00000002
	PROCESS_TERMINATE  = 0x0001
)

type PROCESSENTRY32W struct {
	dwSize              uint32
	cntUsage            uint32
	th32ProcessID       uint32
	th32DefaultHeapID   uintptr
	th32ModuleID        uint32
	cntThreads          uint32
	th32ParentProcessID uint32
	pcPriClassBase      int32
	dwFlags             uint32
	szExeFile           [260]uint16
}

func listProcesses() []PROCESSENTRY32W {
	var list []PROCESSENTRY32W
	snap, _, _ := procCreateToolhelp32Snapshot.Call(TH32CS_SNAPPROCESS, 0)
	if snap == 0 || snap == ^uintptr(0) {
		return list
	}
	defer procCloseHandle.Call(snap)
	var pe PROCESSENTRY32W
	pe.dwSize = uint32(unsafe.Sizeof(pe))
	ok, _, _ := procProcess32FirstW.Call(snap, uintptr(unsafe.Pointer(&pe)))
	for ok != 0 {
		list = append(list, pe)
		ok, _, _ = procProcess32NextW.Call(snap, uintptr(unsafe.Pointer(&pe)))
	}
	return list
}

func killTree(pid uint32, depth int) {
	if pid == 0 || depth > 8 {
		return
	}
	for _, pe := range listProcesses() {
		if pe.th32ParentProcessID == pid && pe.th32ProcessID != pid {
			killTree(pe.th32ProcessID, depth+1)
		}
	}
	h, _, _ := procOpenProcess.Call(PROCESS_TERMINATE, 0, uintptr(pid))
	if h != 0 {
		procTerminateProcess.Call(h, 1)
		procCloseHandle.Call(h)
	}
}

func killByName(name string, exceptPid uint32) {
	name = strings.ToLower(name)
	for _, pe := range listProcesses() {
		if pe.th32ProcessID == exceptPid || pe.th32ProcessID == 0 {
			continue
		}
		u := unsafe.Slice((*uint16)(unsafe.Pointer(&pe.szExeFile[0])), len(pe.szExeFile))
		exe := strings.ToLower(string(utf16.Decode(u)))
		exe = strings.TrimRight(exe, "\x00")
		if exe == name {
			killTree(pe.th32ProcessID, 0)
		}
	}
}

func killAllManaged() {
	killByName("ChromeGo-VPN.exe", uint32(os.Getpid()))
	for _, p := range protos {
		killByName(filepath.Base(p.Exe), 0)
		for _, step := range p.Extra {
			killByName(filepath.Base(step.Exe), 0)
		}
	}
}

func stopProcess(p *os.Process) {
	if p == nil {
		return
	}
	killTree(uint32(p.Pid), 0)
	ch := make(chan error, 1)
	go func() { _, err := p.Wait(); ch <- err }()
	select {
	case <-ch:
	case <-time.After(800 * time.Millisecond):
	}
}

func stopCurrent() {
	stopProcess(curProc)
	stopProcess(curProc2)
	curProc = nil
	curProc2 = nil
	restoreSystemProxy()
}

// ---------------- SOCKS5 / HTTP CONNECT 代理拨号 ----------------
func dialSocks5(proxyAddr, host string, port uint16, deadline time.Time) (net.Conn, error) {
	c, err := net.DialTimeout("tcp", proxyAddr, time.Until(deadline))
	if err != nil {
		return nil, err
	}
	c.SetDeadline(deadline)
	if _, err := c.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		c.Close()
		return nil, err
	}
	var greet [2]byte
	if _, err := io.ReadFull(c, greet[:]); err != nil {
		c.Close()
		return nil, err
	}
	if greet[0] != 0x05 || greet[1] == 0xFF {
		c.Close()
		return nil, fmt.Errorf("socks5 握手失败")
	}
	req := []byte{0x05, 0x01, 0x00, 0x03, byte(len(host))}
	req = append(req, host...)
	req = append(req, byte(port>>8), byte(port&0xff))
	if _, err := c.Write(req); err != nil {
		c.Close()
		return nil, err
	}
	var hdr [4]byte
	if _, err := io.ReadFull(c, hdr[:]); err != nil {
		c.Close()
		return nil, err
	}
	if hdr[1] != 0x00 {
		c.Close()
		return nil, fmt.Errorf("socks5 connect 拒绝: %d", hdr[1])
	}
	// hdr[3] 即 ATYP，随后直接是 BND.ADDR + BND.PORT
	switch hdr[3] {
	case 0x01:
		_, err = io.ReadFull(c, make([]byte, 6))
	case 0x03:
		var l [1]byte
		_, err = io.ReadFull(c, l[:])
		if err == nil {
			_, err = io.ReadFull(c, make([]byte, int(l[0])+2))
		}
	case 0x04:
		_, err = io.ReadFull(c, make([]byte, 18))
	default:
		err = fmt.Errorf("socks5 未知地址类型: %d", hdr[3])
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func dialHTTPProxy(proxyAddr, target string, deadline time.Time) (net.Conn, error) {
	c, err := net.DialTimeout("tcp", proxyAddr, time.Until(deadline))
	if err != nil {
		return nil, err
	}
	c.SetDeadline(deadline)
	_, err = fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	if err != nil {
		c.Close()
		return nil, err
	}
	r := bufio.NewReader(c)
	line, err := r.ReadString('\n')
	if err != nil || !strings.Contains(line, " 200 ") {
		c.Close()
		return nil, fmt.Errorf("HTTP CONNECT 失败: %s", line)
	}
	for {
		line, err = r.ReadString('\n')
		if err != nil || line == "\r\n" || line == "\n" {
			break
		}
	}
	return c, nil
}

func probeGoogle(proxyTyp, proxyAddr string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	var conn net.Conn
	var err error
	target := "www.google.com:443"
	switch proxyTyp {
	case "socks5":
		conn, err = dialSocks5(proxyAddr, "www.google.com", 443, deadline)
	case "http":
		conn, err = dialHTTPProxy(proxyAddr, target, deadline)
	default:
		conn, err = net.DialTimeout("tcp", target, time.Until(deadline))
	}
	if err != nil {
		return false
	}
	defer conn.Close()
	conn.SetDeadline(deadline)
	tlsConn := tls.Client(conn, &tls.Config{ServerName: "www.google.com", InsecureSkipVerify: true})
	if err := tlsConn.Handshake(); err != nil {
		return false
	}
	defer tlsConn.Close()
	// 用 generate_204 探测：避免首页返回 302（验证码/地区跳转）被误判为失败
	req := "GET /generate_204 HTTP/1.1\r\nHost: www.google.com\r\nUser-Agent: Mozilla/5.0 (Windows NT 10.0; Win64; x64)\r\nAccept: */*\r\nConnection: close\r\n\r\n"
	if _, err := io.WriteString(tlsConn, req); err != nil {
		return false
	}
	buf := make([]byte, 16384)
	n, err := tlsConn.Read(buf)
	if err != nil && n == 0 {
		return false
	}
	resp := strings.ToLower(string(buf[:n]))
	if strings.Contains(resp, " 204 ") || strings.Contains(resp, "204 no content") {
		return true
	}
	if strings.Contains(resp, "200 ok") && (strings.Contains(resp, "google") || strings.Contains(resp, "gstatic")) {
		return true
	}
	// 部分出口 IP 会被 Google 302 到 /sorry/ 或地区页；只要响应头来自 Google 即认为链路可用
	return strings.Contains(resp, " 30") && (strings.Contains(resp, "location:") || strings.Contains(resp, "google"))
}

func waitPort(addr string, timeout time.Duration) bool {
	end := time.Now().Add(timeout)
	for time.Now().Before(end) {
		c, err := net.DialTimeout("tcp", addr, 400*time.Millisecond)
		if err == nil {
			c.Close()
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}

// ---------------- Chrome 启动 ----------------
func findChrome() string {
	local := filepath.Join(appDir, "Browser", "chrome.exe")
	if _, err := os.Stat(local); err == nil {
		return local
	}
	for _, p := range []string{
		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
	} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if p := regQueryStr(HKEY_LOCAL_MACHINE, `Software\Microsoft\Windows\CurrentVersion\App Paths`, "chrome.exe"); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func launchChrome(proxyTyp, proxyAddr string) {
	chrome := findChrome()
	if chrome == "" {
		logf("未找到 Chrome")
		return
	}
	url := "https://www.google.com"
	var proxyFlag string
	if proxyTyp == "socks5" {
		proxyFlag = "socks5://" + proxyAddr
	} else if proxyTyp == "http" {
		proxyFlag = proxyAddr
	}
	args := []string{
		"--user-data-dir=" + filepath.Join(appDir, "chrome-user-data"),
	}
	if proxyFlag != "" {
		args = append(args, "--proxy-server="+proxyFlag)
	}
	args = append(args, url)
	cmd := exec.Command(chrome, args...)
	cmd.Dir = appDir
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: CREATE_NO_WINDOW}
	if err := cmd.Start(); err != nil {
		logf("启动 Chrome 失败: %v", err)
		return
	}
	logf("已启动 Chrome: %s (%s)", chrome, proxyFlag)
	setState(func(s *State) { s.ChromeLaunched = true })
}

// ---------------- 协议尝试 ----------------
func tryProto(p Proto) (bool, string, string) {
	logf("尝试协议 %d: %s", p.ID, p.Name)
	stopCurrent()
	killByName(filepath.Base(p.Exe), 0)
	for _, step := range p.Extra {
		killByName(filepath.Base(step.Exe), 0)
	}

	pr, err := startProcess(p.Exe, p.Args, p.Dir)
	if err != nil {
		logf("启动 %s 失败: %v", p.Name, err)
		return false, "", ""
	}
	curProc = pr
	if len(p.Extra) > 0 {
		for _, step := range p.Extra {
			pr2, err := startProcess(step.Exe, step.Args, p.Dir)
			if err != nil {
				logf("启动 %s 附加进程失败: %v", p.Name, err)
				stopCurrent()
				return false, "", ""
			}
			curProc2 = pr2
		}
	}

	proxyTyp := p.ProxyTyp
	proxyAddr := fmt.Sprintf("127.0.0.1:%d", p.Port)

	if p.Special == "psiphon" {
		// 对应 setting.vbs 的 sleep 5000，等待 psiphon 建立本地代理并写系统设置
		proxyChanged = true
		time.Sleep(5500 * time.Millisecond)
		addr := systemProxyAddr()
		if addr != "" {
			proxyAddr = addr
			proxyTyp = "http"
			proxyChanged = true
		}
		candidates := []struct{ typ, addr string }{{proxyTyp, proxyAddr}}
		if addr == "" {
			candidates = append(candidates,
				struct{ typ, addr string }{"http", "127.0.0.1:8080"},
				struct{ typ, addr string }{"socks5", "127.0.0.1:1080"},
				struct{ typ, addr string }{"http", "127.0.0.1:1080"},
			)
		}
		for _, c := range candidates {
			if probeGoogle(c.typ, c.addr, 7*time.Second) {
				logf("协议 %s 成功: %s %s", p.Name, c.typ, c.addr)
				return true, c.typ, c.addr
			}
		}
		stopCurrent()
		return false, "", ""
	}

	if !waitPort(proxyAddr, 5*time.Second) {
		logf("协议 %s 端口未就绪: %s", p.Name, proxyAddr)
		stopCurrent()
		return false, "", ""
	}
	if probeGoogle(proxyTyp, proxyAddr, 8*time.Second) {
		logf("协议 %s 成功: %s %s", p.Name, proxyTyp, proxyAddr)
		return true, proxyTyp, proxyAddr
	}
	stopCurrent()
	return false, "", ""
}

func onSuccess(p Proto, typ, addr string, openChrome bool) {
	setState(func(s *State) {
		s.OK = true
		s.ProtoID = p.ID
		s.ProtoName = p.Name
		s.Script = p.Script
		s.Busy = false
		s.Message = "VPN 已开启 · " + p.Script + " · " + strings.ToUpper(typ) + " " + addr
		s.ProxyTyp = typ
		s.ProxyAddr = addr
	})
	saveMemory(p.ID, p.Name)
	failStreak = 0
	if openChrome && !getState().ChromeLaunched {
		launchChrome(typ, addr)
	}
}

func connectLoop(force bool) {
	s := getState()
	if s.Busy {
		return
	}
	if testMode == "true" {
		setState(func(s *State) { s.Busy = true; s.Message = "测试模式：模拟连接中" })
		logf("测试模式：模拟连接")
		return
	}
	manualStop = false
	atomic.StoreInt32(&abortConnect, 0)
	setState(func(s *State) { s.Busy = true; s.Script = ""; s.Message = "正在检测可用协议..." })

	last := mem.LastOK
	if last > 0 {
		for _, p := range protos {
			if p.ID == last {
				if atomic.LoadInt32(&abortConnect) != 0 {
					stopCurrent()
					return
				}
				setState(func(s *State) { s.Script = p.Script; s.Message = "测试 " + p.Script })
				if ok, typ, addr := tryProto(p); ok {
					if atomic.LoadInt32(&abortConnect) != 0 {
						stopCurrent()
						return
					}
					onSuccess(p, typ, addr, force)
					return
				}
				break
			}
		}
	}

	for _, p := range protos {
		if p.ID == last {
			continue
		}
		if atomic.LoadInt32(&abortConnect) != 0 {
			stopCurrent()
			return
		}
		setState(func(s *State) { s.Script = p.Script; s.Message = "测试 " + p.Script })
		if ok, typ, addr := tryProto(p); ok {
			if atomic.LoadInt32(&abortConnect) != 0 {
				stopCurrent()
				return
			}
			onSuccess(p, typ, addr, force)
			return
		}
	}

	stopCurrent()
	setState(func(s *State) {
		s.OK = false
		s.ProtoID = 0
		s.ProtoName = ""
		s.Script = ""
		s.Busy = false
		s.Message = "全部协议不可用，稍后自动重试"
	})
	logf("全部协议尝试失败")
}

func stopVPN(byUser bool) {
	if byUser {
		atomic.StoreInt32(&abortConnect, 1)
		manualStop = true
	}
	stopCurrent()
	setState(func(s *State) {
		s.OK = false
		s.ProtoID = 0
		s.ProtoName = ""
		s.Script = ""
		s.Busy = false
		s.Message = "VPN 已关闭"
		s.ChromeLaunched = false
	})
	if byUser {
		logf("用户手动停止代理")
	}
}

func backgroundLoop() {
	if testMode == "true" {
		setState(func(s *State) { s.Message = "测试模式" })
		logf("测试模式：跳过实际协议探测")
		return
	}
	// 启动后延迟 1 秒自动连接
	time.Sleep(1 * time.Second)
	connectLoop(false)

	ticker := time.NewTicker(30 * time.Second)
	for range ticker.C {
		s := getState()
		if s.Busy {
			continue
		}
		if s.OK && s.ProtoID > 0 && s.ProxyAddr != "" {
			if probeGoogle(s.ProxyTyp, s.ProxyAddr, 8*time.Second) {
				failStreak = 0
				continue
			}
			failStreak++
			logf("心跳探测失败 %d 次 (%s)", failStreak, s.ProtoName)
			if failStreak >= 2 {
				failStreak = 0
				go connectLoop(false)
			}
		} else if !manualStop {
			go connectLoop(false)
		}
	}
}

// ---------------- 悬浮按钮 UI ----------------
const (
	btnSize      = 76
	winWidth     = 320
	winHeight    = 76
	cornerRadius = 10       // RoundRect 参数 = 2×半径，即 5px 圆角
	colorKey     = 0x010203 // COLORREF 键色，窗口其余部分透明
	blackFill    = 0x000000
	greenFill    = 0x1BC64A // BGR 成功：绿色
	amberFill    = 0x0099FF // BGR 检测中：橙色
	grayFill     = 0xA0A0A0
	menuReload   = 1001
	menuStop     = 1002
	menuChrome   = 1003
	menuReset    = 1004
	menuExit     = 1005
	menuToggle   = 1006
)

// ---------------- 美术资源（vpn-pet/imgs）与分层窗口渲染 ----------------
const (
	// 画布恒定尺寸，角色固定在画布中部：展开/折叠只切换消息框绘制，
	// 消息框可在角色右侧或左侧（右侧空间不足时改为左侧），窗口与角色位置始终不变。
	artW             = 734
	artH             = 144
	artBoardW        = 300 // messagebox 缩放后尺寸
	artBoardH        = 119
	artBoardY        = 10
	artBoardArtLeft  = 6   // 图片内左侧透明留白
	artBoardArtRight = 293 // 图片内可见内容右边界
	artBoardGap      = 5   // 消息框与角色的可见间距
	artCharBoxX      = 305
	artCharBoxW      = 128
	artCharBaseY     = 140

	textScratchW = 420
	textScratchH = 72

	menuItemH = 32
	menuSepH  = 9
	menuPadX  = 16
)

type ArtImg struct {
	W, H int
	Pix  []byte // 预乘 Alpha，BGRA
}

var (
	useArt                                        bool
	artBoard, artChecking, artRunning, artStopped *ArtImg
	layerDC, layerBmp, layerBits                  uintptr
	textDC, textBmp, textBits                     uintptr
	artBuf                                        []byte
)

// ---------------- 状态框折叠 / 菜单主题 ----------------
var (
	expandedState bool    // 默认折叠：只显示角色，菜单「状态」展开消息框
	toggleBusy    int32   // 双击/重连切换进行中，忽略后续双击
	stopBusy      int32   // 停止代理进行中
	menuFont      uintptr // 菜单字体
	menuMaxW      int32
	menuItems     map[uintptr]menuDef
)

type menuDef struct {
	text string
	sep  bool
}

func loadArtImage(path string, fitW, fitH int, cropTransparent bool) (*ArtImg, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	src, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	nr := image.NewNRGBA(image.Rect(0, 0, sw, sh))
	draw.Draw(nr, nr.Bounds(), src, b.Min, draw.Src)

	x0, y0, x1, y1 := 0, 0, sw, sh
	if cropTransparent {
		minX, minY, maxX, maxY := sw, sh, -1, -1
		for y := 0; y < sh; y++ {
			row := nr.Pix[y*nr.Stride:]
			for x := 0; x < sw; x++ {
				if row[x*4+3] > 8 {
					if x < minX {
						minX = x
					}
					if x > maxX {
						maxX = x
					}
					if y < minY {
						minY = y
					}
					if y > maxY {
						maxY = y
					}
				}
			}
		}
		if maxX >= minX && maxY >= minY {
			x0, y0, x1, y1 = minX, minY, maxX+1, maxY+1
		}
	}
	cw, ch := x1-x0, y1-y0
	scale := math.Min(float64(fitW)/float64(cw), float64(fitH)/float64(ch))
	dw := int(math.Round(float64(cw) * scale))
	dh := int(math.Round(float64(ch) * scale))
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	img := &ArtImg{W: dw, H: dh, Pix: make([]byte, dw*dh*4)}
	// 区域加权平均缩放到目标尺寸，预乘 alpha 后平均避免半透明边缘发黑
	for dy := 0; dy < dh; dy++ {
		sy0 := float64(dy) * float64(ch) / float64(dh)
		sy1 := float64(dy+1) * float64(ch) / float64(dh)
		for dx := 0; dx < dw; dx++ {
			sx0 := float64(dx) * float64(cw) / float64(dw)
			sx1 := float64(dx+1) * float64(cw) / float64(dw)
			var sr, sg, sb, sa, wsum float64
			for sy := int(sy0); sy < int(math.Ceil(sy1)); sy++ {
				if sy < 0 || sy >= ch {
					continue
				}
				wy := math.Min(sy1, float64(sy+1)) - math.Max(sy0, float64(sy))
				if wy <= 0 {
					continue
				}
				row := nr.Pix[(y0+sy)*nr.Stride:]
				for sx := int(sx0); sx < int(math.Ceil(sx1)); sx++ {
					if sx < 0 || sx >= cw {
						continue
					}
					wx := math.Min(sx1, float64(sx+1)) - math.Max(sx0, float64(sx))
					if wx <= 0 {
						continue
					}
					w := wx * wy
					p := row[(x0+sx)*4:]
					a := float64(p[3])
					sr += float64(p[0]) * a / 255.0 * w
					sg += float64(p[1]) * a / 255.0 * w
					sb += float64(p[2]) * a / 255.0 * w
					sa += a * w
					wsum += w
				}
			}
			di := (dy*dw + dx) * 4
			if wsum > 0 && sa > 0 {
				img.Pix[di+0] = byte(math.Min(255, math.Round(sb/wsum)))
				img.Pix[di+1] = byte(math.Min(255, math.Round(sg/wsum)))
				img.Pix[di+2] = byte(math.Min(255, math.Round(sr/wsum)))
				img.Pix[di+3] = byte(math.Min(255, math.Round(sa/wsum)))
			}
		}
	}
	return img, nil
}

func loadArtAssets() {
	dir := filepath.Join(appDir, "vpn-pet", "imgs")
	var err error
	if artBoard, err = loadArtImage(filepath.Join(dir, "messagebox.png"), artBoardW, artBoardH, false); err != nil {
		logf("美术资源 messagebox.png 加载失败: %v", err)
		return
	}
	if artChecking, err = loadArtImage(filepath.Join(dir, "cheking.png"), artCharBoxW-4, artCharBaseY-6, true); err != nil {
		logf("美术资源 cheking.png 加载失败: %v", err)
		return
	}
	if artRunning, err = loadArtImage(filepath.Join(dir, "running.png"), artCharBoxW-4, artCharBaseY-6, true); err != nil {
		logf("美术资源 running.png 加载失败: %v", err)
		return
	}
	if artStopped, err = loadArtImage(filepath.Join(dir, "stopped.png"), artCharBoxW-4, artCharBaseY-6, true); err != nil {
		logf("美术资源 stopped.png 加载失败: %v", err)
		return
	}
	useArt = true
	logf("美术资源加载完成: board=%dx%d checking=%dx%d running=%dx%d stopped=%dx%d",
		artBoard.W, artBoard.H, artChecking.W, artChecking.H, artRunning.W, artRunning.H, artStopped.W, artStopped.H)
}

func blitImage(dst []byte, dw, dh int, src *ArtImg, ox, oy int) {
	if src == nil {
		return
	}
	for y := 0; y < src.H; y++ {
		dy := oy + y
		if dy < 0 || dy >= dh {
			continue
		}
		for x := 0; x < src.W; x++ {
			dx := ox + x
			if dx < 0 || dx >= dw {
				continue
			}
			si := (y*src.W + x) * 4
			a := int(src.Pix[si+3])
			if a == 0 {
				continue
			}
			di := (dy*dw + dx) * 4
			if a == 255 {
				copy(dst[di:di+4], src.Pix[si:si+4])
				continue
			}
			inv := 255 - a
			dst[di+0] = byte(int(src.Pix[si+0]) + int(dst[di+0])*inv/255)
			dst[di+1] = byte(int(src.Pix[si+1]) + int(dst[di+1])*inv/255)
			dst[di+2] = byte(int(src.Pix[si+2]) + int(dst[di+2])*inv/255)
			dst[di+3] = byte(a + int(dst[di+3])*inv/255)
		}
	}
}

func initLayerDC() bool {
	mkBI := func(w, h int32) BITMAPINFO {
		var bi BITMAPINFO
		bi.bmiHeader.biSize = uint32(unsafe.Sizeof(BITMAPINFOHEADER{}))
		bi.bmiHeader.biWidth = w
		bi.bmiHeader.biHeight = -h // 负值：自上而下
		bi.bmiHeader.biPlanes = 1
		bi.bmiHeader.biBitCount = 32
		return bi
	}
	abi := mkBI(artW, artH)
	hdc, _, _ := procCreateCompatibleDC.Call(0)
	bmp, _, _ := procCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&abi)), 0, uintptr(unsafe.Pointer(&layerBits)), 0, 0)
	if hdc == 0 || bmp == 0 || layerBits == 0 {
		return false
	}
	procSelectObject.Call(hdc, bmp)
	layerDC, layerBmp = hdc, bmp

	tbi := mkBI(textScratchW, textScratchH)
	thdc, _, _ := procCreateCompatibleDC.Call(0)
	tbmp, _, _ := procCreateDIBSection.Call(thdc, uintptr(unsafe.Pointer(&tbi)), 0, uintptr(unsafe.Pointer(&textBits)), 0, 0)
	if thdc == 0 || tbmp == 0 || textBits == 0 {
		return false
	}
	procSelectObject.Call(thdc, tbmp)
	textDC, textBmp = thdc, tbmp
	artBuf = make([]byte, artW*artH*4)
	return true
}

// 用 GDI 在黑色暂存位图上渲染白色文字，取灰度作为覆盖率，再把指定颜色混合进主画布
func drawArtText(buf []byte, text string, x, y int, height int32, bold uint32, r, g, b byte) {
	if text == "" {
		return
	}
	scratch := unsafe.Slice((*byte)(unsafe.Pointer(textBits)), textScratchW*textScratchH*4)
	for i := range scratch {
		scratch[i] = 0
	}
	font, _, _ := procCreateFontW.Call(
		i64(-int64(height)), 0, 0, 0, uintptr(bold), 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(fontFacePtr)))
	oldFont, _, _ := procSelectObject.Call(textDC, font)
	procSetBkMode.Call(textDC, 2) // OPAQUE
	procSetBkColor.Call(textDC, 0)
	procSetTextColor.Call(textDC, 0xFFFFFF)
	u := utf16.Encode([]rune(text))
	var sz POINT
	procGetTextExtentPoint32W.Call(textDC, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)), uintptr(unsafe.Pointer(&sz)))
	procTextOutW.Call(textDC, 0, 0, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)))
	procSelectObject.Call(textDC, oldFont)
	procDeleteObject.Call(font)

	mw := int(sz.X) + 1
	mh := int(height) + 5
	if mw > textScratchW {
		mw = textScratchW
	}
	if mh > textScratchH {
		mh = textScratchH
	}
	for yy := 0; yy < mh; yy++ {
		py := y + yy
		if py < 0 || py >= artH {
			continue
		}
		for xx := 0; xx < mw; xx++ {
			px := x + xx
			if px < 0 || px >= artW {
				continue
			}
			si := (yy*textScratchW + xx) * 4
			m := scratch[si]
			if scratch[si+1] > m {
				m = scratch[si+1]
			}
			if scratch[si+2] > m {
				m = scratch[si+2]
			}
			if m == 0 {
				continue
			}
			mi := int(m)
			inv := 255 - mi
			di := (py*artW + px) * 4
			sr := int(r) * mi / 255
			sg := int(g) * mi / 255
			sb := int(b) * mi / 255
			buf[di+0] = byte(sb + int(buf[di+0])*inv/255)
			buf[di+1] = byte(sg + int(buf[di+1])*inv/255)
			buf[di+2] = byte(sr + int(buf[di+2])*inv/255)
			buf[di+3] = byte(mi + int(buf[di+3])*inv/255)
		}
	}
}

func artStatusLines(s State) (string, string) {
	if s.OK {
		return "代理: " + s.Script, strings.ToUpper(s.ProxyTyp) + " " + s.ProxyAddr
	}
	if s.Busy {
		if s.Script != "" {
			return "测试: " + s.Script, "正在检测本地代理..."
		}
		return "检测中...", "依次测试 1~8 脚本"
	}
	return "VPN 已关闭", "双击开启 · 右键菜单"
}

func renderArtWindow() {
	if !useArt || hwndMain == 0 || layerBits == 0 || len(artBuf) == 0 {
		return
	}
	s := getState()
	for i := range artBuf {
		artBuf[i] = 0
	}
	var ch *ArtImg
	if s.OK {
		ch = artRunning
	} else if s.Busy {
		ch = artChecking
	} else {
		ch = artStopped
	}
	charX, charW := 0, 0
	if ch != nil {
		charX = artCharBoxX + (artCharBoxW-ch.W)/2
		charW = ch.W
	}
	if expandedState && ch != nil {
		// 默认在角色右侧展开；右侧距屏幕右边不够时改到左侧，角色位置不动
		rightSpaceOK := true
		if hwndMain != 0 {
			var rc RECT
			procGetWindowRect.Call(hwndMain, uintptr(unsafe.Pointer(&rc)))
			sw, _, _ := procGetSystemMetrics.Call(SM_CXSCREEN)
			charScreenLeft := rc.Left + int32(charX)
			// 右侧展开后消息框右边界 = 角色右边界 + gap - artLeft + 300
			if charScreenLeft+int32(charW)+int32(artBoardGap-artBoardArtLeft+artBoardW) > int32(sw) {
				rightSpaceOK = false
			}
		}
		boardX := 0
		if rightSpaceOK {
			boardX = charX + charW + artBoardGap - artBoardArtLeft
		} else {
			boardX = charX - artBoardGap - artBoardArtRight
		}
		if boardX < 0 {
			boardX = 0
		}
		if boardX+artBoardW > artW {
			boardX = artW - artBoardW
		}
		blitImage(artBuf, artW, artH, artBoard, boardX, artBoardY)
		line1, line2 := artStatusLines(s)
		// messagebox.png 奶油色内区约 x150..1850 / y340..610（300x119 缩放后约 x23..278 / y51..91）
		tx := boardX + 28
		drawArtText(artBuf, line1, tx, artBoardY+52, 15, 700, 84, 45, 22)
		drawArtText(artBuf, line2, tx, artBoardY+75, 12, 400, 150, 86, 40)
	}
	if ch != nil {
		cy := artCharBaseY - ch.H
		blitImage(artBuf, artW, artH, ch, charX, cy)
	}

	dst := unsafe.Slice((*byte)(unsafe.Pointer(layerBits)), artW*artH*4)
	copy(dst, artBuf)
	var sz SIZE
	sz.CX, sz.CY = artW, artH
	var ptSrc POINT
	bf := BLENDFUNCTION{BlendOp: 0, BlendFlags: 0, SourceConstantAlpha: 255, AlphaFormat: 1} // AC_SRC_OVER / AC_SRC_ALPHA
	procUpdateLayeredWindow.Call(hwndMain, 0, 0, uintptr(unsafe.Pointer(&sz)), layerDC,
		uintptr(unsafe.Pointer(&ptSrc)), 0, uintptr(unsafe.Pointer(&bf)), 2) // ULW_ALPHA
}

func winSize() (int32, int32) {
	if !useArt {
		return winWidth, winHeight
	}
	return artW, artH
}

// 展开/折叠消息框：画布与窗口位置始终不变，只切换消息框是否绘制，主体绝不位移
func toggleExpanded(hwnd uintptr) {
	if !useArt {
		return
	}
	expandedState = !expandedState
	renderArtWindow()
}

var wndProcCallback uintptr
var dragging, moved bool
var dragStartX, dragStartY, winStartX, winStartY int32

func centerText(hdc uintptr, text string, y int32) {
	u := utf16.Encode([]rune(text))
	if len(u) == 0 {
		return
	}
	var sz POINT
	procGetTextExtentPoint32W.Call(hdc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)), uintptr(unsafe.Pointer(&sz)))
	x := (btnSize - sz.X) / 2
	procTextOutW.Call(hdc, uintptr(x), uintptr(y), uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)))
}

func drawTextAt(hdc uintptr, text string, x, y, height int32, bold uint32, color uint32) {
	u := utf16.Encode([]rune(text))
	if len(u) == 0 {
		return
	}
	font, _, _ := procCreateFontW.Call(
		i64(-int64(height)), 0, 0, 0, uintptr(bold), 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(fontFacePtr)))
	oldFont, _, _ := procSelectObject.Call(hdc, font)
	procSetTextColor.Call(hdc, uintptr(color))
	procTextOutW.Call(hdc, uintptr(x), uintptr(y), uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)))
	procSelectObject.Call(hdc, oldFont)
	procDeleteObject.Call(font)
}

func paintButton(hwnd uintptr) {
	var ps PAINTSTRUCT
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	memDC, _, _ := procCreateCompatibleDC.Call(hdc)
	bmp, _, _ := procCreateCompatibleBitmap.Call(hdc, winWidth, winHeight)
	oldBmp, _, _ := procSelectObject.Call(memDC, bmp)

	// 整块纯黑背景；圆角由 SetWindowRgn 窗口区域裁剪（见 runUI），四角对称且无需键色透明
	bgBrush, _, _ := procCreateSolidBrush.Call(blackFill)
	bgPen, _, _ := procCreatePen.Call(0, 1, blackFill)
	oldBgBrush, _, _ := procSelectObject.Call(memDC, bgBrush)
	oldBgPen, _, _ := procSelectObject.Call(memDC, bgPen)
	procRectangle.Call(memDC, 0, 0, winWidth+1, winHeight+1)
	procSelectObject.Call(memDC, oldBgBrush)
	procSelectObject.Call(memDC, oldBgPen)
	procDeleteObject.Call(bgBrush)
	procDeleteObject.Call(bgPen)

	s := getState()
	fill := grayFill
	label := "关闭"
	if s.OK {
		fill = greenFill
		label = "开启"
	} else if s.Busy {
		fill = amberFill
		label = "检测中"
	}
	brush, _, _ := procCreateSolidBrush.Call(uintptr(fill))
	pen, _, _ := procCreatePen.Call(0, 2, 0xFFFFFF)
	oldBrush, _, _ := procSelectObject.Call(memDC, brush)
	oldPen, _, _ := procSelectObject.Call(memDC, pen)
	procEllipse.Call(memDC, 4, 4, btnSize-4, btnSize-4)
	procSelectObject.Call(memDC, oldBrush)
	procSelectObject.Call(memDC, oldPen)
	procDeleteObject.Call(brush)
	procDeleteObject.Call(pen)

	procSetBkMode.Call(memDC, 1) // TRANSPARENT
	procSetTextColor.Call(memDC, 0xFFFFFF)

	fontBig, _, _ := procCreateFontW.Call(
		i64(-19), 0, 0, 0, 700, 0, 0, 0, 1, 0, 0, 0, 0, uintptr(unsafe.Pointer(fontFacePtr)))
	oldFont, _, _ := procSelectObject.Call(memDC, fontBig)
	centerText(memDC, "VPN", 22)
	procSelectObject.Call(memDC, oldFont)
	procDeleteObject.Call(fontBig)

	fontSmall, _, _ := procCreateFontW.Call(
		i64(-12), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 0, 0, uintptr(unsafe.Pointer(fontFacePtr)))
	oldFont, _, _ = procSelectObject.Call(memDC, fontSmall)
	centerText(memDC, label, 45)
	procSelectObject.Call(memDC, oldFont)
	procDeleteObject.Call(fontSmall)

	// 右侧状态栏：检测时显示当前测试脚本，成功后显示代理脚本与类型/地址
	tx := int32(btnSize + 8)
	var line1, line2 string
	if s.OK {
		line1 = "代理: " + s.Script
		line2 = strings.ToUpper(s.ProxyTyp) + " " + s.ProxyAddr
	} else if s.Busy {
		if s.Script != "" {
			line1 = "测试: " + s.Script
			line2 = "正在检测本地代理..."
		} else {
			line1 = "检测中..."
			line2 = "依次测试 1~8 脚本"
		}
	} else {
		line1 = "VPN 已关闭"
		line2 = "双击开启 · 右键菜单"
	}
	drawTextAt(memDC, line1, tx, 20, 15, 700, 0xFFFFFF)
	drawTextAt(memDC, line2, tx, 44, 12, 400, 0xE8E8E8)

	procBitBlt.Call(hdc, 0, 0, winWidth, winHeight, memDC, 0, 0, 0x00CC0020) // SRCCOPY
	procSelectObject.Call(memDC, oldBmp)
	procDeleteObject.Call(bmp)
	procDeleteDC.Call(memDC)
	procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
}

// 按图片主题色自绘菜单项：奶油底 + 深棕字，选中项橙底白字
func drawMenuItem(dis *DRAWITEMSTRUCT, def menuDef) {
	hdc := dis.hDC
	if hdc == 0 {
		return
	}
	if def.sep {
		brush, _, _ := procCreateSolidBrush.Call(0xE4F3FD) // 奶油底 #FDF3E4
		procFillRect.Call(hdc, uintptr(unsafe.Pointer(&dis.rcItem)), brush)
		procDeleteObject.Call(brush)
		y := (dis.rcItem.Top + dis.rcItem.Bottom) / 2
		line := RECT{Left: dis.rcItem.Left + 12, Top: y, Right: dis.rcItem.Right - 12, Bottom: y + 1}
		lbrush, _, _ := procCreateSolidBrush.Call(0xAFC4D6) // 浅棕分隔线 #D6C4AF
		procFillRect.Call(hdc, uintptr(unsafe.Pointer(&line)), lbrush)
		procDeleteObject.Call(lbrush)
		return
	}
	bg := uint32(0xE4F3FD) // 奶油底
	fg := uint32(0x162D54) // 深棕字 #542D16
	if dis.itemState&ODS_SELECTED != 0 {
		bg = 0x429EF5 // 橙色高亮 #F59E42
		fg = 0xFFFFFF
	}
	brush, _, _ := procCreateSolidBrush.Call(uintptr(bg))
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&dis.rcItem)), brush)
	procDeleteObject.Call(brush)

	u := utf16.Encode([]rune(def.text))
	if len(u) == 0 {
		return
	}
	oldFont, _, _ := procSelectObject.Call(hdc, menuFont)
	procSetBkMode.Call(hdc, 1) // TRANSPARENT
	procSetTextColor.Call(hdc, uintptr(fg))
	tx := dis.rcItem.Left + menuPadX
	ty := dis.rcItem.Top + (menuItemH-18)/2
	procTextOutW.Call(hdc, uintptr(tx), uintptr(ty), uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)))
	procSelectObject.Call(hdc, oldFont)
}

func showMenu(hwnd uintptr, x, y int32) {
	type itemDef struct {
		id   uintptr
		text string
		sep  bool
	}
	stateText := "展开状态"
	if expandedState {
		stateText = "折叠状态"
	}
	items := []itemDef{
		{menuToggle, stateText, false},
		{0, "", true},
		{menuReload, "立即重连", false},
		{menuStop, "停止代理", false},
		{menuChrome, "打开 Chrome", false},
		{0, "", true},
		{menuReset, "复位按钮位置", false},
		{menuExit, "退出", false},
	}
	if menuFont == 0 {
		menuFont, _, _ = procCreateFontW.Call(
			i64(-14), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(fontFacePtr)))
	}
	sdc, _, _ := procGetDC.Call(0)
	var maxW int32
	if sdc != 0 {
		old, _, _ := procSelectObject.Call(sdc, menuFont)
		for _, it := range items {
			if it.sep {
				continue
			}
			u := utf16.Encode([]rune(it.text))
			if len(u) == 0 {
				continue
			}
			var sz POINT
			procGetTextExtentPoint32W.Call(sdc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)), uintptr(unsafe.Pointer(&sz)))
			if sz.X > maxW {
				maxW = sz.X
			}
		}
		procSelectObject.Call(sdc, old)
		procReleaseDC.Call(0, sdc)
	}
	menuMaxW = maxW + menuPadX*2 + 24
	if menuMaxW < 140 {
		menuMaxW = 140
	}

	menu, _, _ := procCreatePopupMenu.Call()
	menuItems = make(map[uintptr]menuDef, len(items))
	sepID := uintptr(900)
	for _, it := range items {
		if it.sep {
			id := sepID
			sepID++
			menuItems[id] = menuDef{sep: true}
			procAppendMenuW.Call(menu, MF_OWNERDRAW|MF_DISABLED|MF_GRAYED, id, id)
			continue
		}
		menuItems[it.id] = menuDef{text: it.text}
		procAppendMenuW.Call(menu, MF_OWNERDRAW, it.id, it.id)
	}
	procSetForegroundWindow.Call(hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(menu, TPM_RETURNCMD|TPM_LEFTALIGN, uintptr(x), uintptr(y), 0, hwnd, 0)
	procPostMessageW.Call(hwnd, WM_NULL, 0, 0) // 托盘菜单标准收尾，避免点击外部时菜单不消失
	procDestroyMenu.Call(menu)
	switch cmd {
	case menuToggle:
		toggleExpanded(hwnd)
	case menuReload:
		if atomic.CompareAndSwapInt32(&toggleBusy, 0, 1) {
			go func() {
				connectLoop(true)
				time.Sleep(250 * time.Millisecond)
				atomic.StoreInt32(&toggleBusy, 0)
			}()
		}
	case menuStop:
		if atomic.CompareAndSwapInt32(&stopBusy, 0, 1) {
			go func() {
				stopVPN(true)
				time.Sleep(250 * time.Millisecond)
				atomic.StoreInt32(&stopBusy, 0)
			}()
		}
	case menuChrome:
		s := getState()
		if s.OK && s.ProxyAddr != "" {
			go launchChrome(s.ProxyTyp, s.ProxyAddr)
		} else {
			go launchChrome("", "")
		}
	case menuReset:
		resetButtonPos(hwnd)
	case menuExit:
		cleanupAndExit(hwnd)
	}
}

func buttonPos() (int32, int32) {
	w, _, _ := procGetSystemMetrics.Call(SM_CXSCREEN)
	h, _, _ := procGetSystemMetrics.Call(SM_CYSCREEN)
	if useArt {
		// 默认位置：角色主体右下角距屏幕右边、下边各 100px
		x := int32(w) - 100 - (artCharBoxX + artCharBoxW)
		y := int32(h) - 100 - artCharBaseY
		if x < 0 {
			x = 0
		}
		if y < 0 {
			y = 0
		}
		return x, y
	}
	ww, wh := winSize()
	return int32(w) - ww - 28, int32(h) - wh - 60
}

func resetButtonPos(hwnd uintptr) {
	x, y := buttonPos()
	procSetWindowPos.Call(hwnd, ^uintptr(0), uintptr(x), uintptr(y), 0, 0, SWP_NOSIZE|SWP_SHOWWINDOW)
}

func trayTipText() string {
	s := getState()
	var tip string
	if s.OK {
		tip = "VPN 已开启 · " + s.Script + " · " + strings.ToUpper(s.ProxyTyp) + " " + s.ProxyAddr
	} else if s.Busy && s.Script != "" {
		tip = "正在测试 · " + s.Script
	} else {
		tip = "ChromeGo VPN · " + s.Message
	}
	return tip + " · 右键菜单"
}

func buildNotifyIconData(hwnd uintptr, tip string) NOTIFYICONDATAW {
	var ni NOTIFYICONDATAW
	ni.cbSize = uint32(unsafe.Sizeof(ni))
	ni.hWnd = hwnd
	ni.uID = 1
	ni.uFlags = NIF_MESSAGE | NIF_ICON | NIF_TIP
	ni.uCallbackMessage = WM_USER + 1
	ni.hIcon = appIcon
	u := utf16.Encode([]rune(tip))
	if len(u) > len(ni.szTip)-1 {
		u = u[:len(ni.szTip)-1]
	}
	copy(ni.szTip[:], u)
	return ni
}

func addTray(hwnd uintptr) {
	ni := buildNotifyIconData(hwnd, trayTipText())
	procShellNotifyIconW.Call(NIM_ADD, uintptr(unsafe.Pointer(&ni)))
}

func updateTray(hwnd uintptr, tip string) {
	ni := buildNotifyIconData(hwnd, tip)
	r, _, _ := procShellNotifyIconW.Call(NIM_MODIFY, uintptr(unsafe.Pointer(&ni)))
	if r == 0 {
		procShellNotifyIconW.Call(NIM_ADD, uintptr(unsafe.Pointer(&ni)))
	}
}

func wndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) (ret uintptr) {
	defer func() {
		if r := recover(); r != nil {
			logf("WndProc panic msg=0x%X: %v", msg, r)
			ret = 0
		}
	}()
	if msgTaskbarCreated != 0 && msg == msgTaskbarCreated {
		// Explorer 重启后托盘区重建，重新注册图标
		addTray(hwnd)
		return 0
	}
	switch msg {
	case WM_MEASUREITEM:
		if lParam != 0 {
			mis := (*MEASUREITEMSTRUCT)(unsafe.Pointer(lParam))
			if def, ok := menuItems[uintptr(mis.itemID)]; ok {
				mis.itemWidth = uint32(menuMaxW)
				if def.sep {
					mis.itemHeight = menuSepH
				} else {
					mis.itemHeight = menuItemH
				}
				return 1
			}
		}
		return 0
	case WM_DRAWITEM:
		if lParam != 0 {
			dis := (*DRAWITEMSTRUCT)(unsafe.Pointer(lParam))
			if def, ok := menuItems[uintptr(dis.itemID)]; ok {
				drawMenuItem(dis, def)
				return 1
			}
		}
		return 0
	case WM_PAINT:
		if useArt {
			var ps PAINTSTRUCT
			hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			if hdc != 0 {
				procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			}
			renderArtWindow()
			return 0
		}
		paintButton(hwnd)
		return 0
	case WM_ERASEBKGND:
		return 1
	case WM_LBUTTONDOWN:
		dragging = true
		moved = false
		procSetCapture.Call(hwnd) // 捕获鼠标，拖出窗口范围也能持续收到 WM_MOUSEMOVE
		var pt POINT
		procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		dragStartX, dragStartY = pt.X, pt.Y
		var rc RECT
		procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		winStartX, winStartY = rc.Left, rc.Top
		return 0
	case WM_MOUSEMOVE:
		if dragging {
			var pt POINT
			procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
			dx, dy := pt.X-dragStartX, pt.Y-dragStartY
			if dx*dx+dy*dy > 25 {
				moved = true
			}
			if moved {
				w, _, _ := procGetSystemMetrics.Call(SM_CXSCREEN)
				h, _, _ := procGetSystemMetrics.Call(SM_CYSCREEN)
				nx := winStartX + dx
				ny := winStartY + dy
				ww, wh := winSize()
				minX := int32(0)
				maxX := int32(w) - ww
				if useArt {
					// 画布带透明边缘，按角色盒约束可拖动范围，避免主体出屏
					minX = -int32(artCharBoxX)
					maxX = int32(w) - int32(artCharBoxX+artCharBoxW)
				}
				if nx < minX {
					nx = minX
				}
				if nx > maxX {
					nx = maxX
				}
				if ny < 0 {
					ny = 0
				}
				if ny > int32(h)-wh {
					ny = int32(h) - wh
				}
				procSetWindowPos.Call(hwnd, ^uintptr(0), uintptr(nx), uintptr(ny), 0, 0, SWP_NOSIZE|SWP_SHOWWINDOW)
			}
		}
		return 0
	case WM_LBUTTONUP:
		// 单击与拖拽只用于移动按钮，不触发连接
		dragging = false
		procReleaseCapture.Call()
		return 0
	case WM_CAPTURECHANGED:
		dragging = false
		return 0
	case WM_LBUTTONDBLCLK:
		// 双击切换；切换进行中（探测/断开/冷却）一律忽略后续双击，避免并发启停导致崩溃
		dragging = false
		procReleaseCapture.Call()
		if atomic.LoadInt32(&toggleBusy) != 0 || atomic.LoadInt32(&stopBusy) != 0 {
			return 0
		}
		s := getState()
		if s.Busy && !s.OK {
			return 0 // 正在检测协议，忽略双击
		}
		if !atomic.CompareAndSwapInt32(&toggleBusy, 0, 1) {
			return 0
		}
		if s.OK {
			go func() {
				stopVPN(true)
				time.Sleep(300 * time.Millisecond)
				atomic.StoreInt32(&toggleBusy, 0)
			}()
		} else {
			go func() {
				connectLoop(true)
				time.Sleep(300 * time.Millisecond)
				atomic.StoreInt32(&toggleBusy, 0)
			}()
		}
		return 0
	case WM_RBUTTONUP:
		var pt POINT
		procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		showMenu(hwnd, pt.X, pt.Y)
		return 0
	case WM_USER + 1:
		// 托盘回调：wParam 是图标 uID(=1)，lParam 才是鼠标消息（WM_RBUTTONUP 等）
		switch uint32(lParam) {
		case WM_RBUTTONUP, WM_CONTEXTMENU:
			var pt POINT
			procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
			updateTray(hwnd, trayTipText())
			showMenu(hwnd, pt.X, pt.Y)
		case WM_LBUTTONDBLCLK:
			resetButtonPos(hwnd)
		}
		return 0
	case WM_APP_STATUS:
		if useArt {
			renderArtWindow()
		} else {
			procInvalidateRect.Call(hwnd, 0, 1)
		}
		updateTray(hwnd, trayTipText())
		return 0
	case WM_CLOSE:
		cleanupAndExit(hwnd)
		return 0
	case WM_DESTROY:
		procExitProcess.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r
}

func cleanupAndExit(hwnd uintptr) {
	var ni NOTIFYICONDATAW
	ni.cbSize = uint32(unsafe.Sizeof(ni))
	ni.hWnd = hwnd
	ni.uID = 1
	procShellNotifyIconW.Call(NIM_DELETE, uintptr(unsafe.Pointer(&ni)))
	stopVPN(false)
	logf("程序退出")
	procExitProcess.Call(0)
}

func runUI() {
	runtime.LockOSThread()
	hInst, _, _ := procGetModuleHandleW.Call(0)
	appIcon, _, _ = procLoadIconW.Call(hInst, 1) // 内嵌图标资源 ID 1
	if appIcon == 0 {
		appIcon, _, _ = procLoadIconW.Call(0, IDI_APPLICATION)
	}
	className := utf16Ptr("ChromeGoVpnFloatBtn")
	wndProcCallback = syscall.NewCallback(wndProc)

	wc := WNDCLASSEXW{}
	wc.cbSize = uint32(unsafe.Sizeof(wc))
	wc.style = CS_HREDRAW | CS_VREDRAW | CS_DBLCLKS
	wc.lpfnWndProc = wndProcCallback
	wc.hInstance = hInst
	wc.hIcon = appIcon
	wc.hCursor, _, _ = procLoadCursorW.Call(0, 32512)
	wc.lpszClassName = className
	regRet, _, regErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	sw, _, _ := procGetSystemMetrics.Call(SM_CXSCREEN)
	sh, _, _ := procGetSystemMetrics.Call(SM_CYSCREEN)
	x, y := buttonPos()
	ww, wh := winSize()
	logf("UI 初始化: hInst=%d regRet=%d regErr=%v screen=%dx%d pos=(%d,%d) size=%dx%d art=%v", hInst, regRet, regErr, sw, sh, x, y, ww, wh, useArt)
	var exStyle, hwnd uintptr
	if useArt {
		exStyle = WS_EX_TOPMOST | WS_EX_TOOLWINDOW | WS_EX_LAYERED
	} else {
		exStyle = WS_EX_TOPMOST | WS_EX_TOOLWINDOW
	}
	hwnd, _, _ = procCreateWindowExW.Call(
		exStyle,
		strPtr("ChromeGoVpnFloatBtn"),
		strPtr("ChromeGo VPN"),
		WS_POPUP|WS_VISIBLE,
		uintptr(x), uintptr(y), uintptr(ww), uintptr(wh),
		0, 0, hInst, 0)
	if hwnd == 0 {
		logf("创建悬浮窗失败")
		return
	}
	logf("悬浮窗创建成功: hwnd=%d", hwnd)
	hwndMain = hwnd
	if useArt {
		if !initLayerDC() {
			logf("分层窗口初始化失败，退回纯色按钮")
			useArt = false
		} else {
			renderArtWindow()
		}
	}
	if !useArt {
		// 5px 圆角：用窗口区域裁剪，比 GDI 圆角绘制稳定
		rgn, _, _ := procCreateRoundRectRgn.Call(0, 0, winWidth+1, winHeight+1, cornerRadius, cornerRadius)
		procSetWindowRgn.Call(hwnd, rgn, 1)
	}

	// 注册托盘图标，并监听 Explorer 重启重建消息
	tbcName := utf16Ptr("TaskbarCreated")
	tbc, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(tbcName)))
	msgTaskbarCreated = uint32(tbc)
	addTray(hwnd)

	go backgroundLoop()

	var msg MSG
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if r == 0 || r == ^uintptr(0) {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func main() {
	runtime.LockOSThread()
	procSetProcessDPIAware.Call() // 避免 DWM 缩放导致状态文字模糊
	exe, err := os.Executable()
	if err != nil {
		return
	}
	appDir = filepath.Dir(exe)
	tmpDir := filepath.Join(appDir, "vpn-pet")
	_ = os.MkdirAll(tmpDir, 0755)
	logPath = filepath.Join(tmpDir, "vpn_gui.log")
	if testMode == "true" {
		logPath = filepath.Join(tmpDir, "vpn_gui_test.log")
	}
	protos = buildProtos()
	var order []string
	for _, p := range protos {
		order = append(order, fmt.Sprintf("%d.%s", p.ID, p.Name))
	}
	logf("探测顺序(%d): %s", len(protos), strings.Join(order, " -> "))
	loadMemory()
	snapshotSystemProxy()

	if testMode != "true" && noElevate != "true" && !isElevated() {
		logf("当前非管理员，请求提权重启")
		if elevateSelf() {
			return
		}
		logf("提权被拒绝，以普通权限继续运行")
	}
	logf("启动完成，记忆协议: %d (%s)", mem.LastOK, mem.LastName)
	loadArtAssets()
	killAllManaged()
	runUI()
}
