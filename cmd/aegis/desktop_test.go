package main

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDatabaseLockAllModes(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("AEGIS_INFRA", "")
	path := filepath.Join(dir, "aegis.db")
	unlock, err := lockDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()

	for _, mode := range []string{"-cli", "-web", "-serve", "-desktop"} {
		t.Run(mode, func(t *testing.T) {
			flags, args := flag.CommandLine, os.Args
			defer func() { flag.CommandLine, os.Args = flags, args }()
			flag.CommandLine = flag.NewFlagSet("aegis", flag.ContinueOnError)
			// Prevent network startup even if the instance check regresses.
			os.Args = []string{"aegis", mode, "-db", "aegis.db", "-listen", "invalid", "-no-open"}
			if err := run(); !errors.Is(err, errDatabaseInUse) {
				t.Fatalf("expected database in use, got %v", err)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("database opened before acquiring the lock: %v", err)
			}
		})
	}
}

func TestSelectAutoDBReusesReleasedSlot(t *testing.T) {
	dir := t.TempDir()
	first, releaseFirst, slot, err := selectAutoDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	if slot != 1 || first != filepath.Join(dir, "aegis.db") {
		releaseFirst()
		t.Fatalf("unexpected first slot %d: %s", slot, first)
	}
	second, releaseSecond, slot, err := selectAutoDB(dir)
	releaseFirst()
	if err != nil {
		t.Fatal(err)
	}
	defer releaseSecond()
	if slot != 2 || second != filepath.Join(dir, "aegis-2.db") {
		t.Fatalf("unexpected second slot %d: %s", slot, second)
	}
	if _, err := os.Stat(first + ".lock"); err != nil {
		t.Fatalf("lock file must remain in place after close: %v", err)
	}
	again, releaseAgain, slot, err := selectAutoDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseAgain()
	if slot != 1 || again != first {
		t.Fatalf("released slot was not reused: %d %s", slot, again)
	}
}

func TestSelectAutoDBReportsPathErrors(t *testing.T) {
	_, _, _, err := selectAutoDB(filepath.Join(t.TempDir(), "missing"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing directory error, got %v", err)
	}
}

func TestDatabaseLockRejectsDSNOptions(t *testing.T) {
	if release, err := lockDB(filepath.Join(t.TempDir(), "alice.db?x")); err == nil {
		release()
		t.Fatal("accepted SQLite options as part of a filename")
	}
}

func TestDatabaseLockSymlink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "alice.db")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	link := filepath.Join(dir, "alias.db")
	if err := os.Symlink(path, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create symlink: %v", err)
		}
		t.Fatal(err)
	}
	if _, err := filepath.EvalSymlinks(link); errors.Is(err, os.ErrPermission) {
		t.Skipf("cannot resolve test symlink: %v", err)
	}
	if release, err := lockDB(link); err == nil {
		release()
		t.Fatal("locked database twice through symlink")
	} else if !errors.Is(err, errDatabaseInUse) {
		t.Fatal(err)
	}
}
