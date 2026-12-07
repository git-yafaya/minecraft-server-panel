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

func launcherWaitingForInput(pid int, stdin *os.File, _ bool) bool {
	input, err := stdin.Stat()
	if err != nil {
		return false
	}
	reading := false
	alone := onlyLauncherShells(pid, func(id int) (string, []int) {
		dir := filepath.Join("/proc", strconv.Itoa(id))
		name, err := os.Readlink(filepath.Join(dir, "exe"))
		if err != nil {
			return "", nil
		}
		if !launcherShell(name) {
			return name, nil
		}
		// children 按线程记录。普通启动 shell 只有一个线程，其他情况保留输入。
		tasks, err := os.ReadDir(filepath.Join(dir, "task"))
		if err != nil || len(tasks) != 1 || tasks[0].Name() != strconv.Itoa(id) {
			return "", nil
		}
		data, err := os.ReadFile(filepath.Join(dir, "task", tasks[0].Name(), "children"))
		if err != nil {
			return "", nil
		}
		var children []int
		for child := range strings.FieldsSeq(string(data)) {
			pid, err := strconv.Atoi(child)
			if err != nil {
				return "", nil
			}
			children = append(children, pid)
		}
		if len(children) == 0 {
			call, err := os.ReadFile(filepath.Join(dir, "syscall"))
			fields := strings.Fields(string(call))
			if err == nil && len(fields) >= 2 && fields[0] == strconv.Itoa(syscall.SYS_READ) && fields[1] == "0x0" {
				fd, err := os.Stat(filepath.Join(dir, "fd", "0"))
				reading = reading || err == nil && os.SameFile(input, fd)
			}
		}
		return name, children
	})
	return alone && reading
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
