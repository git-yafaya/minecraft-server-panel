package main

import (
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

type frpClient struct {
	ID          string `json:"id"`
	PIDs        []int  `json:"pids"`
	State       string `json:"state"`
	ExternalTCP int    `json:"externalTCP"`
}
type relaySnapshot struct {
	Checked int64       `json:"checked"`
	Clients []frpClient `json:"clients"`
	ports   map[int]string
}

func relayProcesses(output, home string) map[string]string {
	found := map[string]string{}
	for line := range strings.SplitSeq(output, "\n") {
		pid, clientPath, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || !validPID(pid) {
			continue
		}
		clientPath = strings.TrimSpace(clientPath)
		switch {
		case clientPath == path.Join(home, "Library/Application Support/frp-mc/frpc"):
			found[pid] = "tencent"
		case strings.HasSuffix(clientPath, "/SakuraLauncher.app/Contents/MacOS/natfrp-service.app/Contents/MacOS/frpc"):
			found[pid] = "sakura"
		case path.Base(clientPath) == "frpc":
			found[pid] = "frpc"
		}
	}
	return found
}
func classifyRelays(processes map[string]string, sockets string, processOK, socketsOK bool, gamePort string) relaySnapshot {
	snap := relaySnapshot{Checked: time.Now().UnixMilli(), Clients: []frpClient{{ID: "tencent", PIDs: []int{}}, {ID: "sakura", PIDs: []int{}}, {ID: "frpc", PIDs: []int{}}}, ports: map[int]string{}}
	clients := map[string]*frpClient{}
	for i := range snap.Clients {
		c := &snap.Clients[i]
		clients[c.ID] = c
		c.State = "stopped"
		if !processOK {
			c.State = "unknown"
		}
	}
	for pid, id := range processes {
		n, _ := strconv.Atoi(pid)
		c := clients[id]
		c.PIDs = append(c.PIDs, n)
		c.State = "running"
		if !socketsOK {
			c.State = "unverified"
		}
	}
	if socketsOK {
		// 本机游戏连接只用于识别玩家入口，不计入对外连接数。
		for port, pid := range relayOwners(sockets, gamePort) {
			if source := processes[pid]; source != "" {
				snap.ports[port] = source
			}
		}
		var current *frpClient
		for line := range strings.SplitSeq(sockets, "\n") {
			if strings.HasPrefix(line, "p") {
				current = clients[processes[line[1:]]]
				continue
			}
			if current == nil || !strings.HasPrefix(line, "n") {
				continue
			}
			local, remote, ok := strings.Cut(line[1:], "->")
			if !ok {
				continue
			}
			from, e1 := netip.ParseAddrPort(local)
			to, e2 := netip.ParseAddrPort(remote)
			if e1 != nil || e2 != nil {
				continue
			}
			peer := to.Addr().Unmap()
			if !peer.IsGlobalUnicast() || peer.IsLoopback() || peer == from.Addr().Unmap() {
				continue
			}
			current.ExternalTCP++
			current.State = "connected"
		}
	}
	for i := range snap.Clients {
		slices.Sort(snap.Clients[i].PIDs)
	}
	return snap
}
func (p *panel) localRelays(force bool) relaySnapshot {
	p.relayMu.Lock()
	defer p.relayMu.Unlock()
	ttl := int64(5000)
	if force {
		ttl = 1000
	}
	if age := time.Now().UnixMilli() - p.relays.Checked; p.relays.Checked != 0 && age >= 0 && age < ttl {
		return p.relays
	}
	if runtime.GOOS != "darwin" {
		p.relays = relaySnapshot{Checked: time.Now().UnixMilli(), Clients: []frpClient{}}
		return p.relays
	}
	processList, e := run("", 2*time.Second, "/bin/ps", "-ww", "-U", strconv.Itoa(os.Getuid()), "-o", "pid=,comm=")
	home, homeErr := os.UserHomeDir()
	processOK := e == nil && homeErr == nil
	processes := map[string]string{}
	if processOK {
		processes = relayProcesses(processList, home)
	}
	var sockets string
	socketsOK := processOK
	if len(processes) > 0 {
		pids := make([]string, 0, len(processes))
		for pid := range processes {
			pids = append(pids, pid)
		}
		sockets, e = run("", 2*time.Second, "/usr/sbin/lsof", "-nP", "-a", "-p", strings.Join(pids, ","), "-iTCP", "-sTCP:ESTABLISHED", "-Fpn")
		var ex *exec.ExitError
		socketsOK = e == nil || (errors.As(e, &ex) && ex.ExitCode() == 1 && len(ex.Stderr) == 0)
	}
	p.relays = classifyRelays(processes, sockets, processOK, socketsOK, p.runtimeGamePort())
	return p.relays
}
