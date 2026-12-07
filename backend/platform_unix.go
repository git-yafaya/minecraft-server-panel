//go:build darwin || linux

package main

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"time"
)

func (logCodePage) decodeLegacy(raw []byte) string {
	return strings.ToValidUTF8(string(raw), "�")
}

func (logCodePage) encodeCommand(text string) (string, error) { return text, nil }

func statLogFile(f *os.File) (logCursor, time.Time, error) {
	st, err := f.Stat()
	if err != nil {
		return logCursor{}, time.Time{}, err
	}
	return logCursor{mark(st).inode, st.Size()}, st.ModTime(), nil
}

func tryFileLock(f *os.File) (bool, error) {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}

func availableBytes(path string) (uint64, error) {
	var disk syscall.Statfs_t
	err := syscall.Statfs(path, &disk)
	return uint64(disk.Bavail) * uint64(disk.Bsize), err
}
