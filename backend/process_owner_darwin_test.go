package main

import (
	"os"
	"os/exec"
	"strconv"
	"testing"
)

func TestDarwinLockOwnerParent(t *testing.T) {
	cmd := exec.Command("/bin/cat")
	input, err := cmd.StdinPipe()
	must(t, err)
	must(t, cmd.Start())
	defer func() { input.Close(); cmd.Wait() }()
	self, child := strconv.Itoa(os.Getpid()), strconv.Itoa(cmd.Process.Pid)
	if !processBelongs(child, self) || processBelongs(self, child) || processBelongs("occupied", self) {
		t.Fatal("存档锁的父子进程归属判定错误")
	}
}
