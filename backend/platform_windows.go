package main

/*
#cgo LDFLAGS: -lpsapi
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <psapi.h>
static unsigned long long host_bytes(void) {
	MEMORYSTATUSEX s = {0}; s.dwLength = sizeof(s);
	return GlobalMemoryStatusEx(&s) ? s.ullTotalPhys : 0;
}
static unsigned long long process_bytes(DWORD pid) {
	HANDLE h = OpenProcess(PROCESS_QUERY_INFORMATION | PROCESS_VM_READ, FALSE, pid);
	if (!h) return 0;
	PROCESS_MEMORY_COUNTERS s = {0}; s.cb = sizeof(s);
	BOOL ok = GetProcessMemoryInfo(h, &s, sizeof(s));
	CloseHandle(h);
	return ok ? s.WorkingSetSize : 0;
}
static DWORD try_lock(uintptr_t fd) {
	OVERLAPPED o = {0};
	return LockFileEx((HANDLE)fd, LOCKFILE_EXCLUSIVE_LOCK | LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, &o) ? ERROR_SUCCESS : GetLastError();
}
static DWORD disk_free(const WCHAR *path, unsigned long long *bytes) {
	ULARGE_INTEGER n;
	if (!GetDiskFreeSpaceExW(path, &n, NULL, NULL)) return GetLastError();
	*bytes = n.QuadPart;
	return ERROR_SUCCESS;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

func (cp logCodePage) decodeLegacy(raw []byte) string {
	if len(raw) > 0 && len(raw) <= math.MaxInt32 {
		in, size := (*C.CHAR)(unsafe.Pointer(&raw[0])), C.int(len(raw))
		n := C.MultiByteToWideChar(C.UINT(cp), 0, in, size, nil, 0)
		if n > 0 {
			out := make([]uint16, n)
			n = C.MultiByteToWideChar(C.UINT(cp), 0, in, size, (*C.WCHAR)(unsafe.Pointer(&out[0])), n)
			if n > 0 {
				return string(utf16.Decode(out[:n]))
			}
		}
	}
	return strings.ToValidUTF8(string(raw), "�")
}

func (cp logCodePage) encodeCommand(text string) (string, error) {
	if text == "" {
		return "", nil
	}
	wide := utf16.Encode([]rune(text))
	in, size := (*C.WCHAR)(unsafe.Pointer(&wide[0])), C.int(len(wide))
	n := C.WideCharToMultiByte(C.UINT(cp), 0, in, size, nil, 0, nil, nil)
	if n > 0 {
		out := make([]byte, n)
		n = C.WideCharToMultiByte(C.UINT(cp), 0, in, size, (*C.CHAR)(unsafe.Pointer(&out[0])), n, nil, nil)
		// Windows 可把不支持的字符替换成问号或近似字符，回转核对后才允许写入游戏。
		if n > 0 && cp.decodeLegacy(out[:n]) == text {
			return string(out[:n]), nil
		}
	}
	return "", fmt.Errorf("此指令包含 Java 控制台代码页 %d 无法表示的字符", cp)
}

func hostMemoryMiB() int { return int(C.host_bytes() >> 20) }

func processRSS(pid string) *float64 {
	n, err := strconv.ParseUint(pid, 10, 32)
	if err != nil {
		return nil
	}
	bytes := C.process_bytes(C.DWORD(n))
	if bytes == 0 {
		return nil
	}
	mib := float64(bytes) / (1024 * 1024)
	return &mib
}

func mark(st os.FileInfo) fileMark {
	s := st.Sys().(*syscall.Win32FileAttributeData)
	return fileMark{uint64(s.CreationTime.Nanoseconds()), st.Size(), st.ModTime().UnixNano(), int64(s.FileAttributes)}
}

func statLogFile(f *os.File) (logCursor, time.Time, error) {
	// NTFS 可能将旧的创建时间赋给同名新文件；从读取日志的句柄取得轮转后独立的文件 ID。
	var info syscall.ByHandleFileInformation
	err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info)
	runtime.KeepAlive(f)
	if err != nil {
		return logCursor{}, time.Time{}, &os.PathError{Op: "GetFileInformationByHandle", Path: f.Name(), Err: err}
	}
	id := uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)
	size := int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow)
	return logCursor{id, size}, time.Unix(0, info.LastWriteTime.Nanoseconds()), nil
}

func tryFileLock(f *os.File) (bool, error) {
	code := C.try_lock(C.uintptr_t(f.Fd()))
	runtime.KeepAlive(f)
	if code == C.ERROR_LOCK_VIOLATION {
		return false, nil
	}
	if code != 0 {
		return false, syscall.Errno(code)
	}
	return true, nil
}

func availableBytes(path string) (uint64, error) {
	ptr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var bytes C.ulonglong
	if code := C.disk_free((*C.WCHAR)(unsafe.Pointer(ptr)), &bytes); code != 0 {
		return 0, syscall.Errno(code)
	}
	return uint64(bytes), nil
}

func swapWorlds(_, _ string) error {
	return errors.New("当前系统或文件系统不支持自动交换存档目录。")
}
