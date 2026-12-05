package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func bindGame(root string) (*macGame, error) {
	p := &panel{game: root}
	props, err := p.serverProperties()
	if err != nil {
		return nil, fmt.Errorf("请选择含 server.properties 的服务端根目录：%w", err)
	}
	config, err := worldSettings(props)
	if err != nil {
		return nil, err
	}
	if _, err = requireFolder(filepath.Join(root, config["name"])); err != nil {
		return nil, fmt.Errorf("请先用原启动方式运行一次服务端并保存世界 %q：%w", config["name"], err)
	}
	if _, err = p.operators(); err != nil {
		return nil, fmt.Errorf("无法读取服务端的 ops.json：%w", err)
	}
	if _, err = launchArgs(root); err != nil {
		return nil, err
	}
	if strings.EqualFold(props["enable-status"], "false") {
		return nil, errors.New("面板查询游戏状态需要 server.properties 中的 enable-status=true")
	}
	port := 25565
	if value, ok := props["server-port"]; ok {
		port, err = strconv.Atoi(value)
		if err != nil || port < 1 || port > 65535 {
			return nil, errors.New("server.properties 中的 server-port 须为 1–65535")
		}
	}
	host := props["server-ip"]
	switch host {
	case "", "0.0.0.0", "localhost":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	default:
		ip := net.ParseIP(host)
		if ip == nil || !localGameIP(ip) {
			return nil, errors.New("server-ip 需要留空或指定这台 Mac 的本机 IP")
		}
	}
	return &macGame{root: root, address: net.JoinHostPort(host, strconv.Itoa(port))}, nil
}

func localGameIP(ip net.IP) bool {
	if ip.IsLoopback() {
		return true
	}
	addrs, err := net.InterfaceAddrs()
	if err == nil {
		for _, addr := range addrs {
			if local, ok := addr.(*net.IPNet); ok && ip.Equal(local.IP) {
				return true
			}
		}
	}
	return false
}

func launchArgs(root string) ([]string, error) {
	for _, name := range []string{"启动服务器.command", "run.sh", "start.sh", "server.jar"} {
		path := filepath.Join(root, name)
		st, err := os.Stat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !st.Mode().IsRegular() {
			return nil, fmt.Errorf("%s 需要是普通文件", name)
		}
		if name == "server.jar" {
			args := []string{"/usr/bin/env", "java"}
			if st, err := os.Stat(filepath.Join(root, "user_jvm_args.txt")); err == nil && st.Mode().IsRegular() {
				args = append(args, "@user_jvm_args.txt")
			}
			return append(args, "-jar", path, "nogui"), nil
		}
		args := []string{path}
		if st.Mode()&0111 == 0 {
			args = []string{"/bin/bash", path}
		}
		if name == "run.sh" {
			args = append(args, "nogui")
		}
		return args, nil
	}
	return nil, errors.New("未找到启动入口。请将前台开服脚本命名为 启动服务器.command、run.sh 或 start.sh；单个服务端 JAR 可命名为 server.jar")
}
