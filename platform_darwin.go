package main

/*
#include <stdlib.h>
#include <stdio.h>
#include <sys/sysctl.h>
static unsigned long long host_bytes(void) {
 unsigned long long size=0; size_t len=sizeof(size);
 return sysctlbyname("hw.memsize",&size,&len,NULL,0)==0 ? size : 0;
}
*/
import "C"
import (
	"fmt"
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
