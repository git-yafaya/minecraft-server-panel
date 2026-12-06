package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// 启动器只在自动识别失败时询问。选择过程不启动游戏，也不改已有启动配置。
func setupGame(root string, input io.Reader, output io.Writer) (*localGame, error) {
	game, cause := bindGame(root)
	if cause == nil {
		return game, nil
	}
	dir := filepath.Join(root, ".mc-panel")
	path := filepath.Join(dir, "launch.json")
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return nil, cause
	}
	if _, _, err := discoverLaunch(root, ""); err == nil {
		return nil, cause
	}
	files, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var choices []string
	for _, file := range files {
		if !file.Type().IsRegular() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(file.Name()))
		win := runtime.GOOS == "windows"
		ok := ext == ".jar" || win && (ext == ".exe" || ext == ".bat" || ext == ".cmd") || !win && (ext == ".sh" || ext == ".command")
		if !ok && !win && ext == "" {
			info, e := file.Info()
			ok = e == nil && info.Mode()&0111 != 0
		}
		if ok {
			choices = append(choices, file.Name())
		}
	}
	if len(choices) == 0 {
		return nil, cause
	}
	fmt.Fprintln(output, cause)
	for i, name := range choices {
		fmt.Fprintf(output, "  %d. %q\n", i+1, name)
	}
	fmt.Fprint(output, "选择平时用来开服的文件（输入序号，回车取消）：")
	scan := bufio.NewScanner(input)
	if !scan.Scan() || strings.TrimSpace(scan.Text()) == "" {
		return nil, cause
	}
	n, err := strconv.Atoi(strings.TrimSpace(scan.Text()))
	if err != nil || n < 1 || n > len(choices) {
		return nil, invalid("启动文件序号无效，请重新打开启动器")
	}
	name := choices[n-1]
	fmt.Fprint(output, "服务端类型：回车自动识别，或输入 1 Java、2 基岩版、3 自定义：")
	if !scan.Scan() {
		return nil, invalid("尚未完成接入")
	}
	edition, ok := map[string]string{"": "", "1": "java", "2": "bedrock", "3": "custom"}[strings.TrimSpace(scan.Text())]
	if !ok {
		return nil, invalid("服务端类型无效")
	}
	conf := launchConfig{Edition: edition, Command: []string{name}}
	if edition == "custom" {
		fmt.Fprint(output, "正常停服指令（回车使用 stop）：")
		if !scan.Scan() {
			return nil, invalid("尚未完成接入")
		}
		conf.StopCommand = strings.TrimSpace(scan.Text())
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	temp, err := os.CreateTemp(dir, ".launch-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(temp.Name())
	writeErr := json.NewEncoder(temp).Encode(conf)
	closeErr := temp.Close()
	if writeErr != nil {
		return nil, writeErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if _, err = bindGameConfig(root, temp.Name()); err != nil {
		return nil, err
	}
	if err = os.Link(temp.Name(), path); err != nil {
		return nil, wrap("无法保存所选启动入口", err)
	}
	return bindGame(root)
}
