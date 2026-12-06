//go:build darwin || linux

package main

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

func detachSupervisor(cmd *exec.Cmd)                 { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
func serverCommand(args []string) (*exec.Cmd, error) { return exec.Command(args[0], args[1:]...), nil }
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

func protectControlRecord(data []byte, encode bool) ([]byte, error) { return data, nil }
