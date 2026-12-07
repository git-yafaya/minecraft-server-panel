package main

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var raknetMagic = []byte{0, 255, 255, 0, 254, 254, 254, 254, 253, 253, 253, 253, 18, 52, 86, 120}

// 仅采用本次 RakNet ping 的真实回包。关闭广播或使用其他传输时仍可管理受管进程。
func raknetStatus(address string) (gameStatus, bool) {
	conn, err := net.DialTimeout("udp", address, 500*time.Millisecond)
	if err != nil {
		return gameStatus{}, false
	}
	defer conn.Close()
	if err = conn.SetDeadline(time.Now().Add(500 * time.Millisecond)); err != nil {
		return gameStatus{}, false
	}
	ping := binary.BigEndian.AppendUint64([]byte{1}, uint64(time.Now().UnixMilli()))
	ping = append(ping, raknetMagic...)
	var guid [8]byte
	if _, err = rand.Read(guid[:]); err != nil {
		return gameStatus{}, false
	}
	if _, err = conn.Write(append(ping, guid[:]...)); err != nil {
		return gameStatus{}, false
	}
	var reply [4096]byte
	n, err := conn.Read(reply[:])
	if err != nil || n < 35 || reply[0] != 28 || !bytes.Equal(reply[1:9], ping[1:9]) || !bytes.Equal(reply[17:33], raknetMagic) || int(binary.BigEndian.Uint16(reply[33:35])) != n-35 {
		return gameStatus{}, false
	}
	fields := strings.Split(string(reply[35:n]), ";")
	if len(fields) < 6 || fields[0] != "MCPE" && fields[0] != "MCEE" {
		return gameStatus{}, false
	}
	online, e1 := strconv.ParseUint(fields[4], 10, 31)
	max, e2 := strconv.ParseUint(fields[5], 10, 31)
	if e1 != nil || e2 != nil {
		return gameStatus{}, false
	}
	return gameStatus{Online: true, Managed: true, PlayersKnown: true, CountSource: "Bedrock RakNet", Names: []string{}, Count: int(online), Limit: int(max), Version: fields[3], PublicName: motdName(fields[1])}, true
}

var bedrockHTTP = &http.Client{
	Timeout:       500 * time.Millisecond,
	Transport:     &http.Transport{MaxIdleConnsPerHost: 1, IdleConnTimeout: 15 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func nethernetStatus(address string) (gameStatus, bool) {
	req, err := http.NewRequest(http.MethodGet, "http://"+address+"/v1/join", nil)
	if err != nil {
		return gameStatus{}, false
	}
	req.Header.Set("User-Agent", panelUserAgent())
	resp, err := bedrockHTTP.Do(req)
	if err != nil {
		return gameStatus{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return gameStatus{}, false
	}
	var meta struct {
		Name, Version       string
		Protocol            int
		Players, MaxPlayers *int
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&meta) != nil || meta.Protocol <= 0 || meta.Version == "" || meta.Players == nil || meta.MaxPlayers == nil || *meta.Players < 0 || *meta.MaxPlayers < 0 {
		return gameStatus{}, false
	}
	return gameStatus{Online: true, Managed: true, PlayersKnown: true, CountSource: "Bedrock NetherNet", Names: []string{}, Count: *meta.Players, Limit: *meta.MaxPlayers, Version: meta.Version, PublicName: motdName(meta.Name)}, true
}
func (g *localGame) bedrockStatus() (gameStatus, bool) {
	g.bedrockMu.Lock()
	defer g.bedrockMu.Unlock()
	probe := nethernetStatus
	if g.tryRakNet {
		probe = raknetStatus
	}
	status, ok := probe(g.endpoint().address)
	// 每次观测只发一次查询。已验证的协议沿用，启动中或传输发生变化时下轮再试另一种。
	if !ok {
		g.tryRakNet = !g.tryRakNet
	}
	return status, ok
}
