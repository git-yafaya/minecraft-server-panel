package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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

// 目录来自已绑定的实例，报告只接受诊断接口生成的标识。
func finderArgs(game string, request object) ([]string, error) {
	dir, err := instanceDirectory(game)
	if err != nil || dir != game {
		return nil, invalid("服务端目录已变化，请重新确认实例")
	}
	switch str(request["target"]) {
	case "directory":
		if len(request) == 1 {
			return []string{"-a", "Finder", dir}, nil
		}
	case "report":
		if len(request) != 2 {
			break
		}
		sub, name, err := crashLocation(str(request["id"]))
		if err != nil {
			return nil, err
		}
		root, err := configRoot(dir)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		reports, err := crashDirectory(root, sub)
		if err != nil {
			return nil, invalid("报告目录不存在或已变化")
		}
		defer reports.Close()
		file, _, err := crashRegular(reports, name)
		if err != nil {
			return nil, invalid("报告不存在或不是普通文件")
		}
		defer file.Close()
		return []string{"-R", filepath.Join(dir, sub, name)}, nil
	}
	return nil, invalid("访达目标无效")
}

func showInFinder(ctx context.Context, game string, request object) error {
	if runtime.GOOS != "darwin" {
		return invalid("此面板主机不支持访达")
	}
	args, err := finderArgs(game, request)
	if err != nil {
		return err
	}
	err = exec.CommandContext(ctx, "/usr/bin/open", args...).Run()
	if err != nil && ctx.Err() == nil && request["target"] == "directory" {
		// 系统无法按应用名找到访达时，定位根目录内已有的子目录也能打开同一窗口。
		child := filepath.Join(game, ".mc-panel")
		if info, statErr := os.Lstat(child); statErr == nil && info.IsDir() {
			err = exec.CommandContext(ctx, "/usr/bin/open", "-R", child).Run()
		}
	}
	if err != nil {
		return wrap("无法打开访达", err)
	}
	return nil
}
