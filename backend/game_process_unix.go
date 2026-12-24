//go:build darwin || linux

package main

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

func detachSupervisor(cmd *exec.Cmd)                 { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
func serverCommand(args []string) (*exec.Cmd, error) { return exec.Command(args[0], args[1:]...), nil }
func windowsPausePrompt() *launcherPrompt            { return nil }

// 启动脚本和它带起的 Java 同在一个进程组，强制结束时才能一起收掉。
func groupServerProcess(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func killServerProcess(cmd *exec.Cmd) error {
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != syscall.ESRCH {
		return err
	}
	return nil
}

func configureInstallerProcess(cmd *exec.Cmd) {
	detachSupervisor(cmd)
	// 安装器及其派生工具处在独立进程组，取消后才能安全清理暂存目录。
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != syscall.ESRCH {
			return err
		}
		return os.ErrProcessDone
	}
}

func javaLockOwner(path string) (string, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	// Java FileChannel 的世界锁是 POSIX 记录锁，文件保留在离线世界中。
	lock := syscall.Flock_t{Type: syscall.F_WRLCK, Whence: 0, Start: 0, Len: 0}
	if err = syscall.FcntlFlock(f.Fd(), syscall.F_GETLK, &lock); err != nil {
		return "", err
	}
	if lock.Type == syscall.F_UNLCK {
		return "", nil
	}
	if lock.Pid <= 0 {
		return "occupied", nil
	}
	return strconv.Itoa(int(lock.Pid)), nil
}
func protectControlRecord(data []byte, encode bool) ([]byte, error) { return data, nil }
