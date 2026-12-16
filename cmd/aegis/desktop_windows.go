//go:build windows

package main

import (
	"fmt"
	"log"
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
	procAttachConsole        = kernel32.NewProc("AttachConsole")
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

// A GUI executable can reuse its caller's terminal for CLI commands. Keep
// inherited pipes and files intact, and never allocate a new console.
func attachParentConsole() {
	_, inErr := os.Stdin.Stat()
	_, outErr := os.Stdout.Stat()
	_, stderrErr := os.Stderr.Stat()
	if inErr == nil && outErr == nil && stderrErr == nil {
		return
	}
	const attachParentProcess = 0xffffffff
	if ok, _, _ := procAttachConsole.Call(attachParentProcess); ok == 0 {
		return
	}
	// Go cached the original handles before AttachConsole ran.
	restore := func(file **os.File, id int, name string, missing error) {
		if missing == nil {
			return
		}
		if h, err := syscall.GetStdHandle(id); err == nil && h != 0 {
			*file = os.NewFile(uintptr(h), name)
		}
	}
	restore(&os.Stdin, syscall.STD_INPUT_HANDLE, "stdin", inErr)
	restore(&os.Stdout, syscall.STD_OUTPUT_HANDLE, "stdout", outErr)
	restore(&os.Stderr, syscall.STD_ERROR_HANDLE, "stderr", stderrErr)
	log.SetOutput(os.Stderr)
}

func desktopOwnsProcess() bool {
	var pids [2]uint32
	count, _, _ := procGetConsoleProcessLst.Call(uintptr(unsafe.Pointer(&pids[0])), 2)
	if count == 0 {
		// The GUI build has no console. Exit when its last chat window closes.
		return true
	}
	// A plain go build still creates a console. Hide only a dedicated one.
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
