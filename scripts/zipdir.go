package main

import (
	"archive/zip"
	"log"
	"os"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("用法：go run zipdir.go 源目录 > 文件.zip")
	}
	w := zip.NewWriter(os.Stdout)
	if err := w.AddFS(os.DirFS(os.Args[1])); err != nil {
		log.Fatal(err)
	}
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}
}
