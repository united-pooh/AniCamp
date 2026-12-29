package main

import (
	"net"
	"strings"
	"testing"
)

func TestListenSaysWhenPortIsTaken(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	addr := busy.Addr().String()
	if _, err := listen(addr); err == nil || !strings.Contains(err.Error(), addr) || !strings.Contains(err.Error(), "已经被占用") {
		t.Errorf("端口被占时说的是：%v", err)
	}
	if _, err := listen("127.0.0.1:不是端口"); err == nil || strings.Contains(err.Error(), "占用") {
		t.Errorf("地址写错时说的是：%v", err)
	}
	ln, err := listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
}
