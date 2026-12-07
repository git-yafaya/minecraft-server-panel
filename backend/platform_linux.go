package main

/*
#define _GNU_SOURCE
#include <unistd.h>
#include <sys/syscall.h>
#include <fcntl.h>
#include <stdlib.h>
static int exchange_dirs(const char *a, const char *b) {
	return syscall(SYS_renameat2, AT_FDCWD, a, AT_FDCWD, b, 2); // RENAME_EXCHANGE
}
*/
import "C"

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func hostMemoryMiB() int {
	var s syscall.Sysinfo_t
	if syscall.Sysinfo(&s) != nil {
		return 0
	}
	return int(uint64(s.Totalram) * uint64(s.Unit) >> 20)
}

func mark(st os.FileInfo) fileMark {
	s := st.Sys().(*syscall.Stat_t)
	return fileMark{s.Ino, st.Size(), st.ModTime().UnixNano(), s.Ctim.Nano()}
}

func swapWorlds(first, second string) error {
	a, b := C.CString(first), C.CString(second)
	defer C.free(unsafe.Pointer(a))
	defer C.free(unsafe.Pointer(b))
	if rc, err := C.exchange_dirs(a, b); rc != 0 {
		if err == syscall.ENOSYS || err == syscall.EOPNOTSUPP || err == syscall.EXDEV {
			return fmt.Errorf("当前系统或文件系统不支持自动交换存档目录。详情：%w", err)
		}
		return fmt.Errorf("自动交换存档目录失败，请检查目录和权限。详情：%w", err)
	}
	return nil
}

func processRSS(pid string) *float64 {
	if !validPID(pid) {
		return nil
	}
	b, err := os.ReadFile(filepath.Join("/proc", pid, "statm"))
	fields := strings.Fields(string(b))
	if err != nil || len(fields) < 2 {
		return nil
	}
	pages, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return nil
	}
	mib := float64(pages) * float64(os.Getpagesize()) / (1024 * 1024)
	return &mib
}

func processBelongs(pid, ancestor string) bool {
	if !validPID(pid) || !validPID(ancestor) {
		return false
	}
	if pid == ancestor {
		return true
	}
	tree, err := run("", 2*time.Second, "/bin/ps", "-axo", "pid=,ppid=")
	return err == nil && hasAncestor(tree, pid, ancestor)
}
