package main

import (
	"os"
	"strconv"
	"testing"
)

func TestHostAndInstanceLock(t *testing.T) {
	dir := t.TempDir()
	n, err := availableBytes(dir)
	if err != nil || n == 0 || hostMemoryMiB() <= 0 {
		t.Fatal(n, err, hostMemoryMiB())
	}
	rss := processRSS(strconv.Itoa(os.Getpid()))
	if rss == nil || *rss <= 0 {
		t.Fatal("未能采集本进程常驻内存")
	}
	first, err := lockPanelDirectory(dir)
	must(t, err)
	if other, err := lockPanelDirectory(dir); err == nil {
		other.Close()
		t.Fatal("同目录的两个面板同时获得了锁")
	}
	must(t, first.Close())
	second, err := lockPanelDirectory(dir)
	must(t, err)
	must(t, second.Close())
}
