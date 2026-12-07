package main

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

type logCodePage uint32

const (
	fileCodePage    logCodePage = 0 // Win32 CP_ACP
	consoleCodePage logCodePage = 1 // Win32 CP_OEMCP
	utf8CodePage    logCodePage = 65001
)

func logFileCodePage(path string) logCodePage {
	if filepath.Base(path) == "console.log" {
		return consoleCodePage
	}
	return fileCodePage
}

// 包装脚本和游戏可能向同一文件写入不同编码。按完整行解码，保留原始字节游标。
func (cp logCodePage) decode(raw []byte) string {
	if utf8.Valid(raw) {
		return string(raw)
	}
	var text strings.Builder
	for line := range bytes.SplitAfterSeq(raw, []byte{'\n'}) {
		if utf8.Valid(line) {
			text.Write(line)
		} else {
			text.WriteString(cp.decodeLegacy(line))
		}
	}
	return text.String()
}

// 有界摘要在行内截断时，末尾可能只取到一个 UTF-8 字符的开头。
func completeUTF8Prefix(raw []byte) []byte {
	for i := len(raw) - 1; i >= max(0, len(raw)-utf8.UTFMax+1); i-- {
		if utf8.RuneStart(raw[i]) {
			if !utf8.FullRune(raw[i:]) {
				return raw[:i]
			}
			break
		}
	}
	return raw
}

// 文件首尾节选的字节限额可能落在一个字符中间，仅在原字节确实构成跨界 UTF-8 字符时内缩。
func logRuneBounds(raw []byte, at int) (int, int) {
	left := len(completeUTF8Prefix(raw[:at]))
	if left < at {
		_, size := utf8.DecodeRune(raw[left:])
		if left+size > at {
			return left, left + size
		}
	}
	return at, at
}

func fileRuneBounds(f io.ReaderAt, at int64) (int64, int64, error) {
	start := max(int64(0), at-utf8.UTFMax+1)
	var window [2 * (utf8.UTFMax - 1)]byte
	n, err := f.ReadAt(window[:], start)
	if err != nil && err != io.EOF {
		return 0, 0, err
	}
	if int64(n) < at-start {
		return 0, 0, io.ErrUnexpectedEOF
	}
	left, right := logRuneBounds(window[:n], int(at-start))
	return start + int64(left), start + int64(right), nil
}
