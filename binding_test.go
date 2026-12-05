package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestBindInitializedServer(t *testing.T) {
	p, _ := testPanel(t)
	if _, err := bindGame(p.game); err == nil {
		t.Fatal("接收了没有启动入口的目录")
	}
	jar := filepath.Join(p.game, "server.jar")
	put(t, jar, "")
	args, err := launchArgs(p.game)
	must(t, err)
	if !slices.Equal(args, []string{"/usr/bin/env", "java", "@user_jvm_args.txt", "-jar", jar, "nogui"}) {
		t.Fatal(args)
	}
	script := filepath.Join(p.game, "run.sh")
	put(t, script, "exit 0")
	must(t, os.Chmod(script, 0755))
	args, err = launchArgs(p.game)
	must(t, err)
	if !slices.Equal(args, []string{script, "nogui"}) {
		t.Fatal(args)
	}
	props := filepath.Join(p.game, "server.properties")
	original := read(t, props)
	put(t, props, original+"server-port=35566\nserver-ip=0.0.0.0\n")
	g, err := bindGame(p.game)
	must(t, err)
	if g.address != "127.0.0.1:35566" {
		t.Fatal(g.address)
	}
	for _, invalid := range []string{"enable-status=false", "server-port=99999", "server-ip=203.0.113.123", "level-name=missing"} {
		put(t, props, original+invalid+"\n")
		if _, err := bindGame(p.game); err == nil {
			t.Fatal(invalid)
		}
	}
	const tree = " 21 11\n 33 21\n 11 1\n 99 1"
	if !hasAncestor(tree, "33", "11") || hasAncestor(tree, "99", "11") || hasAncestor(tree, "", "11") {
		t.Fatal("控制台归属判断错误")
	}
}
