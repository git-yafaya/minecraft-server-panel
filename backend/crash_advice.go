package main

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
)

var (
	crashJavaVersion = regexp.MustCompile(`^(?:Java Version|Java Runtime Version):\s*([\w.+-]+)`)
	classVersion     = regexp.MustCompile(`(?:class file version|Unsupported major\.minor version)\s+(\d{2,3})\.`)
	runtimeClassMax  = regexp.MustCompile(`class file versions up to (\d{2,3})\.`)
	crashPortNumber  = regexp.MustCompile(`(?i)(?:\bserver-port\s*=\s*|\b(?:starting (?:minecraft )?server on|(?:failed to |could not )?bind(?:ing)? (?:on|to)(?: address)?|address already in use)\s*:?\s*(?:\S+:|port\s+))([0-9]{1,5})\b`)
	modFrame         = regexp.MustCompile(`\bTRANSFORMER/([a-z][a-z0-9_-]*)@`)
	forgeDependency  = regexp.MustCompile(`Mod ID: '([^']+)', Requested by: '[^']+', Expected range: '([^']+)'`)
	fabricRequired   = regexp.MustCompile(` requires (.+?) of (?:mod )?(?:'[^']+' \(([\w-]+)\)|([\w-]+)),`)
	crashConfigFile  = regexp.MustCompile(`Failed loading config file (.+?) of type `)
)

func reportedCrashPort(line string) string {
	if m := crashPortNumber.FindStringSubmatch(line); m != nil {
		if n, _ := strconv.Atoi(m[1]); n > 0 && n <= 65535 {
			return m[1]
		}
	}
	return ""
}

// 只从触发客户端异常的连续调用栈取模组，不把后续其他异常或整份 Mod List 当作证据。
func firstModFrame(lines []string) crashMod {
	for _, raw := range lines {
		frame := strings.TrimSpace(raw)
		if !strings.HasPrefix(frame, "at ") {
			break
		}
		if m := modFrame.FindStringSubmatch(frame); m != nil && m[1] != "minecraft" && m[1] != "neoforge" && m[1] != "forge" {
			return crashMod{ID: m[1]}
		}
	}
	return crashMod{}
}

func classJavaVersion(pattern *regexp.Regexp, line string) string {
	if m := pattern.FindStringSubmatch(line); m != nil {
		n, _ := strconv.Atoi(m[1])
		if n >= 49 {
			return strconv.Itoa(n - 44)
		}
		if n >= 45 {
			return "1." + strconv.Itoa(n-44)
		}
	}
	return ""
}

func crashAdvice(c crashCause, port, currentJava string) string {
	line := stripGameFormatting(c.Evidence[0])
	switch c.Kind {
	case "memory":
		if strings.Contains(line, "Native memory") || strings.Contains(line, "insufficient memory") || strings.Contains(line, "native thread") {
			return "释放主机内存，必要时调低最大堆内存，为 JVM 的堆外分配留出空间后重启。"
		}
		if strings.Contains(line, "Metaspace") || strings.Contains(line, "Direct buffer") {
			return "检查启动参数中的堆外内存限制和主机可用内存，调整后重启。"
		}
		return "确认主机还有可用内存，调高最大堆内存后重启服务端。"
	case "java":
		need := classJavaVersion(classVersion, line)
		current := cmp.Or(currentJava, classJavaVersion(runtimeClassMax, line))
		if need == "" {
			return "核对整合包要求的 Java 版本，并让启动脚本使用兼容的 Java 可执行文件。"
		}
		if strings.Contains(line, "Preview features") {
			return "使用 Java " + need + "，在启动参数中加入 --enable-preview 后重启。"
		}
		advice := "此版本需要 Java " + need + " 或更高版本"
		if current != "" {
			advice += "，当前是 Java " + current
		}
		return advice + "。更换启动脚本使用的 Java 后重试。"
	case "port":
		port = cmp.Or(reportedCrashPort(line), port)
		target := "服务端端口"
		if port != "" {
			target = "端口 " + port
		}
		return "检查" + target + "，关闭占用它的程序，或将 server-port 改为空闲端口后重启。"
	case "dependency":
		var id, version string
		if m := forgeDependency.FindStringSubmatch(line); m != nil {
			id, version = m[1], m[2]
		} else if m := forgeRequires.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			id, version = m[2], m[3]
		} else if m := fabricRequired.FindStringSubmatch(line); m != nil {
			id, version = cmp.Or(m[2], m[3]), strings.TrimPrefix(m[1], "version ")
		}
		if id == "" {
			return "按加载器列出的版本要求，安装缺失的依赖或替换不兼容的版本，然后重启。"
		}
		version = strings.NewReplacer("any version", "任意版本", " or above", " 或更高", " or later", " 或更高").Replace(version)
		return "停服后安装或更新 " + id + "（版本要求 " + version + "），然后重新启动。"
	case "client":
		var names []string
		for _, mod := range c.Mods {
			names = append(names, cmp.Or(mod.ID, mod.Jar, mod.Name))
		}
		if len(names) > 0 {
			return "检查 " + strings.Join(names, "、") + " 的适用端。仅供客户端使用的模组请在服务端停用，玩家可继续安装。"
		}
		return "检查最近添加的模组，停服后禁用仅供客户端使用的模组，或换用服务端兼容版本。"
	case "config":
		file := "报错的配置文件"
		if m := crashConfigFile.FindStringSubmatch(line); m != nil {
			file = strings.Trim(m[1], "'\"")
		}
		return "备份并检查 " + file + "，修正报错处的语法后重启。"
	}
	return ""
}
