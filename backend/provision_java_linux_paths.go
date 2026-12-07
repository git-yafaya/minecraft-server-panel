package main

import (
	"debug/elf"
	"os"
	"path/filepath"
)

// Linux JRE 的 release 有时只有版本；由启动文件确认实际架构，全程无需执行候选 Java。
func linuxJavaArch(bin string) string {
	f, err := elf.Open(bin)
	if err != nil {
		return ""
	}
	defer f.Close()
	if f.Data != elf.ELFDATA2LSB || f.Type != elf.ET_EXEC && f.Type != elf.ET_DYN || f.OSABI != elf.ELFOSABI_NONE && f.OSABI != elf.ELFOSABI_LINUX {
		return ""
	}
	switch {
	case f.Class == elf.ELFCLASS64 && f.Machine == elf.EM_X86_64:
		return "x86_64"
	case f.Class == elf.ELFCLASS64 && f.Machine == elf.EM_AARCH64:
		return "arm64"
	case f.Class == elf.ELFCLASS32 && f.Machine == elf.EM_386:
		return "x86"
	}
	return ""
}

func linuxJavaCandidates(systemJVMs string, add func(bin, source string)) {
	fromHome := func(dir string) {
		add(filepath.Join(dir, "bin", "java"), "本机")
		add(filepath.Join(dir, "jre", "bin", "java"), "本机")
	}
	if dir := os.Getenv("JAVA_HOME"); filepath.IsAbs(dir) {
		fromHome(dir)
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(dir) {
			add(filepath.Join(dir, "java"), "本机")
		}
	}
	sdk := os.Getenv("SDKMAN_CANDIDATES_DIR")
	if !filepath.IsAbs(sdk) {
		root := os.Getenv("SDKMAN_DIR")
		if !filepath.IsAbs(root) {
			home, _ := os.UserHomeDir()
			root = filepath.Join(home, ".sdkman")
		}
		sdk = filepath.Join(root, "candidates")
	}
	for _, dir := range []string{systemJVMs, filepath.Join(sdk, "java")} {
		if !filepath.IsAbs(dir) {
			continue
		}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				fromHome(filepath.Join(dir, e.Name()))
			}
		}
	}
}
