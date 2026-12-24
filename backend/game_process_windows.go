//go:build windows

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func detachSupervisor(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200}
}

func groupServerProcess(_ *exec.Cmd) {}

// 启动脚本之下的 Java 也要一起结束。
func killServerProcess(cmd *exec.Cmd) error {
	_, err := run("", 10*time.Second, "taskkill.exe", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	return err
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
func windowsProcesses(visit func(*syscall.ProcessEntry32)) bool {
	handle, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(handle)
	var e syscall.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = syscall.Process32First(handle, &e); err == nil; err = syscall.Process32Next(handle, &e) {
		visit(&e)
	}
	return errors.Is(err, syscall.ERROR_NO_MORE_FILES)
}

func windowsPausePrompt() *launcherPrompt {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "cmd.exe", "/d", "/c", "pause")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdin = strings.NewReader("\n")
	out, err := cmd.Output()
	text := bytes.TrimSpace(out)
	if err != nil || len(text) == 0 || len(text) > 256 {
		return nil
	}
	return &launcherPrompt{text: text}
}

func launcherWaitingForInput(pid int, stdin *os.File, promptPrinted bool) bool {
	names := map[int]string{}
	children := map[int][]int{}
	if !windowsProcesses(func(e *syscall.ProcessEntry32) {
		id, parent := int(e.ProcessID), int(e.ParentProcessID)
		names[id] = syscall.UTF16ToString(e.ExeFile[:])
		children[parent] = append(children[parent], id)
	}) {
		return false
	}
	if !onlyLauncherShells(pid, func(id int) (string, []int) { return names[id], children[id] }) {
		return false
	}
	if promptPrinted {
		return true
	}
	input, err := stdin.SyscallConn()
	if err != nil {
		return false
	}
	waiting := false
	err = input.Control(func(fd uintptr) {
		// NPFS 的挂起读取也会占用配额。尝试切换写端的等待模式能区分它和未读数据。
		var info struct {
			pipeType, configuration, maxInstances, instances uint32
			inbound, readAvailable, outbound, writeAvailable uint32
			state, end                                       uint32
		}
		var result [2]uintptr
		const filePipeLocalInformation = 24
		status, _, _ := queryPipeInformation.Call(fd, uintptr(unsafe.Pointer(&result[0])), uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), filePipeLocalInformation)
		quota := info.inbound
		if info.end == 1 { // FILE_PIPE_SERVER_END
			quota = info.outbound
		}
		if status != 0 || info.writeAvailable >= quota {
			return
		}
		mode := uint32(1) // PIPE_NOWAIT
		ok, _, _ := setPipeState.Call(fd, uintptr(unsafe.Pointer(&mode)), 0, 0)
		if ok != 0 {
			mode = 0 // 新建的标准输入管道使用 PIPE_WAIT。
			ok, _, _ = setPipeState.Call(fd, uintptr(unsafe.Pointer(&mode)), 0, 0)
			waiting = ok != 0
		}
	})
	return err == nil && waiting
}

var queryPipeInformation = systemLibrary("ntdll.dll").NewProc("NtQueryInformationFile")
var setPipeState = systemLibrary("kernel32.dll").NewProc("SetNamedPipeHandleState")

func processBelongs(pid, ancestor string) bool {
	if !validPID(pid) || !validPID(ancestor) {
		return false
	}
	if pid == ancestor {
		return true
	}
	parents := map[uint32]uint32{}
	if !windowsProcesses(func(e *syscall.ProcessEntry32) {
		parents[e.ProcessID] = e.ParentProcessID
	}) {
		return false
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
