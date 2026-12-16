package main

import (
	"os"
	"testing"
)

func TestWindowsLaunchMode(t *testing.T) {
	args, stdin := os.Args, os.Stdin
	defer func() { os.Args, os.Stdin = args, stdin }()
	os.Args = []string{"aegis.exe"}
	os.Stdin = nil
	if !isInteractiveLaunch() {
		t.Fatal("a GUI launch without stdin must open the desktop")
	}
	for _, mode := range []string{"-cli", "-serve", "-web", "-help"} {
		os.Args = []string{"aegis.exe", mode}
		if isInteractiveLaunch() {
			t.Fatalf("%s must not trigger automatic desktop mode", mode)
		}
	}
	os.Args = []string{"aegis.exe"}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	os.Stdin = reader
	if isInteractiveLaunch() {
		t.Fatal("piped commands must still go to the CLI")
	}
}
