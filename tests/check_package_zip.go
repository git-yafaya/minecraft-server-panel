package main

import (
	"archive/zip"
	"log"
	"os"
	"strings"
	"unicode/utf8"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("用法：go run check_package_zip.go 安装包.zip")
	}
	r, err := zip.OpenReader(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close()
	for _, f := range r.File {
		if f.Name == "MC-Server-Panel/start-panel.sh" && f.Mode().Perm()&0o100 == 0 {
			log.Fatal("ZIP 中的 start-panel.sh 缺少所有者可执行权限")
		}
		if strings.Contains(f.Name, `\`) {
			log.Fatalf("ZIP 中央目录路径含反斜杠：%q", f.Name)
		}
		if !utf8.ValidString(f.Name) {
			log.Fatalf("ZIP 中央目录文件名不是有效 UTF-8：%q", f.Name)
		}
		if utf8.RuneCountInString(f.Name) < len(f.Name) && f.Flags&0x800 == 0 {
			log.Fatalf("ZIP 中央目录非 ASCII 路径缺少 UTF-8 标志：%q", f.Name)
		}
	}
}
