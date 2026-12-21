//go:build windows

package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"syscall"
	"time"
	"unsafe"
)

// 供桌面插件使用的后端是以 windowsgui 子系统构建的(被插件拉起时不弹控制台窗口)。
// 这样的程序如果被直接双击,既没有控制台也没有任何界面,用户看不到它、也无从退出。
// 这里识别这种启动方式:打开默认浏览器并弹出对话框,点击"确定"后停止服务。

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	shell32              = syscall.NewLazyDLL("shell32.dll")
	procMessageBoxW      = user32.NewProc("MessageBoxW")
	procGetConsoleWindow = kernel32.NewProc("GetConsoleWindow")
	procGetStdHandle     = kernel32.NewProc("GetStdHandle")
	procShellExecuteW    = shell32.NewProc("ShellExecuteW")
)

const (
	stdInputHandle    = ^uintptr(0) - 9 // (HANDLE)-10
	invalidHandle     = ^uintptr(0)
	mbIconInformation = 0x00000040
	mbSetForeground   = 0x00010000
	mbTopmost         = 0x00040000
	swShowNormal      = 1
)

// standaloneLaunched 是否为"被直接双击运行":没有控制台窗口,也没有标准句柄,且不是被插件拉起。
func standaloneLaunched() bool {
	if os.Getenv(envExitOnStdinClose) != "" {
		return false
	}
	if console, _, _ := procGetConsoleWindow.Call(); console != 0 {
		return false
	}
	stdin, _, _ := procGetStdHandle.Call(stdInputHandle)
	return stdin == 0 || stdin == invalidHandle
}

// runStandalone 在后台打开浏览器并显示退出对话框;对话框关闭后优雅停止服务
func runStandalone(srv *http.Server, url string) {
	if os.Getenv(envOpenBrowser) != "0" {
		openBrowser(url)
	}
	go func() {
		title, _ := syscall.UTF16PtrFromString("资金流水智能研判系统")
		text, _ := syscall.UTF16PtrFromString(
			"资金流水智能研判系统已在后台运行,浏览器里已打开:\r\n" + url +
				"\r\n\r\n使用完毕后点击「确定」停止服务并退出。")
		procMessageBoxW.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)),
			mbIconInformation|mbSetForeground|mbTopmost)
		log.Printf("用户关闭了运行提示窗口,服务准备退出")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()
}

func openBrowser(url string) {
	verb, _ := syscall.UTF16PtrFromString("open")
	target, _ := syscall.UTF16PtrFromString(url)
	ret, _, _ := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(target)), 0, 0, swShowNormal)
	if ret <= 32 {
		log.Printf("打开浏览器失败,请手动访问 %s", url)
	}
}
