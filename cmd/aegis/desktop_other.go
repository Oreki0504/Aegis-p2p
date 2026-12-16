//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

func tryLockFile(lockPath string) (func(), error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if err == syscall.EWOULDBLOCK {
			return nil, errDatabaseInUse
		}
		return nil, err
	}
	// Unlinking after unlock could detach the next holder's locked inode.
	return func() { _ = f.Close() }, nil
}

func attachParentConsole() {}

func desktopOwnsProcess() bool {
	return false
}

func hasDesktopGUI() bool {
	if runtime.GOOS == "darwin" {
		return true
	}
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

func defaultDesktopDataDir() string {
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		dir := filepath.Join(xdg, "aegis")
		if os.MkdirAll(dir, 0700) == nil {
			return dir
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dir := filepath.Join(home, ".local", "share", "aegis")
		if os.MkdirAll(dir, 0700) == nil {
			return dir
		}
	}
	return "."
}

func prefersChineseUI() bool {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if strings.HasPrefix(strings.ToLower(os.Getenv(k)), "zh") {
			return true
		}
	}
	return false
}

func openBrowserWindow(rawURL string, slot int) {
	if runtime.GOOS == "darwin" {
		_ = exec.Command("open", rawURL).Start()
		return
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return
	}
	if slot < 1 {
		slot = 1
	}
	offsetX := 110 + ((slot-1)%6)*56
	offsetY := 70 + ((slot-1)%6)*44
	for _, name := range []string{
		"google-chrome", "google-chrome-stable",
		"chromium", "chromium-browser",
		"microsoft-edge", "microsoft-edge-stable",
		"brave-browser",
	} {
		if bin, err := exec.LookPath(name); err == nil {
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
	_ = exec.Command("xdg-open", rawURL).Start()
}
