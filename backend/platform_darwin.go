package main

/*
#include <stdlib.h>
#include <stdio.h>
#include <unistd.h>
#include <sys/sysctl.h>
#include <libproc.h>
#include <sys/pipe.h>
#include <errno.h>
static int launcher_children(int pid, int *children, int bytes) {
 errno = 0;
 int n = proc_listchildpids(pid, children, bytes);
 return n == 0 && errno != 0 ? -1 : n;
}
static int launcher_reading_stdin(int pid, int fd) {
 struct pipe_fdinfo reader, writer;
 return proc_pidfdinfo(pid, 0, PROC_PIDFDPIPEINFO, &reader, sizeof(reader)) == sizeof(reader)
     && (reader.pipeinfo.pipe_status & PIPE_WANTR)
     && proc_pidfdinfo(getpid(), fd, PROC_PIDFDPIPEINFO, &writer, sizeof(writer)) == sizeof(writer)
     && reader.pipeinfo.pipe_handle == writer.pipeinfo.pipe_peerhandle;
}
static unsigned long long resident_bytes(int pid) {
 struct proc_taskinfo info;
 return proc_pidinfo(pid,PROC_PIDTASKINFO,0,&info,sizeof(info))==sizeof(info) ? info.pti_resident_size : 0;
}
static int parent_pid(int pid) {
 struct proc_bsdshortinfo info;
 return proc_pidinfo(pid, PROC_PIDT_SHORTBSDINFO, 0, &info, sizeof(info)) == sizeof(info)
     && info.pbsi_pid == pid ? (int)info.pbsi_ppid : 0;
}
static unsigned long long host_bytes(void) {
 unsigned long long size=0; size_t len=sizeof(size);
 return sysctlbyname("hw.memsize",&size,&len,NULL,0)==0 ? size : 0;
}
*/
import "C"
import (
	"fmt"
	"os"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

func hostMemoryMiB() int { return int(C.host_bytes() / (1024 * 1024)) }

func launcherWaitingForInput(pid int, stdin *os.File, _ bool) bool {
	input, err := stdin.SyscallConn()
	if err != nil {
		return false
	}
	reading := false
	alone := onlyLauncherShells(pid, func(id int) (string, []int) {
		var path [C.PROC_PIDPATHINFO_MAXSIZE]C.char
		var children [32]C.int
		if C.proc_pidpath(C.int(id), unsafe.Pointer(&path[0]), C.uint32_t(len(path))) <= 0 {
			return "", nil
		}
		name := C.GoString(&path[0])
		if !launcherShell(name) {
			return name, nil
		}
		n := int(C.launcher_children(C.int(id), &children[0], C.int(unsafe.Sizeof(children))))
		if n < 0 || n >= len(children) {
			return "", nil
		}
		if n == 0 {
			_ = input.Control(func(fd uintptr) {
				reading = reading || C.launcher_reading_stdin(C.int(id), C.int(fd)) != 0
			})
		}
		pids := make([]int, n)
		for i := range pids {
			pids[i] = int(children[i])
		}
		return name, pids
	})
	return alone && reading
}
func swapWorlds(first, second string) error {
	a, b := C.CString(first), C.CString(second)
	defer C.free(unsafe.Pointer(a))
	defer C.free(unsafe.Pointer(b))
	// APFS 同时交换两棵完整目录，进程退出也不会留下半个世界。
	if rc, err := C.renamex_np(a, b, C.RENAME_SWAP); rc != 0 {
		return fmt.Errorf("交换存档目录失败：%w", err)
	}
	return nil
}

const retiredLocation = "废纸篓"

func retireWorld(path string) error {
	_, err := run("", 30*time.Second, "/usr/bin/trash", path)
	return err
}

// 存档和备份不在同一个 APFS 卷上时，cp 会退回逐字节复制，几十 GB 要等很久。
const worldCopyLimit = 30 * time.Minute

func cloneWorld(source, dest string, _ map[string]fileMark) error {
	_, err := run("", worldCopyLimit, "/bin/cp", "-cRp", source, dest)
	return err
}

func mark(st os.FileInfo) fileMark {
	s := st.Sys().(*syscall.Stat_t)
	return fileMark{s.Ino, st.Size(), st.ModTime().UnixNano(), s.Ctimespec.Nano()}
}

func processRSS(pid string) *float64 {
	if !validPID(pid) {
		return nil
	}
	n, err := strconv.Atoi(pid)
	if err != nil {
		return nil
	}
	bytes := C.resident_bytes(C.int(n))
	if bytes == 0 {
		return nil
	}
	mib := float64(bytes) / (1024 * 1024)
	return &mib
}

// 从存档锁持有者逐级向上核对，包装脚本启动 Java 时也无需读取全机进程列表。
func processBelongs(pid, ancestor string) bool {
	child, err := strconv.ParseInt(pid, 10, 32)
	if err != nil || child <= 0 {
		return false
	}
	owner, err := strconv.ParseInt(ancestor, 10, 32)
	if err != nil || owner <= 0 {
		return false
	}
	for child > 0 {
		if child == owner {
			return true
		}
		child = int64(C.parent_pid(C.int(child)))
	}
	return false
}
