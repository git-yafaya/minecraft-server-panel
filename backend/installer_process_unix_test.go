//go:build darwin || linux

package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCanceledInstallerStopsChild(t *testing.T) {
	if addr := os.Getenv("MC_PANEL_INSTALLER_CHILD_TEST"); addr != "" {
		c, err := net.DialTimeout("tcp4", addr, 3*time.Second)
		must(t, err)
		defer c.Close()
		_, _ = io.Copy(io.Discard, c)
		return
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	must(t, err)
	defer listener.Close()
	must(t, listener.SetDeadline(time.Now().Add(5*time.Second)))
	t.Setenv("MC_PANEL_INSTALLER_CHILD_TEST", listener.Addr().String())
	exe, err := os.Executable()
	must(t, err)
	t.Setenv("MC_PANEL_INSTALLER_TEST_BINARY", exe)
	dir := t.TempDir()
	java := filepath.Join(dir, "java")
	must(t, os.WriteFile(java, []byte("#!/bin/sh\n\"$MC_PANEL_INSTALLER_TEST_BINARY\" -test.run='^TestCanceledInstallerStopsChild$' &\nwait\n"), 0700))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		r := serverRelease{Engine: "neoforge", Loader: "21.1.268", jar: "fixture.jar"}
		_, err := r.install(ctx, dir, java, nil)
		done <- err
	}()
	// 只有孙进程持有连接。关闭测试端连接也能在断言失败时让夹具自行退出。
	conn, err := listener.AcceptTCP()
	must(t, err)
	defer conn.Close()
	cancel()
	must(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
	if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("取消后安装器的子进程仍持有连接：%v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("取消后安装任务未回收")
	}
}
