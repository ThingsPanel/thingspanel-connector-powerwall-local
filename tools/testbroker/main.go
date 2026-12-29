package main

import (
	"fmt"
	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("loopback port required")
	}
	addr := net.JoinHostPort("127.0.0.1", os.Args[1])
	s := mqtt.New(nil)
	if e := s.AddHook(new(auth.AllowHook), nil); e != nil {
		log.Fatal(e)
	}
	if e := s.AddListener(listeners.NewTCP(listeners.Config{ID: "local-only", Address: addr})); e != nil {
		log.Fatal(e)
	}
	if e := s.Serve(); e != nil {
		log.Fatal(e)
	}
	fmt.Println("local broker ready")
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	<-sig
	_ = s.Close()
}
