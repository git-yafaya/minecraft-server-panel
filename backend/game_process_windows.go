//go:build windows

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

func detachSupervisor(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200}
}

// 创建服务端目前仅在 macOS ARM64 开放。
func configureInstallerProcess(_ *exec.Cmd) {}

func serverCommand(args []string) (*exec.Cmd, error) {
	ext := strings.ToLower(filepath.Ext(args[0]))
	if ext != ".bat" && ext != ".cmd" {
		return exec.Command(args[0], args[1:]...), nil
	}
	// cmd.exe 会进行二次展开；批处理只接收可按字面量传递的参数。
	quoted := make([]string, len(args))
	for i, arg := range args {
		if strings.ContainsAny(arg, "\x00\r\n\"%!^") {
			return nil, errors.New("批处理路径或参数含 cmd.exe 展开字符，请使用独立可执行程序")
		}
		quoted[i] = `"` + arg + `"`
	}
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /s /c "` + strings.Join(quoted, " ") + `"`, HideWindow: true}
	return cmd, nil
}
func processBelongs(pid, ancestor string) bool {
	if !validPID(pid) || !validPID(ancestor) {
		return false
	}
	if pid == ancestor {
		return true
	}
	handle, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(handle)
	var e syscall.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	parents := map[uint32]uint32{}
	for err = syscall.Process32First(handle, &e); err == nil; err = syscall.Process32Next(handle, &e) {
		parents[e.ProcessID] = e.ParentProcessID
	}
	p, _ := strconv.ParseUint(pid, 10, 32)
	owner, _ := strconv.ParseUint(ancestor, 10, 32)
	for n := 0; p != 0 && n < len(parents); n++ {
		p = uint64(parents[uint32(p)])
		if p == owner {
			return true
		}
	}
	return false
}
func javaLockOwner(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	free, err := tryFileLock(f)
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil || free {
		return "", err
	}
	// 只接受 Restart Manager 能唯一归属的文件占用者。
	return windowsFileOwner(path), nil
}

// 即使显式的 MC_PANEL_HOME 在共享磁盘上，DPAPI 也只允许当前 Windows 用户解密控制凭证。
type dataBlob struct {
	size uint32
	data *byte
}

func systemLibrary(name string) *syscall.LazyDLL {
	return syscall.NewLazyDLL(filepath.Join(os.Getenv("SystemRoot"), "System32", name))
}

var crypt32 = systemLibrary("crypt32.dll")

func protectControlRecord(data []byte, encode bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("进程控制记录为空")
	}
	in := dataBlob{uint32(len(data)), &data[0]}
	var out dataBlob
	name := "CryptUnprotectData"
	if encode {
		name = "CryptProtectData"
	}
	ret, _, err := crypt32.NewProc(name).Call(uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&out)))
	runtime.KeepAlive(data)
	if ret == 0 {
		return nil, err
	}
	defer syscall.LocalFree(syscall.Handle(unsafe.Pointer(out.data)))
	return bytes.Clone(unsafe.Slice(out.data, out.size)), nil
}

type restartProcess struct {
	pid                                   uint32
	start                                 syscall.Filetime
	app                                   [256]uint16
	service                               [64]uint16
	appType, status, session, restartable uint32
}

var restartManager = systemLibrary("rstrtmgr.dll")

func windowsFileOwner(path string) string {
	var session uint32
	var key [33]uint16
	r, _, _ := restartManager.NewProc("RmStartSession").Call(uintptr(unsafe.Pointer(&session)), 0, uintptr(unsafe.Pointer(&key[0])))
	if r != 0 {
		return "occupied"
	}
	defer restartManager.NewProc("RmEndSession").Call(uintptr(session))
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "occupied"
	}
	r, _, _ = restartManager.NewProc("RmRegisterResources").Call(uintptr(session), 1, uintptr(unsafe.Pointer(&name)), 0, 0, 0, 0)
	if r != 0 {
		return "occupied"
	}
	var needed, reboot uint32
	var owners [4]restartProcess
	n := uint32(len(owners))
	r, _, _ = restartManager.NewProc("RmGetList").Call(uintptr(session), uintptr(unsafe.Pointer(&needed)), uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&owners[0])), uintptr(unsafe.Pointer(&reboot)))
	if r != 0 || n != 1 || owners[0].pid == 0 {
		return "occupied"
	}
	return strconv.FormatUint(uint64(owners[0].pid), 10)
}
