// Command tcpfwd forwards every TCP connection on LISTEN to TARGET. The evidence rig runs it as api.github.com on a
// task's egress network, so the Box proxy's calls to the API reach the rig's fake GitHub.
package main

import (
	"io"
	"log"
	"net"
	"os"
)

func main() {
	ln, err := net.Listen("tcp", os.Getenv("LISTEN"))
	if err != nil {
		log.Fatal(err)
	}
	for {
		c, err := ln.Accept()
		if err != nil {
			log.Fatal(err)
		}
		go func() {
			defer func() { _ = c.Close() }()
			up, err := net.Dial("tcp", os.Getenv("TARGET"))
			if err != nil {
				log.Print(err)
				return
			}
			defer func() { _ = up.Close() }()
			go func() { _, _ = io.Copy(up, c) }()
			_, _ = io.Copy(c, up)
		}()
	}
}
