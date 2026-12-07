package main

// 发行包可用 -ldflags "-X main.panelVersion=..." 指定版本。
var panelVersion = "0.4.0"

func panelUserAgent() string { return "mc-server-panel/" + panelVersion }
