//go:build linux || windows

package main

import (
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

const retiredLocation = ".mc-panel/retired-worlds/"

func retireWorld(path string) error {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer root.Close()
	dir := filepath.Join(".mc-panel", "retired-worlds")
	if err = root.MkdirAll(dir, 0700); err != nil {
		return err
	}
	id, err := uniqueID()
	if err != nil {
		return err
	}
	name := filepath.Base(path)
	entry := filepath.Join(dir, name+"-"+id[:8])
	if err = root.Mkdir(entry, 0700); err != nil {
		return err
	}
	if err = root.Rename(name, filepath.Join(entry, name)); err != nil {
		_ = root.Remove(entry)
	}
	return err
}

func cloneWorld(source, dest string, files map[string]fileMark) error {
	root, err := os.OpenRoot(source)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = os.Mkdir(dest, 0700); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		st, err := root.Lstat(name)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, name)
		if st.IsDir() {
			if err = os.Mkdir(target, 0700); err != nil {
				return err
			}
			continue
		}
		if !st.Mode().IsRegular() {
			return invalid("存档含有链接或特殊文件")
		}
		if err = copyWorldFile(root, name, target); err != nil {
			return err
		}
	}
	return nil
}

func copyWorldFile(root *os.Root, name, target string) error {
	src, err := root.Open(name)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}
