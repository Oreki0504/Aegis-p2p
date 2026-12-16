//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	user32                   = syscall.NewLazyDLL("user32.dll")
	procGetUserDefUILang     = kernel32.NewProc("GetUserDefaultUILanguage")
	procGetConsoleWindow     = kernel32.NewProc("GetConsoleWindow")
	procGetConsoleProcessLst = kernel32.NewProc("GetConsoleProcessList")
	procShowWindow           = user32.NewProc("ShowWindow")
)

func tryLockFile(lockPath string) (func(), error) {
	p, err := syscall.UTF16PtrFromString(lockPath)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(
		p,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0,
		nil,
		syscall.OPEN_ALWAYS,
		syscall.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		const errorSharingViolation syscall.Errno = 32 // ERROR_SHARING_VIOLATION
		if err == errorSharingViolation {
			return nil, errDatabaseInUse
		}
		return nil, err
	}
	return func() { _ = syscall.CloseHandle(h) }, nil
}

// hideTransientConsole hides the black console box ONLY when Windows created a
// dedicated console for an Explorer double-click (process count == 1). Running
// from PowerShell or CMD leaves the user's terminal untouched.
func hideTransientConsole() bool {
	var pids [2]uint32
	count, _, _ := procGetConsoleProcessLst.Call(uintptr(unsafe.Pointer(&pids[0])), 2)
	if count == 1 {
		if hwnd, _, _ := procGetConsoleWindow.Call(); hwnd != 0 {
			_, _, _ = procShowWindow.Call(hwnd, 0) // SW_HIDE
			return true
		}
	}
	return false
}

func hasDesktopGUI() bool {
	return true
}

func defaultDesktopDataDir() string {
	return "."
}

func prefersChineseUI() bool {
	if r, _, _ := procGetUserDefUILang.Call(); r != 0 {
		return (uint16(r) & 0x3ff) == 0x04
	}
	return false
}

func openBrowserWindow(rawURL string, slot int) {
	if slot < 1 {
		slot = 1
	}
	offsetX := 110 + ((slot-1)%6)*56
	offsetY := 70 + ((slot-1)%6)*44
	candidates := []string{
		filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(os.Getenv("ProgramFiles"), `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(os.Getenv("ProgramFiles"), `Google\Chrome\Application\chrome.exe`),
		filepath.Join(os.Getenv("LocalAppData"), `Google\Chrome\Application\chrome.exe`),
	}
	for _, bin := range candidates {
		if bin != "" {
			if st, err := os.Stat(bin); err == nil && !st.IsDir() {
				cmd := exec.Command(
					bin,
					"--app="+rawURL,
					"--window-size=1020,680",
					fmt.Sprintf("--window-position=%d,%d", offsetX, offsetY),
				)
				if cmd.Start() == nil {
					return
				}
			}
		}
	}
	_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL).Start()
}
