package main

/*
#include <stdlib.h>
#include <stdio.h>
#include <sys/sysctl.h>
#include <libproc.h>
static unsigned long long resident_bytes(int pid) {
 struct proc_taskinfo info;
 return proc_pidinfo(pid,PROC_PIDTASKINFO,0,&info,sizeof(info))==sizeof(info) ? info.pti_resident_size : 0;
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
func swapWorlds(first, second string) error {
	a, b := C.CString(first), C.CString(second)
	defer C.free(unsafe.Pointer(a))
	defer C.free(unsafe.Pointer(b))
	// APFS 同时交换两棵完整目录，进程退出也不会留下半个世界。
	if rc, err := C.renamex_np(a, b, C.RENAME_SWAP); rc != 0 {
		return fmt.Errorf("交换世界目录失败：%w", err)
	}
	return nil
}

const retiredLocation = "废纸篓"

func retireWorld(path string) error {
	_, err := run("", 30*time.Second, "/usr/bin/trash", path)
	return err
}

func cloneWorld(source, dest string, _ map[string]fileMark) error {
	_, err := run("", 120*time.Second, "/bin/cp", "-cRp", source, dest)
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
