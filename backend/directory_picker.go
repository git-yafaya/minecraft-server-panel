package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// 系统选择器打开在运行面板的主机上，无桌面环境仍可直接填写主机路径。
func pickerCommand() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/usr/bin/osascript", "-e", `try
return POSIX path of (choose folder with prompt "选择 Minecraft 服务端根目录")
on error number -128
return ""
end try`}
	case "windows":
		return []string{"powershell.exe", "-NoProfile", "-STA", "-Command", `[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false); Add-Type -AssemblyName System.Windows.Forms; $d = New-Object System.Windows.Forms.FolderBrowserDialog; $d.Description = 'Minecraft server folder'; $d.ShowNewFolderButton = $false; if ($d.ShowDialog() -eq 'OK') { [Console]::WriteLine($d.SelectedPath) }; $d.Dispose()`}
	default:
		if os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "" {
			if path, err := exec.LookPath("zenity"); err == nil {
				return []string{path, "--file-selection", "--directory", "--title=选择 Minecraft 服务端根目录"}
			}
		}
	}
	return nil
}

func pickGameDirectory(ctx context.Context, command []string) (string, error) {
	if len(command) == 0 {
		return "", invalid("此主机没有可用的目录选择器，请填写服务端路径")
	}
	data, err := exec.CommandContext(ctx, command[0], command[1:]...).Output()
	var exit *exec.ExitError
	if runtime.GOOS == "linux" && errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil
	}
	if err != nil {
		return "", wrap("未能打开目录选择器，可直接填写服务端路径", err)
	}
	return strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r"), nil
}
